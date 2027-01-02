package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/normalize"
)

// delivery renders one accepted response. The upstream effect is already
// accepted here, so no path out of it may start another attempt.
type delivery struct {
	*attempt
	accounting *usageAttempt
	writer     *responseCommitWriter
	emitEvent  func(ResponseEvent) // nil when the client writer observes nothing

	state        SessionState
	stateChanged bool
	firstByteAt  time.Time
	completion   *UsageEvent
	failure      error
	// classified is the provider's own verdict on a failed response event.
	classified *ClassifiedOutcome

	sequence        uint64
	artifactCounts  map[string]int
	resultFinalized bool
	signatureDigest string

	transformMu       sync.Mutex
	transformFailures []TransformFailure
}

func (a *attempt) deliver(response UpstreamResponse, accounting *usageAttempt) verdict {
	// Session updates replace private slices or append proofs without mutating
	// the loaded prefix, which stays valid for version-fenced invalidation.
	d := &delivery{
		attempt: a, accounting: accounting, emitEvent: responseEventSink(a.invocation.writer), state: a.session,
		writer:         &responseCommitWriter{ResponseWriter: a.invocation.writer, maxBytes: a.resourceBounds.MaxOutputBytes, ctx: a.parent},
		artifactCounts: make(map[string]int, len(a.artifactOutputs)),
	}
	err := d.verify(a.adapter.RenderResponse(a.ctx, response, d.writer, a.request.SourceFormat, d.hooks()))
	if err == nil {
		if d.completion != nil {
			d.succeed(*d.completion)
		}
		return settled(nil)
	}
	d.fail(err)
	accounting.failed(a.evidence)
	a.release()
	accounting.finish(a.parent, "error")
	if ctxErr := a.parent.Err(); ctxErr != nil {
		return settled(ctxErr)
	}
	if d.writer.committed {
		return settled(err)
	}
	return a.suppressed(EffectAccepted, err)
}

func (d *delivery) hooks() StreamHooks {
	hooks := StreamHooks{
		UsageCapture: d.accounting.capture, Streaming: d.request.Stream, IncludeUsage: d.request.Transport.IncludeUsage,
		Model: d.request.Model, ProviderIssuer: d.route.DefinitionRef, ArtifactAccess: d.responseAccess,
		MaxEventBytes: d.resourceBounds.MaxBufferedBytes, MaxOutputBytes: d.resourceBounds.MaxOutputBytes,
		OnError: d.fail, ValidateEvent: d.validateEvent, OnEvent: d.onEvent, OnFirstByte: d.onFirstByte,
		NormalizeProviderFailure: d.normalizeProviderFailure, OnSessionState: d.onSessionState,
		AdmitUsage: d.accounting.admit, CompleteUsage: d.accounting.complete, OnProviderUsage: d.accounting.observe, OnComplete: d.onComplete,
	}
	if d.ResponseTransforms.Active(d.transformBindings, d.scopes...) {
		hooks.TransformResponse = d.transform
	}
	return hooks
}

// verify turns a render that looked successful into the failure it hides.
func (d *delivery) verify(err error) error {
	if d.failure != nil {
		err = d.failure
	}
	if err == nil && !d.writer.delivered {
		err = d.writer.failure
	}
	if err == nil && d.projector != nil && !d.resultFinalized {
		err = WrapResponseFailure(ResponseFailureProvider, fmt.Errorf("operation %q did not finalize its declared result", d.operationRef.Key()))
	}
	if err == nil && len(d.artifactOutputs) > 0 {
		if countErr := d.Operations.ValidateArtifactOutputCounts(d.operationRef, d.artifactCounts); countErr != nil {
			err = WrapResponseFailure(ResponseFailureProvider, countErr)
		}
	}
	if d.responseScope != nil {
		if closeErr := d.responseScope.Close(); err == nil && closeErr != nil {
			err = WrapResponseFailure(ResponseFailureRenderer, closeErr)
		}
	}
	if err == nil && !d.writer.delivered {
		err = d.parent.Err()
	}
	return err
}

func (d *delivery) onEvent(event ResponseEvent) {
	if event.ResponseID != "" {
		d.state.ResponseID = event.ResponseID
	}
	if d.emitEvent != nil && event.Kind != EventResponseComplete && event.Kind != EventResponseError {
		d.emitEvent(event)
	}
}

func (d *delivery) onFirstByte(at time.Time) {
	d.firstByteAt = at
	if d.emitEvent != nil {
		d.emitEvent(ResponseEvent{At: at, Kind: EventResponseStarted})
	}
}

func (d *delivery) onSessionState(state SessionState) {
	if ValidateSessionState(state) != nil {
		return
	}
	d.stateChanged = true
	if emptySessionState(state) {
		d.state = SessionState{}
	} else {
		mergeSessionState(&d.state, state)
	}
}

func (d *delivery) onComplete(event UsageEvent) {
	completed, err := d.accounting.complete(d.ctx, event)
	if err != nil {
		d.failure = err
		return
	}
	if d.completion == nil {
		owned := completed.Clone()
		d.completion = &owned
	}
}

func (d *delivery) transform(ctx context.Context, event ResponseEvent) (ResponseEvent, error) {
	updated, report, err := d.ResponseTransforms.ApplyScopesWithReport(ctx, event, d.transformBindings, d.scopes...)
	if err == nil && len(report.Failures) > 0 {
		d.transformMu.Lock()
		d.transformFailures = append(d.transformFailures, report.Failures...)
		d.transformMu.Unlock()
	}
	return updated, err
}

func (d *delivery) validateEvent(_ context.Context, event ResponseEvent) error {
	d.sequence++
	if err := d.validateSignature(event); err != nil {
		return err
	}
	if err := d.validateArtifacts(event); err != nil {
		return err
	}
	payload, err := operationEventPayload(event, d.sequence)
	if err != nil {
		return err
	}
	if definition, exists := d.Operations.Resolve(d.operationRef); exists && len(definition.EventSchemaRefs) > 0 {
		if err := d.Operations.ValidateEvent(d.operationRef, payload); err != nil {
			return err
		}
	}
	return d.projectResult(event, payload)
}

func (d *delivery) validateSignature(event ResponseEvent) error {
	if event.Kind != EventThinkingSignature && event.Signature == "" && event.SignatureIssuer.ID == "" {
		return nil
	}
	if event.SignatureIssuer.ID == "" || d.route.DefinitionRef.Kind != "provider-definition" || d.route.DefinitionRef.Validate() != nil {
		return ErrSignatureIssuerMissing
	}
	if event.SignatureIssuer != d.route.DefinitionRef {
		return ErrSignatureIssuerMismatch
	}
	if event.Signature == "" || event.Kind != EventToolCallDelta || event.ToolCallID == "" || event.ToolName == "" || d.sessionKey == "" || d.route.SessionStoreRef.ID == "" {
		return nil
	}
	if d.signatureDigest == "" {
		digest, err := SignatureContextDigest(d.request, len(d.request.Messages))
		if err != nil {
			return fmt.Errorf("could not bind provider signature context")
		}
		d.signatureDigest = digest
	}
	call := normalize.ToolCall{ID: event.ToolCallID, Type: "function", Name: event.ToolName, Arguments: json.RawMessage(event.ToolArguments)}
	proofs, err := appendSignatureProof(d.state.Signatures, event.Signature, event.SignatureIssuer, d.signatureDigest, call)
	if err != nil {
		return err
	}
	d.state.Signatures = proofs
	return nil
}

func (d *delivery) validateArtifacts(event ResponseEvent) error {
	if len(event.Artifacts) > 0 {
		if len(d.artifactOutputs) == 0 || event.Kind != EventArtifact {
			return fmt.Errorf("operation %q emitted artifacts outside its declared artifact event", d.operationRef.Key())
		}
		for _, artifact := range event.Artifacts {
			if !artifact.Owner.Equal(d.receiver) {
				return fmt.Errorf("response artifact %q is not owned by the selected provider route", artifact.TypeRef.Key())
			}
		}
		if err := d.Operations.ValidateArtifactOutputs(d.operationRef, event.Artifacts, d.clientArtifactOwner(), d.operationRef, d.artifactCounts); err != nil {
			return err
		}
	} else if event.Kind == EventArtifact {
		return fmt.Errorf("operation %q emitted an empty artifact event", d.operationRef.Key())
	}
	if event.Kind == EventResponseComplete {
		return d.Operations.ValidateArtifactOutputCounts(d.operationRef, d.artifactCounts)
	}
	return nil
}

func (d *delivery) projectResult(event ResponseEvent, payload json.RawMessage) error {
	if d.projector == nil {
		return nil
	}
	if d.resultFinalized {
		return fmt.Errorf("operation %q emitted events after its terminal result", d.operationRef.Key())
	}
	if err := d.projector.ConsumeEvent(payload); err != nil {
		return fmt.Errorf("project operation %q result: %w", d.operationRef.Key(), err)
	}
	if event.Kind != EventResponseComplete {
		return nil
	}
	result, err := d.projector.Finalize()
	if err != nil {
		return fmt.Errorf("finalize operation %q result: %w", d.operationRef.Key(), err)
	}
	if err := d.Operations.ValidateResult(d.operationRef, result); err != nil {
		return err
	}
	d.resultFinalized = true
	return nil
}

func (d *delivery) normalizeProviderFailure(evidence *ProviderResponseError) error {
	if err := d.ctx.Err(); err != nil {
		return WrapResponseFailure(ResponseFailureUnknown, err)
	}
	var classifier ResponseOutcomeClassifier
	if selected, configured := d.ErrorClassifiers[d.route.ErrorClassifierRef]; configured {
		classifier, _ = selected.(ResponseOutcomeClassifier)
	} else {
		classifier, _ = d.adapter.(ResponseOutcomeClassifier)
	}
	if classifier == nil {
		return evidence
	}
	outcome := classifier.ClassifyResponseError(evidence.Data())
	// A successful HTTP response remains accepted even if a later terminal
	// event rejects continuity. Never synthesize a status.
	if outcome.Effect != EffectAccepted || outcome.StatusCode != 0 || outcome.Recovery.Effective() != CredentialRecoveryNone {
		return WrapResponseFailure(ResponseFailureUnknown, ErrContinuityRecoveryInvalid)
	}
	var cause error = evidence
	if outcome.ContinuityRecovery != "" && outcome.ContinuityRecovery != ContinuityRecoveryNone {
		if !validContinuityRecovery(outcome, EffectAccepted) {
			return WrapResponseFailure(ResponseFailureUnknown, ErrContinuityRecoveryInvalid)
		}
		if err := d.invalidateLoadedContinuity(d.ctx, d.route, d.request, d.sessionKey, d.session, d.sessionLoaded); err != nil {
			return WrapResponseFailure(ResponseFailureUnknown, err)
		}
		cause = ErrContinuityRestartRequired
	}
	outcome.Message = cause.Error()
	d.classified = &outcome
	return withOutcomeClientFailure(outcome, cause)
}

// fail records the first failure and reports it when the provider caused it.
func (d *delivery) fail(err error) {
	if err == nil || d.failure != nil {
		return
	}
	d.failure = err
	if d.emitEvent != nil {
		d.emitEvent(ResponseEvent{At: time.Now(), Kind: EventResponseError, Error: ClientFailureForError(err)})
	}
	if netpolicy.IsAdmissionError(err) || !providerResponseFailure(d.parent, err) {
		return
	}
	d.evidence = failureEvidence{cause: CauseStreamFailure, effect: EffectAccepted, message: failureCauseText(err)}
	if d.classified != nil {
		d.evidence.cause = d.classified.Cause
		d.reportFailure(*d.classified, err, 0)
		return
	}
	cause := CauseStreamFailure
	if errors.Is(context.Cause(d.parent), ErrOperationDeadline) {
		cause = CauseTimeout
	}
	d.evidence.cause = cause
	d.reportFailure(inferredOutcome(ErrorRetryable, cause, EffectAccepted, 0.9, err), err, 0)
}

// succeed settles a delivered answer: health, session continuity, then usage.
func (d *delivery) succeed(event UsageEvent) {
	ctx := d.parent
	if d.writer.delivered {
		var cancel context.CancelFunc
		ctx, cancel = settlementContext(ctx)
		defer cancel()
	}
	d.reportSuccess(d.route)
	d.release()
	d.saveSession(ctx)
	d.transformMu.Lock()
	d.compatibility.TransformFailures = append(d.compatibility.TransformFailures, d.transformFailures...)
	d.transformMu.Unlock()
	summary := SummarizeCompatibilityPlan(d.compatibility)
	event.CompatibilityPlan = &summary
	event.CompatibilityFidelity = d.compatibility.Fidelity
	event.CompatibilityLosses = cloneLossRecords(d.compatibility.Losses)
	event = event.SanitizeCommon()
	event.Status = "ok"
	if event.FirstByteAt.IsZero() {
		event.FirstByteAt = d.firstByteAt
	}
	if !event.FirstByteAt.IsZero() {
		event.TTFT = event.FirstByteAt.Sub(d.accounting.started)
	}
	if observer, ok := d.Scheduler.gate.(UsageObserver); ok {
		observer.ObserveUsage(d.route, event.Clone())
	}
	if d.emitEvent != nil {
		observed := event.Clone()
		observed.RawUsage = nil
		d.emitEvent(ResponseEvent{At: event.At, Kind: EventResponseComplete, Usage: &observed})
	}
	d.accounting.finishSuccess(ctx, event)
}

func (d *delivery) saveSession(ctx context.Context) {
	if d.sessionKey == "" || d.route.SessionStoreRef.ID == "" || !d.stateChanged && d.state.ResponseID == "" && len(d.state.ProviderData) == 0 && len(d.state.Signatures) == 0 {
		return
	}
	store := d.SessionStores[d.route.SessionStoreRef]
	if store == nil {
		return
	}
	if err := store.Save(ctx, d.route, d.sessionKey, d.state); err != nil && !errors.Is(err, ErrSessionStateSuperseded) && d.OnSessionSaveFailure != nil {
		d.OnSessionSaveFailure()
	}
}
