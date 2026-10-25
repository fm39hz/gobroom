package discovery

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/provider"
)

func TestDiscoveredModelExecutionDataRequiresExactSchemaAndOwnsValues(t *testing.T) {
	catalog := extensions.NewCatalog()
	schema := extensions.Ref{Kind: extensions.SchemaKind, ID: "native.schema", ContractVersion: 1}
	uri, err := schema.URI()
	if err != nil {
		t.Fatal(err)
	}
	document, err := json.Marshal(map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$id": uri, "type": "object", "required": []string{"native"}, "properties": map[string]any{"native": map[string]string{"type": "string"}}, "additionalProperties": false})
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterSchema(schema, document); err != nil {
		t.Fatal(err)
	}
	ref := extensions.Ref{Kind: extensions.ModelExecutionKind, ID: "native", ContractVersion: 1}
	if err := catalog.RegisterDescriptor(extensions.Descriptor{Ref: ref, InputSchemaRef: &schema, ImplementationVersion: "1", DisplayName: "Native", Description: "Native execution data", ResourceBounds: extensions.ResourceBounds{MaxInputBytes: 1024}}); err != nil {
		t.Fatal(err)
	}
	frozen, err := catalog.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Catalog: frozen}
	models := []provider.ModelDescriptor{{ID: "same-model", ExecutionData: []extensions.ModelExecutionValue{{TypeRef: ref, Value: json.RawMessage(`{"native":"private-marker"}`)}}}}
	owned, err := service.modelExecutionValues(models)
	if err != nil {
		t.Fatal(err)
	}
	models[0].ExecutionData[0].Value[0] = '!'
	if !json.Valid(owned["same-model"][0].Value) {
		t.Fatal("discovery retained source-owned bytes")
	}
	models[0].ExecutionData[0].Value = json.RawMessage(`{"wrong":"private-marker"}`)
	if _, err := service.modelExecutionValues(models); err == nil || bytes.Contains([]byte(err.Error()), []byte("private-marker")) {
		t.Fatalf("invalid private value validation: %v", err)
	}
	models[0].ExecutionData[0].Value = json.RawMessage(`{"native":"private-marker"}`)
	if _, err := (Service{}).modelExecutionValues(models); err == nil {
		t.Fatal("native data accepted without frozen catalog")
	}
	if _, err := service.modelExecutionValues(append(models, models[0])); err == nil {
		t.Fatal("ambiguous duplicate model execution data accepted")
	}
}
