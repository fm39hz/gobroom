package tui

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestBuildWorkspaceCatalogProviderScopesConnections(t *testing.T) {
	providers, err := makeEntries("providers.list", json.RawMessage(`[{"id":"p1","name":"Provider One","prefix":"one","enabled":true}]`), nil)
	if err != nil {
		t.Fatal(err)
	}
	connections, err := makeEntries("connections.list", json.RawMessage(`[{"id":"c1","providerNodeId":"p1","name":"Account One","enabled":true},{"id":"c2","providerNodeId":"p2","name":"Other Account","enabled":true}]`), []providerNode{{ID: "p1", Name: "Provider One"}})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := buildWorkspaceCatalog(providers[0], map[sectionID]json.RawMessage{
		sectionConnections: json.RawMessage(`[{"id":"c1","providerNodeId":"p1","name":"Account One","enabled":true},{"id":"c2","providerNodeId":"p2","name":"Other Account","enabled":true}]`),
	}, modelWorkspaceClient{})
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Title == "" || len(catalog.Rows) != 1 || catalog.Rows[0].key != connections[0].key || len(catalog.Candidates) != 0 {
		t.Fatalf("provider projection = %#v, want its own connection only and no candidates", catalog)
	}
}

func TestBuildWorkspaceCatalogConnectionRequiresScopedAvailabilityEvidence(t *testing.T) {
	connections, err := makeEntries("connections.list", json.RawMessage(`[{"id":"c1","providerNodeId":"p1","name":"Account One","enabled":true}]`), nil)
	if err != nil {
		t.Fatal(err)
	}
	owner := connections[0]
	raw := map[sectionID]json.RawMessage{
		sectionDiscovered: json.RawMessage(`[
			{"id":"r-positive","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"allowed","connectionAvailability":[{"connectionId":"c1","status":"available","enabled":true}]},
			{"id":"r-explicit","providerNodeId":"p1","providerPrefix":"one","kind":"custom","externalId":"assigned","connectionAvailability":[{"connectionId":"c1","status":"assigned","enabled":true}]},
			{"id":"r-negative","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"denied","connectionAvailability":[{"connectionId":"c1","status":"unavailable","enabled":false}]},
			{"id":"r-other","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"other","connectionAvailability":[{"connectionId":"c2","status":"available","enabled":true}]},
			{"id":"r-unknown","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"unknown"}
		]`),
	}
	catalog, err := buildWorkspaceCatalog(owner, raw, modelWorkspaceClient{})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(catalog.Rows))
	for _, row := range catalog.Rows {
		got = append(got, row.key)
	}
	if !reflect.DeepEqual(got, []string{"r-positive", "r-explicit", "r-negative", "r-unknown"}) {
		t.Fatalf("connection projection keys = %v, want usable routes, then the unusable ones, and nothing of c2", got)
	}
	if len(catalog.Candidates) != 0 {
		t.Fatalf("connection projection unexpectedly has candidates: %#v", catalog.Candidates)
	}
	if route, ok := catalog.Rows[0].payload.(discoveredRoute); !ok || route.ID != "r-positive" || len(route.ConnectionAvailability) != 1 || route.ConnectionAvailability[0].ConnectionID != "c1" {
		t.Fatalf("route row did not preserve evidence payload: %#v", catalog.Rows[0].payload)
	}
}

func TestBuildWorkspaceCatalogPhysicalPreservesSourceOrderAndMissingReferences(t *testing.T) {
	owner := entry{key: "physical-a", title: "Physical A", modelRef: "physical-a", modelKind: "physical", payload: physicalModel{Name: "physical-a", Sources: []routeReference{{RouteID: "route-b", Fidelity: "exact", Evidence: []control.Evidence{{Source: "review", Note: "kept"}}}, {RouteID: "missing-route"}}}}
	raw := map[sectionID]json.RawMessage{
		sectionDiscovered:  json.RawMessage(`[{"id":"route-a","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"A"},{"id":"route-b","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"B"}]`),
		sectionPhysical:    json.RawMessage(`[{"name":"physical-a","sources":[{"routeId":"route-b","fidelity":"exact","evidence":[{"source":"review","note":"kept"}]},{"routeId":"missing-route"}],"policy":{"ref":{"kind":"strategy","id":"round-robin","contractVersion":1}},"enabled":true}]`),
		sectionComboModels: json.RawMessage(`[{"name":"combo-a","members":[{"kind":"physical","id":"physical-a"}],"strategy":{"ref":{"kind":"strategy","id":"fallback","contractVersion":1}}}]`),
	}
	catalog, err := buildWorkspaceCatalog(owner, raw, modelWorkspaceClient{})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Rows) != 2 || len(catalog.Candidates) != 2 {
		t.Fatalf("physical projection counts = rows %d, candidates %d", len(catalog.Rows), len(catalog.Candidates))
	}
	if catalog.Rows[0].key != "route-b" || catalog.Rows[0].routeRef != "one/B" {
		t.Fatalf("first physical source lost canonical route identity/order: %#v", catalog.Rows[0])
	}
	if route, ok := catalog.Rows[0].payload.(discoveredRoute); !ok || route.ID != "route-b" {
		t.Fatalf("physical source payload was not preserved: %#v", catalog.Rows[0].payload)
	}
	missing, ok := catalog.Rows[1].payload.(workspaceMissingReference)
	if !ok || missing.Kind != "route" || missing.ID != "missing-route" || catalog.Rows[1].key != "missing-route" {
		t.Fatalf("missing physical source should remain addressable: %#v", catalog.Rows[1])
	}
}

func TestBuildWorkspaceCatalogComboPreservesMemberOrderAndScopedCandidates(t *testing.T) {
	owner := entry{key: "combo-a", title: "Combo A", modelRef: "combo-a", modelKind: "combo", payload: comboModel{Name: "combo-a", Members: []modelReference{{Kind: "physical", ID: "physical-b", Weight: 7}, {Kind: "combo", ID: "combo-missing", Weight: 2}}}}
	raw := map[sectionID]json.RawMessage{
		sectionDiscovered:  json.RawMessage(`[{"id":"route-a","providerNodeId":"p1","providerPrefix":"one","kind":"discovered","externalId":"A"}]`),
		sectionPhysical:    json.RawMessage(`[{"name":"physical-a","sources":[{"routeId":"route-a"}],"policy":{"ref":{"kind":"strategy","id":"round-robin","contractVersion":1}}},{"name":"physical-b","sources":[],"policy":{"ref":{"kind":"strategy","id":"round-robin","contractVersion":1}}}]`),
		sectionComboModels: json.RawMessage(`[{"name":"combo-a","members":[{"kind":"physical","id":"physical-b","weight":7},{"kind":"combo","id":"combo-missing","weight":2}],"strategy":{"ref":{"kind":"strategy","id":"weighted-fallback","contractVersion":1}}},{"name":"combo-b","members":[],"strategy":{"ref":{"kind":"strategy","id":"fallback","contractVersion":1}}}]`),
	}
	catalog, err := buildWorkspaceCatalog(owner, raw, modelWorkspaceClient{})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Rows) != 2 || catalog.Rows[0].key != modelReferenceKey(modelReference{Kind: "physical", ID: "physical-b"}) || catalog.Rows[1].key != modelReferenceKey(modelReference{Kind: "combo", ID: "combo-missing"}) {
		t.Fatalf("combo members lost saved order or identity: %#v", catalog.Rows)
	}
	if !strings.Contains(catalog.Rows[0].summary+catalog.Rows[0].detail, "weight 7") {
		t.Fatalf("combo member weight missing from row annotation: %#v", catalog.Rows[0])
	}
	if len(catalog.Candidates) != 3 || catalog.Candidates[0].key != modelReferenceKey(modelReference{Kind: "physical", ID: "physical-a"}) || catalog.Candidates[1].key != modelReferenceKey(modelReference{Kind: "physical", ID: "physical-b"}) || catalog.Candidates[2].key != modelReferenceKey(modelReference{Kind: "combo", ID: "combo-b"}) {
		t.Fatalf("combo candidates should be other physicals then other combos: %#v", catalog.Candidates)
	}
	if missing, ok := catalog.Rows[1].payload.(workspaceMissingReference); !ok || missing.Kind != "combo" || missing.ID != "combo-missing" {
		t.Fatalf("unresolvable combo member should remain visible: %#v", catalog.Rows[1])
	}
}
