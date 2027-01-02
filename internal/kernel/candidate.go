package kernel

import (
	"context"
	"fmt"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/operations"
)

// candidatePlan is a route proven able to serve the request. Making it acquires
// nothing, so abandoning it needs no cleanup.
type candidatePlan struct {
	route           Route
	request         NormalizedRequest
	requirements    RequestRequirements
	operationRef    extensions.Ref
	scopes          []TransformScope
	adapter         ProviderAdapter
	compatibility   CompatibilityPlan
	receiver        extensions.ArtifactOwner
	artifactOutputs []operations.ArtifactOutput
	projector       operations.ResultProjector
	idempotency     IdempotencyPolicy
	idempotencyKey  string
	sessionKey      string
	session         SessionState
	sessionLoaded   bool
}

// planCandidate returns a nil plan together with the verdict that rules the
// route out.
func (in *invocation) planCandidate(ctx context.Context, route Route, parent nodeScope) (*candidatePlan, verdict) {
	targets := []TransformScope{{Kind: TransformScopeRoute, ID: route.ID}}
	if route.NodeID != "" {
		targets = append(targets, TransformScope{Kind: TransformScopeProvider, ID: route.NodeID})
	}
	if route.CredentialID != "" {
		targets = append(targets, TransformScope{Kind: TransformScopeConnection, ID: route.CredentialID})
	}
	scope, err := in.applyTransforms(ctx, parent, targets...)
	if err != nil {
		return nil, settled(err)
	}
	request := scope.request
	requirements := CompileRequirements(request)
	binding, ok := route.OperationBindings[requirements.Operation]
	if !ok || binding.ContractVersion != requirements.OperationContractVersion {
		return nil, notApplicable("route does not offer this operation")
	}
	operationRef := extensions.Ref{Kind: "operation", ID: string(requirements.Operation), ContractVersion: requirements.OperationContractVersion}
	route.ErrorClassifierRef = binding.ErrorClassifierRef
	route.UsageSourceRef = binding.UsageSourceRef
	route.UsageOptions = binding.UsageOptions
	route.SessionStoreRef = binding.SessionStoreRef
	route.SessionOperationRef = operationRef
	session, sessionLoaded, err := in.restoreCandidateSession(ctx, route, &request)
	if err != nil {
		return nil, settled(err)
	}
	artifactOutputs, _ := in.Operations.ArtifactOutputs(operationRef)
	if len(artifactOutputs) > 0 && in.ArtifactStore == nil {
		return nil, tryNext(ErrorCapability, fmt.Errorf("response artifact body store is unavailable"))
	}
	receiver := extensions.ArtifactOwner{
		Domain: "provider", IssuerRef: &route.DefinitionRef,
		ProviderDefinitionID: route.DefinitionID, ConnectionID: route.CredentialID,
		ModelIdentity: route.ExternalModel, ClientContract: string(request.SourceFormat),
		SessionID: requestSessionKey(request),
	}
	if err := in.Operations.ValidateArtifactsForConsumer(operationRef, request.Artifacts, receiver, route.DefinitionRef); err != nil {
		return nil, tryNext(ErrorCapability, err)
	}
	if in.ArtifactStore == nil && hasBodyArtifacts(request.Artifacts) {
		return nil, tryNext(ErrorCapability, fmt.Errorf("artifact body store is unavailable"))
	}
	if eligible, reason := Eligible(route, requirements); !eligible {
		return nil, notApplicable(reason)
	}
	if refused, reason := in.refusedSizes.refuses(route, requirements, time.Now()); refused {
		return nil, notApplicable(reason)
	}
	if eligible, reason := in.Features.Evaluate(route, requirements.Features); !eligible {
		return nil, notApplicable(reason)
	}
	adapter, compatibility := in.adapterForRoute(route, request, requirements, in.transformBindings, scope.scopes, scope.transformFailures, scope.lossPolicy)
	if adapter == nil {
		return nil, notApplicable("no adapter can carry this request within the loss policy")
	}
	plan := &candidatePlan{
		route: route, request: request, requirements: requirements, operationRef: operationRef,
		scopes: scope.scopes, adapter: adapter, compatibility: compatibility,
		receiver: receiver, artifactOutputs: artifactOutputs, idempotency: binding.Idempotency[adapter.ID()],
		sessionKey: requestSessionKey(parent.request), session: session, sessionLoaded: sessionLoaded,
	}
	if in.replaySafety == operations.ReplayWithKey && request.Transport.IdempotencyKey != "" && plan.idempotency.Validate() == nil {
		plan.idempotencyKey = deriveIssuerIdempotencyKey(request.Transport.IdempotencyKey, route, operationRef)
	}
	if definition, exists := in.Operations.Resolve(operationRef); exists && definition.ResultSchemaRef != nil {
		if plan.projector, err = in.Operations.NewResultProjector(operationRef); err != nil {
			return nil, tryNext(ErrorCapability, err)
		}
	}
	return plan, verdict{}
}

// clientArtifactOwner owns artifacts disclosed to the calling client.
func (p *candidatePlan) clientArtifactOwner() extensions.ArtifactOwner {
	return extensions.ArtifactOwner{Domain: "harness", ClientContract: string(p.request.SourceFormat), SessionID: requestSessionKey(p.request)}
}
