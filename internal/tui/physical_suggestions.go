package tui

import (
	"sort"
	"strings"

	"github.com/fm39hz/gobroom/internal/control"
)

// suggestPhysicalName proposes a user-editable identity only when every
// selected route offers the same model, as the daemon names it. It never
// merges routes by itself; the user must review and save the grouping.
func suggestPhysicalName(routes []discoveredRoute) string {
	if len(routes) == 0 {
		return ""
	}
	name := routes[0].ModelName
	for _, route := range routes[1:] {
		if route.ModelName != name {
			return ""
		}
	}
	return name
}

// matchingDiscoveredRoutes returns catalog routes that offer the model of a
// reviewed Physical suggestion. The caller still presents
// every route for user review; this only removes repetitive manual selection.
func matchingDiscoveredRoutes(routes []discoveredRoute, canonicalName string) []discoveredRoute {
	if canonicalName == "" {
		return nil
	}
	matches := make([]discoveredRoute, 0)
	seen := make(map[string]bool)
	for _, route := range routes {
		if route.ID == "" || seen[route.ID] || route.ModelName != canonicalName {
			continue
		}
		seen[route.ID] = true
		matches = append(matches, route)
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].ProviderPrefix != matches[j].ProviderPrefix {
			return matches[i].ProviderPrefix < matches[j].ProviderPrefix
		}
		if matches[i].ExternalID != matches[j].ExternalID {
			return matches[i].ExternalID < matches[j].ExternalID
		}
		return matches[i].ID < matches[j].ID
	})
	return matches
}

func suggestedPhysicalSource(route discoveredRoute, canonicalName string) routeReference {
	if strings.EqualFold(strings.TrimSpace(route.ExternalID), canonicalName) {
		return routeReference{RouteID: route.ID, Fidelity: "exact"}
	}
	return routeReference{RouteID: route.ID, Fidelity: "alias", Evidence: []control.Evidence{{
		Source: "user_assertion", Confidence: 0.5,
		Note: "selected after reviewing the canonical-name suggestion " + canonicalName,
	}}}
}
