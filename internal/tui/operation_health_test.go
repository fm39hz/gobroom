package tui

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHealthEntryShowsIndependentOperationEvidence(t *testing.T) {
	raw := json.RawMessage(`{"route":{"LastScope":"operation","LastCause":"success","operations":[{"operationRef":{"kind":"operation","id":"job.cancel","contractVersion":1},"LastCause":"network","Failures":1,"CooldownUntil":"2099-01-01T00:00:00Z"},{"operationRef":{"kind":"operation","id":"job.status","contractVersion":1},"LastCause":"success","Successes":1}]}}`)
	entries, err := makeEntries("health.list", raw, nil)
	if err != nil || len(entries) != 1 || !strings.Contains(entries[0].detail, "operation:job.cancel@1 · cooldown") || !strings.Contains(entries[0].detail, "operation:job.status@1 · healthy") {
		t.Fatalf("operation evidence hidden in health view: %#v err=%v", entries, err)
	}
}

func TestQuotaEntryIdentityIncludesExactOperation(t *testing.T) {
	raw := json.RawMessage(`[{"ProviderNodeID":"p","ConnectionID":"c","ModelRef":"m","WindowName":"daily","operationRef":{"kind":"operation","id":"job.create","contractVersion":1}},{"ProviderNodeID":"p","ConnectionID":"c","ModelRef":"m","WindowName":"daily","operationRef":{"kind":"operation","id":"job.create","contractVersion":2}}]`)
	entries, err := makeEntries("quota.list", raw, nil)
	if err != nil || len(entries) != 2 || entries[0].key == entries[1].key {
		t.Fatalf("operation quota rows share a selection identity: %#v err=%v", entries, err)
	}
	if !strings.Contains(entries[0].detail, "operation:job.create@") || !strings.Contains(entries[1].title, "operation:job.create@") {
		t.Fatal("quota operation/version is not visible")
	}
}

func TestHealthRowsNameTheirRouteAndPutTroubleFirst(t *testing.T) {
	raw := json.RawMessage(`{
		"route_a@conn_1":{"state":"healthy","route":"acme/one","connectionId":"conn_1","connectionName":"main","lastCause":"success","successes":3},
		"route_b@conn_1":{"state":"invalid","route":"acme/two","connectionId":"conn_1","connectionName":"main","invalid":true,"lastCause":"permission","lastError":"deposit required","failures":2}}`)
	entries, err := makeEntries("health.list", raw, nil)
	if err != nil || len(entries) != 2 {
		t.Fatalf("%d rows, err=%v", len(entries), err)
	}
	if entries[0].title != "acme/two" || entries[0].summary != "invalid · account not permitted · main" || entries[1].title != "acme/one" || entries[1].summary != "healthy · main" {
		t.Fatalf("rows: %q %q / %q %q", entries[0].title, entries[0].summary, entries[1].title, entries[1].summary)
	}
	if !strings.Contains(entries[0].detail, "deposit required") || strings.Contains(entries[1].detail, "0001-01-01") {
		t.Fatalf("details:\n%s\n\n%s", entries[0].detail, entries[1].detail)
	}
}

func TestRowsLoadedBeforeTheProvidersStillGetTheirNames(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.Update(fetchMsg{section: sectionHealth, result: json.RawMessage(`{"r":{"state":"healthy","route":"acme/one","providerNodeId":"node_1"}}`)})
	model.Update(fetchMsg{section: sectionProviders, result: json.RawMessage(`[{"ID":"node_1","Name":"Acme"}]`)})
	for _, panel := range model.panels {
		if panel.definition.view == "health" && !strings.Contains(panel.items[0].detail, "Provider   Acme") {
			t.Fatalf("provider is not named:\n%s", panel.items[0].detail)
		}
	}
}
