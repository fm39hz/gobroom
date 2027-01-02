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
		summary += " until " + shortTime(reason.CooldownUntil) + " · " + string(reason.LastCause)
	case control.RouteInvalid, control.RouteRecovering:
		summary += " · " + string(reason.LastCause)
	}
	if account != "" {
		summary += " · " + account
	}

	var detail strings.Builder
	line := func(label, text string) {
		if text != "" {
			fmt.Fprintf(&detail, "\n%-10s %s", label, text)
		}
	}
	detail.WriteString("Route health\n")
	line("Route", title)
	line("Provider", providerLabel(value.ProviderNodeID, providers))
	line("Account", account)
	line("State", string(value.State)+" · "+routeStateMeaning(value.State))
	if value.State == control.RouteCooldown {
		line("Until", fullTime(reason.CooldownUntil))
	}
	line("Cause", string(reason.LastCause))
	line("Applies to", string(reason.LastScope))
	line("Failures", fmt.Sprintf("%d in a row · %d successes", reason.Failures, reason.Successes))
	line("Attempt", fullTime(reason.LastAttempt))
	line("Success", fullTime(reason.LastSuccess))
	if reason.LastEvidence != "" {
		line("Evidence", fmt.Sprintf("%s · confidence %.2f", reason.LastEvidence, reason.Confidence))
	}
	if reason.LastError != "" {
		detail.WriteString("\n\nLast error\n" + reason.LastError)
	}
	evidence := func(heading string, states []control.RouteHealth, name func(control.RouteHealth) string) {
		if len(states) == 0 {
			return
		}
		detail.WriteString("\n\n" + heading)
		for _, state := range states {
			fmt.Fprintf(&detail, "\n%s · %s · %s · %d failures", name(state), evidenceStatus(state), state.LastCause, state.Failures)
		}
	}
	evidence("Operation health", value.Operations, func(state control.RouteHealth) string { return state.OperationRef.Key() })
	evidence("Authentication health (credential epoch)", value.Authentication, func(state control.RouteHealth) string { return string(state.LastScope) })
	detail.WriteString("\n\nInternal route ID\n" + id)
	return entry{key: id, title: title, summary: summary, detail: detail.String(), filterValue: title + " " + account + " " + string(value.State), payload: value}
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
