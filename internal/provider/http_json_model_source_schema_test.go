package provider

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestHTTPJSONModelSourceOptionsSchema(t *testing.T) {
	document, err := httpJSONModelSourceOptionsSchema()
	if err != nil {
		t.Fatal(err)
	}
	schema := compileProviderSchema(t, document)

	valid := []string{
		`{"itemsPath":"","idPath":""}`,
		`{"itemsPath":"/data/models","idPath":"/id","displayNamePath":"/name","metadataPaths":{"tier":"/tier"},"executionData":[{"typeRef":{"kind":"model-execution-data","id":"gobroom.provider.native-config","contractVersion":1},"valuePath":"","optional":true}],"completeness":{"mode":"has-more","hasMorePath":"/has_more"},"maxModels":65536}`,
		`{"itemsPath":"/items","idPath":"/id","completeness":{"mode":"partial"}}`,
	}
	for _, value := range valid {
		t.Run("valid/"+value, func(t *testing.T) {
			validateProviderSchema(t, schema, value, true)
		})
	}

	invalid := []string{
		`{}`,
		`{"idPath":"/id"}`,
		`{"itemsPath":"/items"}`,
		`{"itemsPath":1,"idPath":"/id"}`,
		`{"itemsPath":"/items","idPath":"/id","unexpected":true}`,
		`{"itemsPath":"/items","idPath":"/id","metadataPaths":{"x":1}}`,
		`{"itemsPath":"/items","idPath":"/id","executionData":[{}]}`,
		`{"itemsPath":"/items","idPath":"/id","executionData":[{"typeRef":{"kind":"other","id":"x","contractVersion":1},"valuePath":""}]}`,
		`{"itemsPath":"/items","idPath":"/id","executionData":[{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":0},"valuePath":""}]}`,
		`{"itemsPath":"/items","idPath":"/id","executionData":[{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":1},"valuePath":"","extra":true}]}`,
		`{"itemsPath":"/items","idPath":"/id","completeness":{"mode":"other"}}`,
		`{"itemsPath":"/items","idPath":"/id","completeness":{"mode":"has-more"}}`,
		`{"itemsPath":"/items","idPath":"/id","completeness":{"mode":"partial","hasMorePath":"/more"}}`,
		`{"itemsPath":"/items","idPath":"/id","maxModels":0}`,
		`{"itemsPath":"/items","idPath":"/id","maxModels":65537}`,
		`{"itemsPath":"/items","idPath":"/id","executionData":[{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":1},"valuePath":"","optional":true,"unknown":true}]}`,
	}
	for _, value := range invalid {
		t.Run("invalid/"+value, func(t *testing.T) {
			validateProviderSchema(t, schema, value, false)
		})
	}

	tooManyRefs := `{"itemsPath":"/items","idPath":"/id","executionData":[` + repeatedExecutionData(9) + `]}`
	validateProviderSchema(t, schema, tooManyRefs, false)
	tooManyMetadata := `{"itemsPath":"/items","idPath":"/id","metadataPaths":{` + repeatedMetadataPaths(129) + `}}`
	validateProviderSchema(t, schema, tooManyMetadata, false)
}

func TestStaticModelSourceOptionsSchemaAllowsBoundedExecutionData(t *testing.T) {
	document, err := staticModelSourceOptionsSchema()
	if err != nil {
		t.Fatal(err)
	}
	schema := compileProviderSchema(t, document)
	validateProviderSchema(t, schema, `{"models":[{"id":"m","executionData":[{"typeRef":{"kind":"model-execution-data","id":"gobroom.provider.native-config","contractVersion":1},"value":{"mode":"fast"}}]}]}`, true)
	validateProviderSchema(t, schema, `{"models":[{"id":"m","executionData":[{"typeRef":{"kind":"other","id":"x","contractVersion":1},"value":{}}]}]}`, false)
	validateProviderSchema(t, schema, `{"models":[{"id":"m","executionData":[{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":0},"value":{}}]}]}`, false)
	validateProviderSchema(t, schema, `{"models":[{"id":"m","executionData":[{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":1},"value":{},"extra":true}]}]}`, false)
	validateProviderSchema(t, schema, `{"models":[{"id":"m","executionData":[{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":1}}]}]}`, false)
	validateProviderSchema(t, schema, `{"models":[{"id":"m","unexpected":true}]}`, false)

	tooMany := `{"models":[{"id":"m","executionData":[` + repeatedStaticExecutionData(9) + `]}]}`
	validateProviderSchema(t, schema, tooMany, false)
}

func compileProviderSchema(t *testing.T, document json.RawMessage) *jsonschema.Schema {
	t.Helper()
	resource, err := jsonschema.UnmarshalJSON(bytes.NewReader(document))
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	if err := compiler.AddResource("schema.json", resource); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func validateProviderSchema(t *testing.T, schema *jsonschema.Schema, value string, wantValid bool) {
	t.Helper()
	var instance any
	if err := json.Unmarshal([]byte(value), &instance); err != nil {
		t.Fatal(err)
	}
	err := schema.Validate(instance)
	if wantValid && err != nil {
		t.Fatalf("expected valid schema instance: %v", err)
	}
	if !wantValid && err == nil {
		t.Fatal("invalid schema instance was accepted")
	}
}

func repeatedExecutionData(count int) string {
	item := `{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":1},"valuePath":""}`
	return repeatedJSON(count, item)
}

func repeatedStaticExecutionData(count int) string {
	item := `{"typeRef":{"kind":"model-execution-data","id":"x","contractVersion":1},"value":{}}`
	return repeatedJSON(count, item)
}

func repeatedMetadataPaths(count int) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = `"k` + strconv.Itoa(i) + `":"/p"`
	}
	return strings.Join(parts, ",")
}

func repeatedJSON(count int, item string) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = item
	}
	return strings.Join(parts, ",")
}
