package extensions

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestModelExecutionBindingSharesScopeSchemaAndOwnershipRules(t *testing.T) {
	_, catalog, typeRef, _ := modelExecutionFixture(t, `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"$id-placeholder","type":"object","required":["native"],"properties":{"native":{"type":"string"}},"additionalProperties":false}`, 1024)
	observation := ModelExecutionObservation{DefinitionFingerprint: "scope-a", Values: []ModelExecutionValue{{TypeRef: typeRef, Value: json.RawMessage(`{"native":"private-binding-marker"}`)}}}
	bound, err := catalog.BindModelExecutionValues(observation, "scope-a")
	if err != nil || len(bound) != 1 {
		t.Fatalf("valid observation: %v", err)
	}
	bound[0].Value[0] = '!'
	if !json.Valid(observation.Values[0].Value) {
		t.Fatal("consumer mutated stored observation")
	}
	encoded, err := json.Marshal(observation)
	if err != nil || strings.Contains(string(encoded), "private-binding-marker") {
		t.Fatal("observation escaped execution boundary")
	}
	observation.Values[0].Value = json.RawMessage(`{"wrong":"private-binding-marker"}`)
	if _, err := catalog.BindModelExecutionValues(observation, "scope-a"); err == nil || strings.Contains(err.Error(), "private-binding-marker") {
		t.Fatalf("matching invalid value: %v", err)
	}
	if values, err := catalog.BindModelExecutionValues(observation, "scope-b"); err != nil || len(values) != 0 {
		t.Fatal("stale context was parsed or attached")
	}
	if values, err := catalog.BindModelExecutionValues(observation, ""); err != nil || len(values) != 0 {
		t.Fatal("unknown current definition attached context")
	}
	var unavailable *Snapshot
	if _, err := unavailable.BindModelExecutionValues(observation, "scope-a"); err == nil {
		t.Fatal("matched values bound without catalog")
	}
	if values, err := unavailable.BindModelExecutionValues(ModelExecutionObservation{}, ""); err != nil || len(values) != 0 {
		t.Fatal("providers without native data require catalog")
	}
}
