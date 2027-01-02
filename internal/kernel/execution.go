package kernel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/operations"
)

// invocation holds what one client request fixes before routing starts. While
// the model graph is walked only the unconfirmed routes change.
//
// Execution runs in named stages, one file each:
//
//	execution.go         walk the model graph and order members and routes
//	admission.go         match a route to the request; defer unconfirmed ones
//	candidate.go         decide, acquiring nothing, whether a route can serve
//	attempt.go           own one route: authority, prepare, dispatch, rejection
//	attempt_response.go  deliver an accepted response and settle it
//	outcome.go           report evidence to the runtime gate
type invocation struct {
	*Kernel
	snapshot             Snapshot
	replaySafety         operations.ReplaySafety
	resourceBounds       extensions.ResourceBounds
	externalRequirements []normalize.FeatureRequirement
	transformBindings    []TransformBinding
	material             Credential
	writer               http.ResponseWriter

	unconfirmed    []unconfirmedRoute
	tryUnconfirmed bool
}

// nodeScope is what a model node hands down to its members.
type nodeScope struct {
	request           NormalizedRequest
	scopes            []TransformScope
	transformFailures []TransformFailure
	lossPolicy        CompatibilityPolicy
}

// verdict is the only way a route reports back to its member. Either the
// invocation is settled (a nil err means delivered), or the next route may run.
type verdict struct {
	next  bool
	class ErrorClass
	err   error

	// Diagnostics only: neither field decides what runs next.
	skipped  bool
	evidence failureEvidence
}

func settled(err error) verdict                   { return verdict{err: err} }
func tryNext(class ErrorClass, err error) verdict { return verdict{next: true, class: class, err: err} }

// notApplicable rules a route out without blaming it.
func notApplicable(reason string) verdict {
	return verdict{next: true, evidence: failureEvidence{message: reason}}
}

func (in *invocation) applyTransforms(ctx context.Context, scope nodeScope, targets ...TransformScope) (nodeScope, error) {
	scope.scopes = append(append([]TransformScope(nil), scope.scopes...), targets...)
	scope.transformFailures = append([]TransformFailure(nil), scope.transformFailures...)
	if !in.Transforms.Active(in.transformBindings, targets...) {
		return scope, nil
	}
	scope.request = normalize.CloneRequest(scope.request)
	report, err := in.Transforms.ApplyScopesWithReport(ctx, &scope.request, in.transformBindings, targets...)
	if err != nil {
		return scope, err
	}
	scope.transformFailures = append(scope.transformFailures, report.Failures...)
	prepared, err := in.prepareOperation(ctx, &scope.request)
	if err != nil {
		return scope, err
	}
	scope.request.Requirements = mergeRequirements(in.externalRequirements, prepared.Requirements)
	return scope, nil
}

func (in *invocation) executeNode(ctx context.Context, node ModelNode, scope nodeScope, stack map[string]bool) error {
	if stack[node.ID] {
		return fmt.Errorf("model cycle at %q", node.ID)
	}
	stack[node.ID] = true
	defer delete(stack, node.ID)
	scope.lossPolicy = AddLossPolicy(scope.lossPolicy, node.ID, node.LossPolicy)
	if scope.request.Thinking.Mode == "" || scope.request.Thinking.Mode == "inherit" {
		if node.Reasoning.Mode != "" && node.Reasoning.Mode != "inherit" {
			scope.request.Thinking = node.Reasoning
		}
	}
	scope, err := in.applyTransforms(ctx, scope, TransformScope{Kind: TransformScopeModel, ID: node.ID})
	if err != nil {
		return err
	}
	// A strategy that stops here also gives up the routes this node set aside.
	setAside := len(in.unconfirmed)
	members := in.Scheduler.Plan(node)
	if node.Kind == ModelPhysical && node.Strategy == StrategyPriorityFallback {
		members = in.priorityPlan(in.snapshot, node, scope.request, members)
	}
	for _, member := range members {
		if err := ctx.Err(); err != nil {
			return err
		}
		if member.Kind == MemberModel {
			child, ok := in.snapshot.Nodes[member.ID]
			if !ok {
				return fmt.Errorf("unknown model node %q", member.ID)
			}
			err := in.executeNode(ctx, child, scope, stack)
			if !errors.Is(err, ErrNoRoute) {
				return err
			}
			if in.Scheduler.OnFailure(node, StrategyFailure{NodeID: node.ID, Member: member, Class: ErrorRetryable, Err: err}) == FailureStop {
				in.unconfirmed = in.unconfirmed[:setAside]
				return err
			}
			continue
		}
		result := in.executeRouteMember(ctx, node, member, scope)
		if !result.next {
			return result.err
		}
		if in.Scheduler.OnFailure(node, StrategyFailure{NodeID: node.ID, Member: member, Class: result.class, Err: result.err}) == FailureStop {
			in.unconfirmed = in.unconfirmed[:setAside]
			return ErrNoRoute
		}
	}
	return ErrNoRoute
}

// executeRouteMember tries the member's routes in order. When none settles the
// invocation it returns the last failure a route reported.
func (in *invocation) executeRouteMember(ctx context.Context, node ModelNode, member MemberRef, scope nodeScope) verdict {
	last := tryNext(ErrorRetryable, ErrNoRoute)
	for _, route := range in.rankedRoutes(node, member, scope.request) {
		started := time.Now()
		result := in.executeRoute(ctx, route, scope)
		stopped := result.next && result.class == ErrorTerminal && in.Scheduler.OnFailure(node, StrategyFailure{NodeID: node.ID, Member: member, Class: result.class, Err: result.err}) == FailureStop
		in.observeRouteFailure(ctx, route, result, stopped, time.Since(started))
		if !result.next {
			return result
		}
		if result.class != "" {
			last.class = result.class
		}
		if result.err != nil {
			last.err = result.err
		}
		if stopped {
			return settled(result.err)
		}
	}
	return last
}

func (in *invocation) rankedRoutes(node ModelNode, member MemberRef, request NormalizedRequest) []Route {
	candidates := resolveRouteMember(in.snapshot, member)
	for index := range candidates {
		candidates[index].SessionOperationRef = extensions.Ref{Kind: "operation", ID: string(request.Operation), ContractVersion: request.OperationContractVersion}
	}
	routes := in.Scheduler.RankRoutesForSession(candidates, time.Now(), requestClass(request), request.Session.ID)
	if node.Kind == ModelPhysical && !PhysicalSourceAllowed(node, member) {
		return nil
	}
	if preferred := request.Transport.PreferredConnectionID; preferred != "" {
		for i, route := range routes {
			if route.CredentialID == preferred {
				return append([]Route{route}, append(routes[:i:i], routes[i+1:]...)...)
			}
		}
	}
	return routes
}

func (in *invocation) executeRoute(ctx context.Context, route Route, scope nodeScope) verdict {
	// Keep network selection local to this route. A preflight rejection has
	// performed no provider work and may safely try the next one.
	if in.NetworkContext != nil {
		selected, err := in.NetworkContext(ctx, route.CredentialID)
		if err != nil {
			return tryNext(ErrorRetryable, err)
		}
		ctx = selected
	}
	plan, rejected := in.planCandidate(ctx, route, scope)
	if plan == nil {
		rejected.skipped = rejected.next
		return rejected
	}
	return in.attempt(ctx, plan)
}
