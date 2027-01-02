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
		json.RawMessage(`[{"name":"model","enabled":true,"sources":[{"routeId":"r"},{"routeId":"missing"}],
			"projection":{"guaranteedLimits":{"maxTotalTokens":32000},"availableLimits":{"maxTotalTokens":64000}}}]`),
		json.RawMessage(`[]`),
	)
	if err != nil {
		t.Fatal(err)
	}
	row := models.Physical[0]
	if row.summary != "1/2 routes · 32K context" {
		t.Errorf("summary = %q", row.summary)
	}
	for _, want := range []string{"1 of 2 routes usable", "Limits     32K context", "Up to      64K context", "Provider A · 64K context · 8K output", "no longer in any catalog"} {
		if !strings.Contains(row.detail, want) {
			t.Errorf("missing %q in\n%s", want, row.detail)
		}
	}
	route := models.Discovered[0]
	for _, want := range []string{"Usable through 1 account", "Work · available · priority 3", "Efforts    low, high", "Serves     model"} {
		if !strings.Contains(route.detail, want) {
			t.Errorf("missing %q in\n%s", want, route.detail)
		}
	}
	if strings.Contains(row.detail+route.detail, "unknown") {
		t.Errorf("unknown values are listed:\n%s\n%s", row.detail, route.detail)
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
	matches, err := buildWorkspaceCatalog(owner, raw, modelWorkspaceClient{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches.Candidates) != 2 || matches.Candidates[1].key != "r2" {
		t.Fatalf("matching routes = %#v", matches.Candidates)
	}
	all, err := buildWorkspaceCatalog(owner, raw, modelWorkspaceClient{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Candidates) != 3 {
		t.Fatalf("manual catalog = %#v", all.Candidates)
	}
}
