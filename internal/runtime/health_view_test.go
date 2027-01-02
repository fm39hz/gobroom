package runtime

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func healthViewRoute(id, model string) kernel.Route {
	return kernel.Route{ID: id, NodeID: "node", DisplayPrefix: "acme", CredentialID: "account", ExternalModel: model, Enabled: true}
}

func success(scope kernel.OutcomeScope) kernel.ClassifiedOutcome {
	return kernel.ClassifiedOutcome{Cause: kernel.CauseSuccess, Scope: scope, Confidence: 1}
}

// The view must agree with Usable for every route, whoever caused the block.
func TestHealthViewFollowsBlocksCausedBySiblingRoutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := NewHealthGate()
		first, second := healthViewRoute("first", "one"), healthViewRoute("second", "two")
		gate.ObserveOutcome(first, success(kernel.ScopeRoute))
		time.Sleep(time.Second)
		gate.ObserveOutcome(second, kernel.ClassifiedOutcome{Cause: kernel.CauseRateLimited, Scope: kernel.ScopeConnection, Retry: kernel.RetryAfter, RetryAt: time.Now().Add(time.Hour), Message: "account limit"})
		view := gate.Snapshot()["first"]
		if view.State != RouteCooldown || view.Blocker == nil || view.Blocker.LastError != "account limit" || gate.Usable(first, time.Now()) {
			t.Fatalf("route of a limited account reads %#v", view)
		}
		if view.Route != "acme/one" || view.ConnectionID != "account" || view.ProviderNodeID != "node" {
			t.Fatalf("route is not identified: %#v", view)
		}
		time.Sleep(2 * time.Hour)
		views := gate.Snapshot()
		if views["first"].State == RouteCooldown || views["second"].State != RouteRecovering || !gate.Usable(first, time.Now()) {
			t.Fatalf("an expired cooldown still shows: %#v", views)
		}
	})
}

func TestHealthViewCountsAuthenticationFailures(t *testing.T) {
	gate := NewHealthGate()
	route := healthViewRoute("route", "one")
	gate.ObserveOutcome(route, success(kernel.ScopeRoute))
	gate.ObserveOutcome(route, kernel.ClassifiedOutcome{Cause: kernel.CauseAuth, Scope: kernel.ScopeConnection, Effect: kernel.EffectRejected, Retry: kernel.RetryAfter, Message: "token refused"})
	if gate.Usable(route, time.Now()) {
		t.Fatal("the failure does not block the route")
	}
	if view := gate.Snapshot()["route"]; view.State != RouteInvalid || view.Blocker == nil || view.Blocker.LastCause != kernel.CauseAuth || view.LastCause != kernel.CauseSuccess {
		t.Fatalf("a refused credential reads %#v", view)
	}
}

func TestHealthViewSeparatesOneBlockedOperationFromTheRoute(t *testing.T) {
	gate := NewHealthGate()
	route := healthViewRoute("route", "one")
	chat, image := route, route
	chat.SessionOperationRef = extensions.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}
	image.SessionOperationRef = extensions.Ref{Kind: "operation", ID: "image.generate", ContractVersion: 1}
	limited := kernel.ClassifiedOutcome{Cause: kernel.CauseRateLimited, Scope: kernel.ScopeOperation, Retry: kernel.RetryAfter, RetryAt: time.Now().Add(time.Hour)}
	gate.ObserveOutcome(image, limited)
	if view := gate.Snapshot()["route"]; view.State != RouteCooldown {
		t.Fatalf("the only known operation is blocked, route reads %s", view.State)
	}
	gate.ObserveOutcome(chat, success(kernel.ScopeOperation))
	if view := gate.Snapshot()["route"]; view.State != RouteDegraded || view.Blocker != nil || view.LastCause != kernel.CauseSuccess {
		t.Fatalf("one of two operations is blocked, route reads %s", view.State)
	}
}
