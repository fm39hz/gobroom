package tui

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPhysicalOverviewShowsSourcesAndProjectedLimits(t *testing.T) {
	client := modelWorkspaceClient{
		providers:   []providerNode{{ID: "p", Name: "Provider A"}},
		connections: json.RawMessage(`[{"id":"a","priority":3}]`),
	}
	models, err := client.Build(
		json.RawMessage(`[{"id":"r","providerNodeId":"p","externalId":"model","enabled":true,
			"connectionAvailability":[{"connectionId":"a","connectionName":"Work","enabled":true,"status":"available"}],
			"limits":{"maxTotalTokens":64000,"maxOutputTokens":8000},
			"profile":{"reasoning":{"state":"native","constraints":{"supported":true,"effort":["low","high"]}}}}]`),
		json.RawMessage(`[{"name":"model","sources":[{"routeId":"r"},{"routeId":"missing"}],
			"projection":{"guaranteedLimits":{"maxTotalTokens":32000},"availableLimits":{"maxTotalTokens":64000}}}]`),
		json.RawMessage(`[]`),
	)
	if err != nil {
		t.Fatal(err)
	}
	row := models.Physical[0]
	for _, view := range []string{row.summary, row.detail} {
		for _, want := range []string{"Provider A", "Work (priority 3)=available", "output 8000", "efforts low, high", "Guaranteed · context 32000", "Available · context 64000", "output unknown", "1 unresolved"} {
			if !strings.Contains(view, want) {
				t.Errorf("missing %q in %s", want, view)
			}
		}
	}
}

func TestPhysicalCandidatesScopeAndManualCatalog(t *testing.T) {
	owner := entry{payload: physicalModel{Name: "alias", Sources: []routeReference{{RouteID: "r1"}}}}
	raw := map[sectionID]json.RawMessage{
		sectionDiscovered: json.RawMessage(`[
			{"id":"r1","providerPrefix":"a","externalId":"model"},
			{"id":"r2","providerPrefix":"b","externalId":"model"},
			{"id":"r3","providerPrefix":"b","externalId":"different"}]`),
	}
	matches, err := buildWorkspaceCatalog(owner, raw, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches.Candidates) != 2 || matches.Candidates[1].key != "r2" {
		t.Fatalf("matching routes = %#v", matches.Candidates)
	}
	all, err := buildWorkspaceCatalog(owner, raw, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Candidates) != 3 {
		t.Fatalf("manual catalog = %#v", all.Candidates)
	}
}
