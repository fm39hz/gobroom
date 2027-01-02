package kernel

import (
	"context"
	"errors"
	"slices"
	"time"
)

const toolSupportUnpublished = "tool support is not published; tried after routes that confirm it"

// unconfirmedRoute is a route set aside until every confirmed one has failed.
type unconfirmedRoute struct {
	route Route
	scope nodeScope
}

// admits decides whether a route can carry a request. unconfirmed means it
// can, unless the provider turns out not to support tools.
//
// Many providers publish no capabilities at all. Tools are the one unknown
// worth trying: agents send them with every request, so refusing would leave
// those providers unused. Unknown media support still rules a route out.
func (k *Kernel) admits(route Route, requirements RequestRequirements, now time.Time) (ok, unconfirmed bool, reason string) {
	checked := requirements
	if slices.Contains(requirements.Capabilities, CapabilityTools) && toolSupportUnknown(route.Profile) {
		unconfirmed = true
		checked.Capabilities = slices.DeleteFunc(slices.Clone(requirements.Capabilities), func(name string) bool { return name == CapabilityTools })
	}
	if ok, reason = Eligible(route, checked); !ok {
		return false, false, reason
	}
	if refused, why := k.refusedSizes.refuses(route, requirements, now); refused {
		return false, false, why
	}
	if ok, reason = k.Features.Evaluate(route, requirements.Features); !ok {
		return false, false, reason
	}
	return true, unconfirmed, ""
}

func toolSupportUnknown(profile CapabilityProfile) bool {
	tools, published := profile[CapabilityTools]
	return !published || tools.State == "" || tools.State == SupportUnknown
}

// executeUnconfirmed tries the routes the walk set aside, in the order it met
// them. A refusal may only mean "no tools here", so it never stops the others;
// an unknown or accepted effect still does.
func (in *invocation) executeUnconfirmed(ctx context.Context) error {
	in.tryUnconfirmed = true
	for _, item := range in.unconfirmed {
		if err := ctx.Err(); err != nil {
			return err
		}
		started := time.Now()
		result := in.executeRoute(ctx, item.route, item.scope)
		in.observeRouteFailure(ctx, item.route, result, false, time.Since(started))
		if !result.next {
			return result.err
		}
	}
	return ErrNoRoute
}

func (in *invocation) walk(ctx context.Context, root ModelNode, scope nodeScope) error {
	err := in.executeNode(ctx, root, scope, map[string]bool{})
	if errors.Is(err, ErrNoRoute) && len(in.unconfirmed) > 0 {
		return in.executeUnconfirmed(ctx)
	}
	return err
}
