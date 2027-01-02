package runtime

import (
	"sort"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
)

// RouteState is the one-word answer to "would this route be tried now?".
type RouteState string

const (
	RouteUntested   RouteState = "untested"   // no request has reached it since its configuration changed
	RouteHealthy    RouteState = "healthy"    // its last attempt succeeded
	RouteRecovering RouteState = "recovering" // it failed, and the next request may try it again
	RouteDegraded   RouteState = "degraded"   // some of its operations are blocked, others work
	RouteCooldown   RouteState = "cooldown"   // skipped until CooldownUntil
	RouteInvalid    RouteState = "invalid"    // skipped until its configuration changes
)

// RouteHealthView describes one route as of the moment it was read. The
// embedded evidence is operational only; authentication has its own list, so
// neither hides the other. Blocker is whichever evidence keeps the route from
// being tried. It may belong to the connection or provider and come from
// another route.
type RouteHealthView struct {
	State          RouteState `json:"state"`
	Route          string     `json:"route,omitempty"`
	ProviderNodeID string     `json:"providerNodeId,omitempty"`
	ConnectionID   string     `json:"connectionId,omitempty"`
	ConnectionName string     `json:"connectionName,omitempty"` // filled by the daemon, which owns the names
	RouteHealth
	Blocker        *RouteHealth  `json:"blocker,omitempty"`
	Operations     []RouteHealth `json:"operations,omitempty"`
	Authentication []RouteHealth `json:"authentication,omitempty"`
}

func (g *HealthGate) Snapshot() map[string]RouteHealthView {
	now := time.Now()
	g.mu.RLock()
	defer g.mu.RUnlock()
	result := make(map[string]RouteHealthView, len(g.routes))
	for id, state := range g.routes {
		result[id] = RouteHealthView{RouteHealth: state}
	}
	for key, state := range g.scoped {
		if key.lane == HealthAuthentication {
			for routeID, route := range g.routeRefs {
				if !healthKeyAppliesToRoute(key, route) {
					continue
				}
				view := result[routeID]
				view.Authentication = append(view.Authentication, state)
				result[routeID] = view
			}
			continue
		}
		if key.scope != kernel.ScopeOperation {
			continue
		}
		view := result[key.route]
		view.Operations = append(view.Operations, state)
		result[key.route] = view
	}
	for id, view := range result {
		sort.Slice(view.Operations, func(i, j int) bool {
			return view.Operations[i].OperationRef.Key() < view.Operations[j].OperationRef.Key()
		})
		sort.Slice(view.Authentication, func(i, j int) bool {
			if view.Authentication[i].LastScope != view.Authentication[j].LastScope {
				return view.Authentication[i].LastScope < view.Authentication[j].LastScope
			}
			return view.Authentication[i].OperationRef.Key() < view.Authentication[j].OperationRef.Key()
		})
		if route, known := g.routeRefs[id]; known {
			view.Route, view.ProviderNodeID, view.ConnectionID = route.Label(), route.NodeID, route.CredentialID
			g.summarizeLocked(&view, route, now)
		} else {
			view.State = view.RouteHealth.state(now) // no configuration left to weigh it against
		}
		result[id] = view
	}
	return result
}

// summarizeLocked derives the state from the same evidence Usable reads, as of
// now. The stored per-route projection is only as fresh as the route's own last
// attempt: it misses a block another route of the same account ran into.
func (g *HealthGate) summarizeLocked(view *RouteHealthView, route kernel.Route, now time.Time) {
	var latest, operational, blocker, blockedOperation RouteHealth
	route.SessionOperationRef = extensions.Ref{} // operations are weighed below
	for key := range healthKeys(route) {
		state, exists := g.scoped[key]
		if !exists {
			continue
		}
		blocker = worse(blocker, state, now)
		if key.lane == HealthOperational {
			operational = worse(operational, state, now)
			latest = later(latest, state)
		}
	}
	operations := map[extensions.Ref]bool{} // operation → blocked
	weigh := func(state RouteHealth) {
		operations[state.OperationRef] = operations[state.OperationRef] || state.blocked(now)
		blockedOperation = worse(blockedOperation, state, now)
	}
	for _, state := range view.Operations {
		weigh(state)
		latest = later(latest, state)
	}
	for _, state := range view.Authentication {
		if state.LastScope == kernel.ScopeOperation {
			weigh(state)
		}
	}
	stopped := 0
	for _, isBlocked := range operations {
		if isBlocked {
			stopped++
		}
	}
	if !blocker.blocked(now) && stopped > 0 && stopped == len(operations) {
		blocker = blockedOperation
	}
	if operational.blocked(now) {
		view.RouteHealth = operational
	} else if !latest.LastAttempt.IsZero() {
		view.RouteHealth = latest
	}
	switch {
	case blocker.blocked(now):
		view.State, view.Blocker = blocker.state(now), &blocker
	case stopped > 0:
		view.State = RouteDegraded
	default:
		view.State = view.RouteHealth.state(now)
	}
}

// worse picks the evidence that blocks a route for longer.
func worse(current, candidate RouteHealth, now time.Time) RouteHealth {
	if !candidate.blocked(now) || current.blocked(now) && !candidate.outlasts(current) {
		return current
	}
	return candidate
}

func later(current, candidate RouteHealth) RouteHealth {
	if candidate.LastAttempt.After(current.LastAttempt) {
		return candidate
	}
	return current
}

func (state RouteHealth) blocked(now time.Time) bool {
	return state.Invalid || state.CooldownUntil.After(now)
}

// outlasts reports whether state keeps a route blocked longer than other does.
func (state RouteHealth) outlasts(other RouteHealth) bool {
	if state.Invalid != other.Invalid {
		return state.Invalid
	}
	return state.CooldownUntil.After(other.CooldownUntil)
}

func (state RouteHealth) state(now time.Time) RouteState {
	switch {
	case state.Invalid:
		return RouteInvalid
	case state.CooldownUntil.After(now):
		return RouteCooldown
	case state.LastAttempt.IsZero():
		return RouteUntested
	case state.Failures > 0:
		return RouteRecovering
	default:
		return RouteHealthy
	}
}
