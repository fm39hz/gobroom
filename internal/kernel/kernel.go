package kernel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fm39hz/gobroom/internal/artifacts"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/operations"
)

type Kernel struct {
	Snapshots              *SnapshotStore
	Scheduler              *Scheduler
	Adapters               map[string]ProviderAdapter
	ErrorClassifiers       map[extensions.Ref]ErrorClassifier
	UsageSources           map[extensions.Ref]UsageEnricher
	UsageCatalog           *extensions.Snapshot
	UsageLimits            UsageLimits
	UsageCapture           UsageCapturePolicy
	SessionStores          map[extensions.Ref]SessionStore
	Transforms             *RequestTransformRegistry
	ResponseTransforms     *ResponseTransformRegistry
	Features               *FeatureRegistry
	Operations             *operations.Snapshot
	ArtifactStore          *artifacts.Store
	Events                 chan UsageEvent
	OnSessionSaveFailure   func()
	OnRouteFailure         func(context.Context, RouteFailure)
	AcquireCredential      CredentialLeaseResolver
	NetworkContext         func(context.Context, string) (context.Context, error)
	RefreshCredentialLease CredentialLeaseRefresher
	usageMu                sync.RWMutex
	closed                 bool
	usageDropped           atomic.Uint64
	refusedSizes           refusedSizes
}

type FeedbackGate interface {
	Gate
	MarkFailure(Route, ErrorClass, error)
	MarkFailureAfter(Route, ErrorClass, error, time.Duration)
	MarkSuccess(Route)
}

func New(initial Snapshot, gate Gate, buffer int) (*Kernel, error) {
	store, err := NewSnapshotStore(initial)
	if err != nil {
		return nil, err
	}
	if buffer < 1 {
		buffer = 256
	}
	operationSnapshot, err := operations.BuiltinSnapshot()
	if err != nil {
		return nil, fmt.Errorf("build operation catalog: %w", err)
	}
	return &Kernel{Snapshots: store, Scheduler: NewScheduler(gate), Adapters: map[string]ProviderAdapter{}, ErrorClassifiers: map[extensions.Ref]ErrorClassifier{}, UsageSources: map[extensions.Ref]UsageEnricher{}, UsageCatalog: operationSnapshot.ExtensionCatalog(), UsageLimits: DefaultUsageLimits(), SessionStores: map[extensions.Ref]SessionStore{}, Features: NewFeatureRegistry(), Operations: operationSnapshot, Transforms: NewRequestTransformRegistry(), ResponseTransforms: NewResponseTransformRegistry(), Events: make(chan UsageEvent, buffer)}, nil
}

func daemonTransformScope() TransformScope {
	return TransformScope{Kind: TransformScopeDaemon}
}

func (k *Kernel) ValidateTransformBindings(bindings []TransformBinding) error {
	var requestBindings, responseBindings []TransformBinding
	for _, binding := range bindings {
		switch binding.TransformRef.Kind {
		case RequestTransformKind:
			requestBindings = append(requestBindings, binding)
		case ResponseTransformKind:
			responseBindings = append(responseBindings, binding)
		default:
			return fmt.Errorf("transform binding %q has unsupported kind %q", binding.ID, binding.TransformRef.Kind)
		}
	}
	if err := k.Transforms.ValidateBindings(requestBindings); err != nil {
		return err
	}
	return k.ResponseTransforms.ValidateBindings(responseBindings)
}

func (k *Kernel) Resolve(name string) (ResolvedModel, error) {
	return ResolvePublic(k.Snapshots.Load(), name)
}

func (k *Kernel) ResolveNode(name string) (ModelNode, error) {
	return ResolvePublicNode(k.Snapshots.Load(), name)
}

func (k *Kernel) Select(name string, now time.Time) (Route, error) {
	model, err := k.Resolve(name)
	if err != nil {
		return Route{}, err
	}
	return k.Scheduler.Select(model, now)
}

func (k *Kernel) PublishSnapshot(snapshot Snapshot) error { return k.Snapshots.Publish(snapshot) }

func (k *Kernel) EmitUsage(event UsageEvent) bool {
	k.usageMu.RLock()
	defer k.usageMu.RUnlock()
	if k.closed {
		return false
	}
	select {
	case k.Events <- k.admitUsage(event):
		return true
	default:
		k.usageDropped.Add(1)
		return false
	}
}

func (k *Kernel) DroppedUsage() uint64 { return k.usageDropped.Load() }

func (k *Kernel) Close() {
	k.usageMu.Lock()
	defer k.usageMu.Unlock()
	if !k.closed {
		k.closed = true
		close(k.Events)
	}
}

// Execute is the single data-plane orchestration boundary. Provider adapters
// own protocol details; the kernel owns public-model resolution and selection.
func (k *Kernel) Execute(ctx context.Context, req NormalizedRequest, credential Credential, writer http.ResponseWriter) error {
	ctx = context.WithValue(ctx, usageInvocationKey{}, rand.Text())
	if k.ArtifactStore != nil {
		ctx = artifacts.WithStore(ctx, k.ArtifactStore)
	}
	if req.Operation == "" {
		return ErrOperationRequired
	}
	if k.Operations == nil {
		return fmt.Errorf("operation catalog is not initialized")
	}
	snapshot := k.Snapshots.Load()
	resolved, err := ResolvePublic(snapshot, req.Model)
	if err != nil {
		return err
	}
	root, err := ResolvePublicNode(snapshot, req.Model)
	if err != nil {
		return err
	}
	operationRef := extensions.Ref{Kind: "operation", ID: string(req.Operation), ContractVersion: req.OperationContractVersion}
	if definition, exists := k.Operations.Resolve(operationRef); exists && definition.ResourceBounds.DeadlineMillis > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, time.Duration(definition.ResourceBounds.DeadlineMillis)*time.Millisecond, ErrOperationDeadline)
		defer cancel()
	}
	externalRequirements := normalize.ExplicitFeatureRequirements(req.Requirements)
	preparedOperation, err := k.prepareOperation(ctx, &req)
	if err != nil {
		return err
	}
	req.Requirements = mergeRequirements(externalRequirements, preparedOperation.Requirements)
	transformBindings := cloneTransformBindings(snapshot.TransformBindings)
	scopes := []TransformScope{daemonTransformScope()}
	var transformFailures []TransformFailure
	if k.Transforms.Active(transformBindings, daemonTransformScope()) {
		if err := ctx.Err(); err != nil {
			return err
		}
		req = normalize.CloneRequest(req)
		report, err := k.Transforms.ApplyScopesWithReport(ctx, &req, transformBindings, daemonTransformScope())
		if err != nil {
			return err
		}
		transformFailures = append(transformFailures, report.Failures...)
		preparedOperation, err = k.prepareOperation(ctx, &req)
		if err != nil {
			return err
		}
		req.Requirements = mergeRequirements(externalRequirements, preparedOperation.Requirements)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	in := &invocation{
		Kernel: k, snapshot: snapshot, replaySafety: preparedOperation.ReplaySafety, resourceBounds: preparedOperation.ResourceBounds,
		externalRequirements: externalRequirements, transformBindings: transformBindings, material: credential, writer: writer,
	}
	err = in.executeNode(ctx, root, nodeScope{request: req, scopes: scopes, transformFailures: transformFailures, lossPolicy: CompatibilityPolicy{LossCeiling: snapshot.LossCeiling}}, map[string]bool{})
	if errors.Is(err, ErrNoRoute) {
		candidates := make([]Route, 0, len(resolved.Candidates))
		for _, candidate := range resolved.Candidates {
			binding, ok := candidate.OperationBindings[req.Operation]
			if !ok || binding.ContractVersion != req.OperationContractVersion {
				continue
			}
			candidate.SessionOperationRef = operationRef
			candidates = append(candidates, candidate)
		}
		err = &ExecutionFailure{Cause: err, Context: ExecutionRouteContext{Candidates: candidates, OperationRef: operationRef, SnapshotVersion: snapshot.Version}}
	}
	return err
}

func mergeRequirements(required, derived []normalize.FeatureRequirement) []normalize.FeatureRequirement {
	result := make([]normalize.FeatureRequirement, 0, len(required)+len(derived))
	seen := make(map[string]struct{}, cap(result))
	for _, requirement := range append(append([]normalize.FeatureRequirement(nil), required...), derived...) {
		key := requirement.Ref.Key() + "\x00" + string(requirement.Constraints)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, requirement)
	}
	return result
}

func (k *Kernel) prepareOperation(ctx context.Context, request *NormalizedRequest) (operations.Prepared, error) {
	if k.Operations == nil || request == nil {
		return operations.Prepared{}, fmt.Errorf("operation catalog and request are required")
	}
	var openBody operations.ArtifactBodyOpener
	if k.ArtifactStore != nil {
		openBody = func(openCtx context.Context, artifact extensions.ArtifactRef, recipient extensions.Ref) (io.ReadCloser, error) {
			receiver := extensions.ArtifactOwner{Domain: "harness"}
			return k.ArtifactStore.OpenArtifact(openCtx, k.Operations.ExtensionCatalog(), artifact, receiver, recipient)
		}
	}
	prepared, err := k.Operations.PrepareWithArtifactBodies(ctx, *request, openBody)
	if err != nil {
		return operations.Prepared{}, err
	}
	request.ArtifactFacts = cloneOperationArtifactFacts(prepared.ArtifactFacts)
	return prepared, nil
}

func cloneOperationArtifactFacts(facts []normalize.ArtifactFacts) []normalize.ArtifactFacts {
	cloned := make([]normalize.ArtifactFacts, len(facts))
	for index, fact := range facts {
		fact.Value = append(json.RawMessage(nil), fact.Value...)
		cloned[index] = fact
	}
	return cloned
}

func (k *Kernel) adapterForRoute(route Route, request NormalizedRequest, requirements RequestRequirements, transformBindings []TransformBinding, scopes []TransformScope, transformFailures []TransformFailure, lossPolicy CompatibilityPolicy) (ProviderAdapter, CompatibilityPlan) {
	request.ArtifactFacts = nil
	operation := requirements.Operation
	operationBinding, ok := route.OperationBindings[operation]
	if !ok || requirements.OperationContractVersion == 0 || operationBinding.ContractVersion != requirements.OperationContractVersion {
		return nil, CompatibilityPlan{Fidelity: FidelityUnsupported, Reason: "route has no matching operation binding"}
	}
	operationRef := extensions.Ref{Kind: "operation", ID: string(operation), ContractVersion: operationBinding.ContractVersion}
	artifactOutputs, _ := k.Operations.ArtifactOutputs(operationRef)
	if len(artifactOutputs) > 0 && k.ArtifactStore == nil {
		return nil, CompatibilityPlan{Fidelity: FidelityUnsupported, Reason: "response artifact body store is unavailable"}
	}
	adapterIDs := operationBinding.AdapterIDs
	for _, adapterID := range adapterIDs {
		adapter := k.Adapters[adapterID]
		if adapter == nil {
			continue
		}
		requestTransforms := k.Transforms.Plan(transformBindings, scopes...)
		responseTransforms := k.ResponseTransforms.Plan(transformBindings, scopes...)
		compatibilityContext := CompatibilityContext{
			Request: request, Route: route, Operation: operation, Requirements: requirements,
			ActiveResponseTransform: len(responseTransforms) > 0,
			RequestTransformSteps:   requestTransforms,
			ResponseTransformSteps:  responseTransforms,
			ArtifactTransfers:       PlanArtifactTransfers(request, operationRef, route.DefinitionRef),
			TransformFailures:       append([]TransformFailure(nil), transformFailures...),
		}
		if len(artifactOutputs) > 0 {
			compatibilityContext.ArtifactOutputs = append([]extensions.ArtifactOutput(nil), artifactOutputs...)
			compatibilityContext.ArtifactOutputRequired = true
		}
		compatibilityContext.Policy.RequiredFacets = RequiredRequestFacets(request)
		compatibilityContext.Policy.AllowedLosses = append([]string(nil), lossPolicy.AllowedLosses...)
		compatibilityContext.Policy.DeniedLosses = append([]string(nil), lossPolicy.DeniedLosses...)
		compatibilityContext.Policy.LossSources = cloneLossSources(lossPolicy.LossSources)
		compatibilityContext.Policy.LossCeiling = cloneLossCeiling(lossPolicy.LossCeiling)
		for _, event := range RequiredResponseEvents(request) {
			compatibilityContext.Policy.RequiredFacets = append(compatibilityContext.Policy.RequiredFacets, ResponseEventFacet(event))
		}
		if len(artifactOutputs) > 0 {
			compatibilityContext.Policy.RequiredFacets = append(compatibilityContext.Policy.RequiredFacets, ResponseEventFacet(EventArtifact))
		}
		plan := adapter.PlanCompatibility(compatibilityContext)
		policy := compatibilityContext.Policy
		policy.RequiredFacets = append(policy.RequiredFacets, FacetWireResponse)
		plan = ComposeCompatibilityPlan([][]FacetMapping{plan.Mappings}, policy)
		plan = cloneCompatibilityPlanContext(plan, compatibilityContext)
		if !plan.Supported || (plan.Fidelity != FidelityNative && plan.Fidelity != FidelityTranslated && plan.Fidelity != FidelityLossy) {
			continue
		}
		return adapter, plan
	}
	return nil, CompatibilityPlan{Fidelity: FidelityUnsupported, Reason: "no adapter satisfies the effective compatibility policy"}
}

func cloneLossSources(sources map[string][]string) map[string][]string {
	if sources == nil {
		return nil
	}
	clone := make(map[string][]string, len(sources))
	for id, nodes := range sources {
		clone[id] = append([]string(nil), nodes...)
	}
	return clone
}

func requestSessionKey(request NormalizedRequest) string {
	if request.Session.ID != "" {
		return request.Session.ID
	}
	return request.Session.Conversation
}

func hasBodyArtifacts(artifacts []extensions.ArtifactRef) bool {
	for _, artifact := range artifacts {
		if artifact.Body != nil {
			return true
		}
	}
	return false
}

type operationEventEnvelope struct {
	Kind     string         `json:"kind"`
	Sequence uint64         `json:"sequence"`
	ItemID   string         `json:"itemId,omitempty"`
	Content  map[string]any `json:"content"`
}

func operationEventPayload(event ResponseEvent, sequence uint64) (json.RawMessage, error) {
	content := make(map[string]any)
	for key, value := range map[string]string{
		"responseId": event.ResponseID, "contentType": event.ContentType, "blockType": event.BlockType,
		"stopReason": event.StopReason, "text": event.Text, "toolCallId": event.ToolCallID,
		"toolName": event.ToolName, "toolArguments": event.ToolArguments, "signature": event.Signature,
		"wireFormat": string(event.WireFormat),
	} {
		if value != "" {
			content[key] = value
		}
	}
	if event.SignatureIssuer.ID != "" {
		content["signatureIssuer"] = event.SignatureIssuer.Key()
	}
	if event.Error != (ClientFailure{}) {
		content["error"] = event.Error
	}
	if event.Index != 0 {
		content["index"] = event.Index
	}
	if event.Usage != nil {
		content["usage"] = map[string]any{
			"inputTokens": event.Usage.InputTokens, "outputTokens": event.Usage.OutputTokens,
			"estimatedCost": event.Usage.EstimatedCost, "status": event.Usage.Status,
		}
	}
	if len(event.Artifacts) > 0 {
		metadata := make([]map[string]any, 0, len(event.Artifacts))
		for _, artifact := range event.Artifacts {
			metadata = append(metadata, map[string]any{
				"typeRef": artifact.TypeRef, "role": artifact.Role, "mediaType": artifact.MediaType,
				"sizeBytes": artifact.SizeBytes, "sensitivity": artifact.Sensitivity,
			})
		}
		content["artifacts"] = metadata
	}
	payload, err := json.Marshal(operationEventEnvelope{Kind: string(event.Kind), Sequence: sequence, ItemID: event.ItemID, Content: content})
	if err != nil {
		return nil, fmt.Errorf("encode operation response event: %w", err)
	}
	return payload, nil
}

func PhysicalSourceAllowed(node ModelNode, source MemberRef) bool {
	if source.Fidelity == FidelityExact {
		return true
	}
	if source.Fidelity == FidelityAlias {
		return len(source.Evidence) > 0
	}
	if source.Fidelity == FidelityCompatible {
		return node.AllowCompatibleSources
	}
	if source.Fidelity == FidelityDynamic {
		return node.AllowDynamicSources
	}
	return false
}

type responseEventWriter interface{ ResponseEvent(ResponseEvent) }

func responseEventSink(writer http.ResponseWriter) func(ResponseEvent) {
	if sink, ok := writer.(responseEventWriter); ok {
		return sink.ResponseEvent
	}
	return nil
}

func requestClass(req NormalizedRequest) string {
	contextBucket := "empty"
	if len(req.Messages) > 32 {
		contextBucket = "large"
	} else if len(req.Messages) > 8 {
		contextBucket = "medium"
	} else if len(req.Messages) > 0 {
		contextBucket = "small"
	}
	class := struct {
		Operation                                extensions.Ref   `json:"operation"`
		Format                                   normalize.Format `json:"format"`
		Stream, Vision, Audio, Video, PDF, Tools bool
		Thinking, Context                        string
		MinimumContextTokens                     int64
		RequireExactEffort                       bool
	}{extensions.Ref{Kind: "operation", ID: string(req.Operation), ContractVersion: req.OperationContractVersion}, req.SourceFormat, req.Stream, req.Modalities.Vision, req.Modalities.AudioInput, req.Modalities.VideoInput, req.Modalities.PDF, len(req.Tools) > 0, req.Thinking.Effort, contextBucket, req.MinimumContextTokens, req.RequireExactEffort}
	encoded, _ := json.Marshal(class)
	return string(encoded)
}

func retryAfterDuration(value string) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if parsed, err := http.ParseTime(value); err == nil {
		if delay := time.Until(parsed); delay > 0 {
			return delay
		}
	}
	return 0
}

func classifyOutcome(adapter ProviderAdapter, status int, headers http.Header, body []byte, class ErrorClass) ClassifiedOutcome {
	if rich, ok := adapter.(OutcomeClassifier); ok {
		outcome := rich.ClassifyOutcome(status, headers, body)
		outcome.Class = class
		if outcome.Effect == "" {
			outcome.Effect = inferUpstreamEffect(status, outcome.Cause)
		}
		return outcome
	}
	outcome := ClassifiedOutcome{Class: class, Scope: ScopeRoute, Confidence: 0.5, Evidence: []EvidenceSource{EvidenceErrorBody}, StatusCode: status, Message: strings.TrimSpace(string(body))}
	switch {
	case status == 401:
		outcome.Cause, outcome.Retry = CauseAuth, RetryNever
		outcome.Scope = ScopeConnection
	case status == 403:
		outcome.Cause, outcome.Retry = CausePermission, RetryNever
	case status == 429:
		outcome.Cause, outcome.Retry = CauseRateLimited, RetryAfter
	case status >= 500:
		outcome.Cause, outcome.Retry = CauseCapacity, RetryAfter
	case status >= 400:
		outcome.Cause, outcome.Retry = CauseRequestInvalid, RetryNever
	default:
		outcome.Cause, outcome.Retry = CauseUnknown, RetryUnknown
	}
	outcome.Effect = inferUpstreamEffect(status, outcome.Cause)
	return outcome
}

func inferUpstreamEffect(status int, cause OutcomeCause) UpstreamEffect {
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return EffectAccepted
	}
	if status < 400 || status >= 500 || status == http.StatusRequestTimeout || status == http.StatusConflict {
		return EffectUnknown
	}
	switch cause {
	case CauseRequestInvalid, CauseCapability, CauseModelNotFound, CauseAuth, CausePermission, CauseQuotaExhausted, CauseRateLimited:
		return EffectRejected
	default:
		return EffectUnknown
	}
}

func canReplayAfterDispatch(safety operations.ReplaySafety, effect UpstreamEffect) bool {
	return safety == operations.ReplayOnRejection && effect == EffectRejected
}

func deriveIssuerIdempotencyKey(clientKey string, route Route, operation extensions.Ref) string {
	hasher := sha256.New()
	for _, part := range []string{"gobroom/idempotency/v1", clientKey, route.DefinitionRef.Key(), route.NodeID, route.BaseURL, route.CredentialID, route.ExternalModel, string(route.Protocol), operation.Key()} {
		_, _ = hasher.Write([]byte(part))
		_, _ = hasher.Write([]byte{0})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func kernelErrorClass(err error) ErrorClass {
	if err == nil {
		return ErrorRetryable
	}
	return ErrorCooldown
}
