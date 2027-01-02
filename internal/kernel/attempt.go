package kernel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/artifacts"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/operations"
)

const maxErrorBodyBytes = 64 * 1024

// attempt owns one admitted route: its scheduler slot, credential lease and
// redispatch state. release returns everything it holds.
type attempt struct {
	*invocation
	*candidatePlan
	parent     context.Context // the client's context on the selected network
	ctx        context.Context // parent plus artifact and idempotency authority
	lease      *CredentialLease
	credential Credential
	released   bool
	refreshed  bool
	evidence   failureEvidence // why the last dispatch failed

	responseScope  *artifacts.ResponseScope
	responseAccess *artifacts.Access

	// A keyed replay must repeat the first dispatch exactly.
	keyedReplay       bool
	replay            PreparedRequestReplay
	firstDispatch     time.Time
	preparedMethod    string
	preparedURL       string
	preparedMediaType string
}

func (in *invocation) attempt(ctx context.Context, plan *candidatePlan) (result verdict) {
	if !in.Scheduler.Acquire(plan.route, time.Now()) {
		result = tryNext(ErrorCooldown, nil)
		result.skipped, result.evidence.message = true, "route is cooling down or at its concurrency limit"
		return result
	}
	a := &attempt{invocation: in, candidatePlan: plan, parent: ctx, ctx: ctx}
	defer a.release()
	defer func() { a.explain(&result) }()
	if result, admitted := a.admit(); !admitted {
		return result
	}
	for {
		upstream, result, ready := a.prepare()
		if !ready {
			return result
		}
		result, redispatch := a.dispatch(upstream)
		if !redispatch {
			return result
		}
	}
}

func (a *attempt) release() {
	if !a.released {
		a.released = true
		a.lease.Release()
		a.Scheduler.Release(a.route)
	}
}

func (a *attempt) useCredential(lease *CredentialLease, credential Credential) {
	a.lease, a.credential = lease, credential
	if credential.Generation != "" {
		a.route.HealthGeneration.Credential = credential.Generation
	}
}

// admit acquires credential and artifact authority for the route.
func (a *attempt) admit() (verdict, bool) {
	lease, err := a.acquireAttemptCredential(a.parent, a.route, a.material)
	a.lease = lease
	if err != nil {
		// Local authority failures are not observations of upstream health.
		return tryNext(ErrorAuth, err), false
	}
	credential, err := lease.Borrow(a.parent, CredentialLeaseScopeForRoute(a.route))
	if err != nil {
		return settled(err), false
	}
	a.useCredential(lease, credential)
	if a.ArtifactStore != nil {
		a.ctx = artifacts.WithAccess(a.ctx, artifacts.Access{Store: a.ArtifactStore, Catalog: a.Operations.ExtensionCatalog(), Receiver: a.receiver, Recipient: a.route.DefinitionRef})
	}
	if len(a.artifactOutputs) > 0 {
		a.responseScope, err = artifacts.NewResponseScope(a.ArtifactStore, a.Operations.ExtensionCatalog(), a.receiver, a.clientArtifactOwner(), a.operationRef, a.artifactOutputs, a.resourceBounds.MaxOutputBytes)
		if err != nil {
			return tryNext(ErrorCapability, err), false
		}
		a.ctx = artifacts.WithResponseScope(a.ctx, a.responseScope)
		access := a.responseScope.Access()
		a.responseAccess = &access
	}
	if a.idempotencyKey != "" {
		a.ctx = withPreparedIdempotency(a.ctx, a.idempotency.Header, a.idempotencyKey)
	}
	return verdict{}, true
}

func (a *attempt) suppressed(effect UpstreamEffect, cause error) verdict {
	return settled(&ReplaySuppressedError{Operation: a.requirements.Operation, Safety: string(a.replaySafety), Effect: effect, Cause: cause})
}

// prepare encodes the upstream request and passes the last local checks.
func (a *attempt) prepare() (UpstreamRequest, verdict, bool) {
	request := a.request
	request.ArtifactFacts = nil
	var upstream UpstreamRequest
	var err error
	if a.keyedReplay {
		upstream, err = a.replay(a.ctx, a.credential)
	} else if planned, ok := a.adapter.(CompatibilityPlanPreparer); ok {
		upstream, err = planned.PrepareWithCompatibility(a.ctx, request, a.route, a.credential, a.compatibility)
	} else {
		upstream, err = a.adapter.Prepare(a.ctx, request, a.route, a.credential)
	}
	if err != nil {
		closeRequestBody(upstream)
		if a.keyedReplay {
			return upstream, a.suppressed(EffectUnknown, err), false
		}
		return upstream, tryNext(ErrorRetryable, err), false
	}
	if a.idempotencyKey != "" {
		if !a.keyedReplay {
			a.replay = upstream.Replay
			a.preparedMethod, a.preparedURL, a.preparedMediaType = upstream.Method, upstream.URL, upstream.Headers.Get("Content-Type")
		}
		if upstream.Headers == nil {
			upstream.Headers = make(http.Header)
		}
		upstream.Headers.Set(a.idempotency.Header, a.idempotencyKey)
	}
	if result, ok := a.authorizeDispatch(upstream); !ok {
		closeRequestBody(upstream)
		return upstream, result, false
	}
	if a.idempotencyKey != "" && a.firstDispatch.IsZero() {
		a.firstDispatch = time.Now()
	}
	return upstream, verdict{}, true
}

func (a *attempt) authorizeDispatch(upstream UpstreamRequest) (verdict, bool) {
	if err := a.ctx.Err(); err != nil {
		return settled(err), false
	}
	if a.keyedReplay && (upstream.Method != a.preparedMethod || upstream.URL != a.preparedURL || upstream.Headers.Get("Content-Type") != a.preparedMediaType) {
		return a.suppressed(EffectUnknown, fmt.Errorf("prepared replay changed its action or media framing")), false
	}
	if err := a.lease.ValidateForDispatch(a.ctx, CredentialLeaseScopeForRoute(a.route)); err != nil {
		return settled(err), false
	}
	if err := netpolicy.ValidateContext(a.ctx); err != nil {
		return settled(err), false
	}
	// Live authority validation can block. Check retention after it,
	// immediately before dispatch, not against a stale pre-check time.
	if a.keyedReplay && !a.idempotency.permitsReplay(a.firstDispatch, time.Now()) {
		return a.suppressed(EffectUnknown, fmt.Errorf("provider idempotency retention window expired before replay dispatch")), false
	}
	return verdict{}, true
}

// dispatch performs one accounted upstream call. It reports true when the same
// route must be prepared and dispatched again.
func (a *attempt) dispatch(upstream UpstreamRequest) (verdict, bool) {
	invocationID, _ := a.parent.Value(usageInvocationKey{}).(string)
	accounting := a.newUsageAttempt(invocationID, a.route, a.request)
	accounting.setCompatibility(a.compatibility)
	a.evidence = failureEvidence{} // an earlier dispatch does not explain this one
	defer accounting.finish(a.parent, "error")
	response, err := a.adapter.Execute(withCredentialHTTPAuthority(a.ctx, a.lease, CredentialLeaseScopeForRoute(a.route)), upstream)
	if err != nil {
		if !netpolicy.IsAdmissionError(err) {
			cause := CauseNetwork
			if errors.Is(context.Cause(a.parent), ErrOperationDeadline) {
				cause = CauseTimeout
			}
			accounting.failed(failureEvidence{cause: cause})
		}
		accounting.finish(a.parent, "error")
		return a.transportFailed(upstream, response, err)
	}
	if response.Status >= 400 {
		return a.rejected(upstream, response, accounting)
	}
	if response.Body != nil {
		response.Body = &responseBodyLease{ReadCloser: response.Body}
		defer response.Body.Close()
	}
	accounting.setEvidence(UsageEvidence{StatusCode: response.Status, Headers: response.Headers})
	return a.deliver(response, accounting), false
}

// canReplayWithKey allows one redispatch of an ambiguous effect to this route.
func (a *attempt) canReplayWithKey() bool {
	return a.idempotencyKey != "" && a.replay != nil && !a.keyedReplay && a.idempotency.permitsReplay(a.firstDispatch, time.Now())
}

func (a *attempt) transportFailed(upstream UpstreamRequest, response UpstreamResponse, err error) (verdict, bool) {
	if netpolicy.IsAdmissionError(err) {
		if response.Body != nil {
			_ = response.Body.Close()
		}
		return settled(err), false
	}
	if ctxErr := a.parent.Err(); ctxErr != nil {
		if errors.Is(context.Cause(a.parent), ErrOperationDeadline) {
			a.observeOutcome(a.route, inferredOutcome(ErrorCooldown, CauseTimeout, EffectUnknown, 1, ctxErr))
		}
		return settled(ctxErr), false
	}
	if a.canReplayWithKey() {
		closeRequestBody(upstream)
		a.keyedReplay = true
		return verdict{}, true
	}
	a.evidence = failureEvidence{cause: CauseNetwork, effect: EffectUnknown, message: err.Error()}
	a.reportFailure(inferredOutcome(kernelErrorClass(err), CauseNetwork, EffectUnknown, 0.8, err), err, 0)
	return a.suppressed(EffectUnknown, err), false
}

// rejected handles an upstream HTTP error. Only a confirmed rejection lets
// another route run: see EXTENSION_CONTRACTS.md, attempt replay and commitment.
func (a *attempt) rejected(upstream UpstreamRequest, response UpstreamResponse, accounting *usageAttempt) (verdict, bool) {
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	// Nothing below reads the response again, and a redispatch must not hold it.
	_ = response.Body.Close()
	if netpolicy.IsAdmissionError(readErr) {
		return a.suppressed(EffectAccepted, readErr), false
	}
	accounting.setEvidence(UsageEvidence{StatusCode: response.Status, Headers: response.Headers, ErrorBody: body})
	outcome := a.classifyRejection(response, body)
	a.evidence = failureEvidence{cause: outcome.Cause, effect: outcome.Effect, status: response.Status, message: errorBodyText(body)}
	accounting.failed(a.evidence)
	accounting.finish(a.parent, "error")
	if outcome.Cause == CauseCapability && outcome.Scope == ScopeRequest {
		a.refusedSizes.remember(a.route, a.requirements, time.Now())
	}
	if outcome.ContinuityRecovery != "" && outcome.ContinuityRecovery != ContinuityRecoveryNone {
		closeRequestBody(upstream)
		return settled(a.continuityRejected(response.Status, outcome)), false
	}
	if a.canReplayWithKey() && outcome.Effect == EffectUnknown && outcome.Retry == RetryAfter {
		closeRequestBody(upstream)
		a.keyedReplay = true
		return verdict{}, true
	}
	if a.canRefresh(outcome) {
		refreshed, err := a.refreshCredential()
		if refreshed {
			closeRequestBody(upstream)
			a.keyedReplay = a.keyedReplay || a.idempotencyKey != ""
			return verdict{}, true
		}
		if netpolicy.IsAdmissionError(err) {
			return settled(err), false
		}
	}
	statusErr := fmt.Errorf("upstream status %d: %s", response.Status, strings.TrimSpace(string(body)))
	a.reportFailure(outcome, statusErr, retryAfterDuration(response.Headers.Get("Retry-After")))
	clientErr := withOutcomeClientFailure(outcome, statusErr)
	if !canReplayAfterDispatch(a.replaySafety, outcome.Effect) {
		return a.suppressed(outcome.Effect, clientErr), false
	}
	return tryNext(outcome.Class, clientErr), false
}

// classifyRejection prefers the operation's configured classifier to the
// adapter's own.
func (a *attempt) classifyRejection(response UpstreamResponse, body []byte) ClassifiedOutcome {
	class := a.adapter.ClassifyError(response.Status, body)
	outcome := classifyOutcome(a.adapter, response.Status, response.Headers, body, class)
	if classifier, ok := a.ErrorClassifiers[a.route.ErrorClassifierRef]; ok {
		class = classifier.ClassifyError(response.Status, body)
		if rich, ok := classifier.(OutcomeClassifier); ok {
			outcome = rich.ClassifyOutcome(response.Status, response.Headers, body)
		}
	}
	outcome.Class = class
	if outcome.Effect == "" {
		outcome.Effect = inferUpstreamEffect(response.Status, outcome.Cause)
	}
	return outcome
}

// continuityRejected resets rejected provider state. A reset is not auth
// recovery, a quota signal, or a replay grant.
func (a *attempt) continuityRejected(status int, outcome ClassifiedOutcome) error {
	if !validContinuityRecovery(outcome, EffectRejected) || status >= 500 {
		return ErrContinuityRecoveryInvalid
	}
	// An explicit different parent must not invalidate an unrelated cached
	// conversation under the same client-supplied session ID.
	if err := a.invalidateLoadedContinuity(a.ctx, a.route, a.request, a.sessionKey, a.session, a.sessionLoaded); err != nil {
		return err
	}
	outcome.Message = ErrContinuityRestartRequired.Error()
	a.observeOutcome(a.route, outcome)
	// Without a proved full transcript, stripping the parent and replaying
	// would silently change caller intent. No fallback.
	return withOutcomeClientFailure(outcome, ErrContinuityRestartRequired)
}

func (a *attempt) canRefresh(outcome ClassifiedOutcome) bool {
	if a.refreshed || a.RefreshCredentialLease == nil || outcome.Cause != CauseAuth || outcome.Scope == ScopeRequest ||
		outcome.Recovery != CredentialRecoveryRefresh || a.route.CredentialRecovery != CredentialRecoveryRefresh || outcome.Effect == EffectAccepted {
		return false
	}
	return canReplayAfterDispatch(a.replaySafety, outcome.Effect) || a.replaySafety == operations.ReplayWithKey && a.canReplayWithKey()
}

// refreshCredential swaps the lease only for changed material of the same
// principal. Otherwise the original rejection stands.
func (a *attempt) refreshCredential() (bool, error) {
	lease, err := a.RefreshCredentialLease(a.parent, a.route, a.lease)
	var credential Credential
	if err == nil {
		credential, err = lease.Borrow(a.parent, CredentialLeaseScopeForRoute(a.route))
	}
	if err == nil && credential.ConnectionID == a.credential.ConnectionID && credential.Type == a.credential.Type && credential.ValidateRuntimeContext() == nil && !reflect.DeepEqual(credential, a.credential) {
		a.lease.Release()
		a.useCredential(lease, credential)
		a.refreshed = true
		return true, nil
	}
	if lease != a.lease {
		lease.Release()
	}
	return false, err
}

func closeRequestBody(upstream UpstreamRequest) {
	if body, ok := upstream.Body.(io.Closer); ok {
		_ = body.Close()
	}
}
