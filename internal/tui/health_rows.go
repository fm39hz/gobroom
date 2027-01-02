package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
)

// routeStateOrder lists routes that need attention first.
var routeStateOrder = []control.RouteState{
	control.RouteInvalid, control.RouteCooldown, control.RouteDegraded, control.RouteRecovering, control.RouteUntested, control.RouteHealthy,
}

func routeStateMeaning(state control.RouteState) string {
	switch state {
	case control.RouteInvalid:
		return "not tried until its configuration changes"
	case control.RouteCooldown:
		return "not tried until the cooldown ends"
	case control.RouteDegraded:
		return "some operations are blocked, see below"
	case control.RouteRecovering:
		return "the last attempt failed; the next request may try it again"
	case control.RouteUntested:
		return "no request has reached it since its configuration changed"
	case control.RouteHealthy:
		return "the last attempt succeeded"
	}
	return "unknown"
}

func healthEntries(values map[string]control.RouteHealthView, providers []providerNode) []entry {
	entries := make([]entry, 0, len(values))
	for id, value := range values {
		entries = append(entries, healthEntry(id, value, providers))
	}
	rank := func(item entry) int {
		return slices.Index(routeStateOrder, item.payload.(control.RouteHealthView).State)
	}
	slices.SortFunc(entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.title, b.title), strings.Compare(a.key, b.key))
	})
	return entries
}

func healthEntry(id string, value control.RouteHealthView, providers []providerNode) entry {
	title := value.Route
	if title == "" {
		title = id
	}
	account := value.ConnectionName
	if account == "" {
		account = value.ConnectionID
	}
	reason := value.RouteHealth // what the state rests on
	if value.Blocker != nil {
		reason = *value.Blocker
	}
	summary := string(value.State)
	switch value.State {
	case control.RouteCooldown:
		summary += " until " + shortTime(reason.CooldownUntil) + " · " + causeText(string(reason.LastCause))
	case control.RouteInvalid, control.RouteRecovering:
		summary += " · " + causeText(string(reason.LastCause))
	}
	if account != "" {
		summary += " · " + account
	}

	r := newReport(string(value.State) + " · " + routeStateMeaning(value.State))
	r.row("Provider", providerLabel(value.ProviderNodeID, providers))
	r.row("Account", account)
	if value.State == control.RouteCooldown {
		r.row("Until", fullTime(reason.CooldownUntil))
	}
	if value.State != control.RouteHealthy && value.State != control.RouteUntested {
		r.row("Cause", causeText(string(reason.LastCause)))
		r.row("Blocks", when(reason.LastScope != "", "the whole "+string(reason.LastScope)))
	}
	r.row("Failures", when(reason.Failures > 0, fmt.Sprintf("%d in a row", reason.Failures)))
	r.row("Last tried", fullTime(reason.LastAttempt))
	r.row("Last ok", when(!reason.LastSuccess.Equal(reason.LastAttempt), fullTime(reason.LastSuccess)))
	if reason.LastError != "" {
		r.section("The provider said")
		r.line(reason.LastError)
	}
	evidence := func(heading string, states []control.RouteHealth, name func(control.RouteHealth) string) {
		// One healthy lane says no more than the verdict above.
		if len(states) == 0 || len(states) == 1 && evidenceStatus(states[0]) == "healthy" {
			return
		}
		r.section(heading)
		for _, state := range states {
			cause := ""
			if status := evidenceStatus(state); status != "healthy" {
				cause = causeText(string(state.LastCause))
			}
			r.line(join(name(state), evidenceStatus(state), cause))
		}
	}
	evidence("Each operation", value.Operations, func(state control.RouteHealth) string { return state.OperationRef.Key() })
	evidence("Sign-in", value.Authentication, func(state control.RouteHealth) string { return string(state.LastScope) })
	r.ids("Route ID", id)
	item := entry{key: id, title: title, summary: summary, filterValue: title + " " + account + " " + string(value.State), payload: value}
	item.show(r)
	return item
}

func evidenceStatus(state control.RouteHealth) string {
	switch {
	case state.Invalid:
		return "invalid"
	case state.CooldownUntil.After(time.Now()):
		return "cooldown until " + fullTime(state.CooldownUntil)
	case state.Failures > 0:
		return "recovering"
	}
	return "healthy"
}

func shortTime(at time.Time) string {
	at = at.Local()
	if at.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("Jan 2 15:04")
}

func fullTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Local().Format("2006-01-02 15:04:05")
}
