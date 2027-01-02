package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/modelgraph"
)

type workspaceCatalog struct {
	Title      string
	Rows       []entry
	Candidates []entry
}

type workspaceMissingReference struct {
	Kind, ID string
}

func buildWorkspaceCatalog(owner entry, raw map[sectionID]json.RawMessage, client modelWorkspaceClient, showAll ...bool) (workspaceCatalog, error) {
	title := owner.title
	if title == "" {
		title = owner.key
	}
	catalog := workspaceCatalog{Title: title}
	sectionJSON := func(id sectionID) json.RawMessage {
		value := raw[id]
		if len(value) == 0 {
			return json.RawMessage("[]")
		}
		return value
	}
	buildModels := func() (modelWorkspace, error) {
		client.connections = sectionJSON(sectionConnections)
		return client.Build(
			sectionJSON(sectionDiscovered),
			sectionJSON(sectionPhysical),
			sectionJSON(sectionComboModels),
		)
	}

	switch value := owner.payload.(type) {
	case providerNode:
		catalog.Title = "Connections"
		if catalog.Title == owner.key || catalog.Title == "" {
			catalog.Title = value.Name
		}
		rows, err := makeEntries(control.ConnectionsList.Name(), sectionJSON(sectionConnections), client.providers)
		if err != nil {
			return workspaceCatalog{}, fmt.Errorf("build provider connections: %w", err)
		}
		for _, row := range rows {
			if row.parentID == value.ID {
				catalog.Rows = append(catalog.Rows, row)
			}
		}
		return catalog, nil

	case connection:
		catalog.Title = "Account models"
		if catalog.Title == owner.key || catalog.Title == "" {
			catalog.Title = value.Name
		}
		if !value.Enabled {
			return catalog, nil
		}
		models, err := buildModels()
		if err != nil {
			return workspaceCatalog{}, err
		}
		for _, row := range models.Discovered {
			route, ok := row.payload.(discoveredRoute)
			if !ok {
				continue
			}
			for _, evidence := range route.ConnectionAvailability {
				if evidence.ConnectionID != value.ID || !connectionEvidenceAllowsRoute(evidence) {
					continue
				}
				catalog.Rows = append(catalog.Rows, row)
				break
			}
		}
		return catalog, nil

	case discoveredRoute:
		catalog.Title = "Account availability"
		if catalog.Title == owner.key || catalog.Title == "" {
			catalog.Title = value.ProviderPrefix + "/" + value.ExternalID
		}
		connectionIDs := make(map[string]struct{}, len(value.ConnectionAvailability))
		for _, evidence := range value.ConnectionAvailability {
			if evidence.ConnectionID != "" {
				connectionIDs[evidence.ConnectionID] = struct{}{}
			}
		}
		rows, err := makeEntries(control.ConnectionsList.Name(), sectionJSON(sectionConnections), client.providers)
		if err != nil {
			return workspaceCatalog{}, fmt.Errorf("build discovered route connections: %w", err)
		}
		for _, row := range rows {
			if _, ok := connectionIDs[row.key]; ok {
				catalog.Rows = append(catalog.Rows, row)
			}
		}
		return catalog, nil

	case physicalModel:
		catalog.Title = "Ordered sources"
		if catalog.Title == owner.key || catalog.Title == "" {
			catalog.Title = value.Name
		}
		models, err := buildModels()
		if err != nil {
			return workspaceCatalog{}, err
		}
		routesByID := make(map[string]entry, len(models.Discovered))
		for _, route := range models.Discovered {
			if payload, ok := route.payload.(discoveredRoute); ok {
				routesByID[payload.ID] = route
			}
		}
		matches := map[string]bool{}
		canonical := value.Identity.CanonicalName
		if canonical == "" {
			canonical = value.Name
		}
		if canonical != "" {
			matches[upstreamModelName(canonical)] = true
		}
		for _, source := range value.Sources {
			if route, ok := routesByID[source.RouteID]; ok {
				discovered := route.payload.(discoveredRoute)
				if discovered.ExternalID != "" {
					matches[upstreamModelName(discovered.ExternalID)] = true
				}
				catalog.Rows = append(catalog.Rows, route)
				continue
			}
			catalog.Rows = append(catalog.Rows, entry{
				key: source.RouteID, title: "Missing route " + source.RouteID,
				summary:  "Referenced source is not present in the discovered catalog",
				detail:   "Route ID\n" + source.RouteID,
				routeRef: "route-id:" + source.RouteID,
				payload:  workspaceMissingReference{Kind: "route", ID: source.RouteID},
			})
		}
		// Callers without a scope still receive the complete catalog.
		for _, row := range models.Discovered {
			route := row.payload.(discoveredRoute)
			if len(showAll) == 0 || showAll[0] || matches[upstreamModelName(route.ExternalID)] {
				catalog.Candidates = append(catalog.Candidates, row)
			}
		}
		return catalog, nil

	case comboModel:
		catalog.Title = "Ordered members"
		if catalog.Title == owner.key || catalog.Title == "" {
			catalog.Title = value.Name
		}
		models, err := buildModels()
		if err != nil {
			return workspaceCatalog{}, err
		}
		physicalByKey := make(map[string]entry, len(models.Physical))
		comboByKey := make(map[string]entry, len(models.Combos))
		for _, row := range models.Physical {
			physicalByKey[modelReferenceKey(row.memberReference())] = row
		}
		for _, row := range models.Combos {
			comboByKey[modelReferenceKey(row.memberReference())] = row
		}
		ownerRef := modelReferenceKey(modelReference{Kind: "combo", ID: modelIdentity(value.ID, value.Name)})
		for _, member := range value.Members {
			refKey := modelReferenceKey(member)
			var row entry
			var found bool
			switch member.Kind {
			case "physical":
				row, found = physicalByKey[refKey]
			case "combo":
				row, found = comboByKey[refKey]
			}
			if !found {
				row = entry{
					key: refKey, title: "Missing " + string(member.Kind) + " " + member.ID,
					summary:  "Referenced model is not present in the workspace catalog",
					detail:   "Kind  " + string(member.Kind) + "\nID    " + member.ID,
					modelRef: member.ID, modelKind: string(member.Kind),
					payload: workspaceMissingReference{Kind: string(member.Kind), ID: member.ID},
				}
			} else {
				row.key, row.mark = refKey, "" // members show their own order
			}
			if member.Weight > 0 {
				row.summary += fmt.Sprintf(" · weight %d", member.Weight)
				row.note("Weight", fmt.Sprint(member.Weight))
			}
			catalog.Rows = append(catalog.Rows, row)
		}
		for _, row := range models.Physical {
			refKey := modelReferenceKey(row.memberReference())
			row.key = refKey
			catalog.Candidates = append(catalog.Candidates, row)
		}
		for _, row := range models.Combos {
			refKey := modelReferenceKey(row.memberReference())
			if refKey == ownerRef {
				continue
			}
			row.key = refKey
			catalog.Candidates = append(catalog.Candidates, row)
		}
		return catalog, nil
	}

	if owner.modelKind == "physical" || owner.modelKind == "combo" {
		return workspaceCatalog{}, fmt.Errorf("workspace owner %q has no typed model payload", owner.key)
	}
	return workspaceCatalog{}, fmt.Errorf("unsupported workspace owner %q", owner.key)
}

// upstreamModelName drops the vendor and tier, so every offer of one model is
// suggested as a source for it.
func upstreamModelName(id string) string {
	if name, ok := modelgraph.ParseUpstreamName(modelgraph.UpstreamModelID(id)); ok {
		return name.Model
	}
	return strings.ToLower(id)
}

func connectionEvidenceAllowsRoute(evidence connectionModelEvidence) bool {
	if !evidence.Enabled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(evidence.Status)) {
	case "available", "assigned":
		return true
	default:
		return false
	}
}
