package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
)

const transportOptionsTestSchema = `{"type":"object","properties":{"attempts":{"type":"integer","minimum":1},"label":{"type":"string","minLength":1}},"required":["attempts","label"],"additionalProperties":false}`

type transportOptionsTestConfig struct {
	Attempts int    `json:"attempts"`
	Label    string `json:"label"`
}

type transportOptionsTestTransport struct {
	config transportOptionsTestConfig
}

func (t *transportOptionsTestTransport) ID() string { return "transport-options-test" }
func (t *transportOptionsTestTransport) Execute(context.Context, kernel.UpstreamRequest) (kernel.UpstreamResponse, error) {
	return kernel.UpstreamResponse{}, nil
}

func registerTransportOptionsTestPrimitive(t *testing.T, runtime *RuntimeRegistry) {
	t.Helper()
	ref := PrimitiveRef{Kind: PrimitiveTransport, ID: "transport-options-test", ContractVersion: 1}
	schemaRef := extensions.Ref{Kind: extensions.SchemaKind, ID: "transport-options-test.options", ContractVersion: 1}
	schema, err := bindSchemaDocument(schemaRef, json.RawMessage(transportOptionsTestSchema))
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.RegisterPrimitiveOptionsSchema(ref.Kind, ref.ID, ref.ContractVersion, schemaRef, schema); err != nil {
		t.Fatal(err)
	}
	if err := runtime.RegisterPrimitiveImplementation(ref.Kind, ref.ID, ref.ContractVersion, func(raw json.RawMessage) (any, error) {
		var config transportOptionsTestConfig
		if err := json.Unmarshal(raw, &config); err != nil {
			return nil, err
		}
		return &transportOptionsTestTransport{config: config}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func transportOptionsTestDefinition(t *testing.T, runtime *RuntimeRegistry, raw json.RawMessage) ProviderDefinition {
	t.Helper()
	definition, ok := runtime.Primitives.Definition(ProviderDefinitionRef("openai-compatible-chat", 1))
	if !ok {
		t.Fatal("missing built-in provider definition")
	}
	definition.ID = "transport-options-fixture"
	binding := definition.Operations[OperationChat]
	binding.Transport = PrimitiveRef{Kind: PrimitiveTransport, ID: "transport-options-test", ContractVersion: 1}
	binding.TransportOptions = raw
	definition.Operations[OperationChat] = binding
	return definition
}

func TestTransportOptionsArePassedToTypedTransportFactory(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	registerTransportOptionsTestPrimitive(t, runtime)
	definition := transportOptionsTestDefinition(t, runtime, json.RawMessage(`{"attempts":7,"label":"poll-window"}`))
	if err := runtime.Primitives.RegisterDefinition(definition); err != nil {
		t.Fatal(err)
	}
	binding, err := NewRuntimeBindingBuilder(runtime).Build(ProviderDefinitionRef(definition.ID, definition.ContractVersion), OperationChat)
	if err != nil {
		t.Fatal(err)
	}
	transport, ok := binding.Transport.(*transportOptionsTestTransport)
	if !ok {
		t.Fatalf("transport implementation = %T, want *transportOptionsTestTransport", binding.Transport)
	}
	if transport.config.Attempts != 7 || transport.config.Label != "poll-window" {
		t.Fatalf("factory received config %#v, want attempts=7 label=poll-window", transport.config)
	}
}

func TestTransportOptionsSchemaRejectsInvalidManifestOptions(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	registerTransportOptionsTestPrimitive(t, runtime)
	definition := transportOptionsTestDefinition(t, runtime, json.RawMessage(`{"attempts":0,"label":""}`))
	if err := runtime.Primitives.RegisterDefinition(definition); err != nil {
		t.Fatalf("definition registration unexpectedly rejected options before schema binding: %v", err)
	}
	if _, err := NewRuntimeBindingBuilder(runtime).Build(ProviderDefinitionRef(definition.ID, definition.ContractVersion), OperationChat); err == nil {
		t.Fatal("builder accepted transport options that violate the factory schema")
	}
}

func TestTransportOptionsAreOwnedByRegisteredDefinition(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	registerTransportOptionsTestPrimitive(t, runtime)
	raw := json.RawMessage(`{"attempts":7,"label":"original"}`)
	definition := transportOptionsTestDefinition(t, runtime, raw)
	if err := runtime.Primitives.RegisterDefinition(definition); err != nil {
		t.Fatal(err)
	}
	for i := range raw {
		raw[i] = ' '
	}
	registered, ok := runtime.Primitives.Definition(ProviderDefinitionRef(definition.ID, definition.ContractVersion))
	if !ok {
		t.Fatal("registered definition disappeared")
	}
	registeredBinding := registered.Operations[OperationChat]
	copy(registeredBinding.TransportOptions, []byte(`{"attempts":99,"label":"getter-mutated"}`))
	registered.Operations[OperationChat] = registeredBinding
	if err := runtime.Primitives.RegisterDefinition(registered); err == nil {
		t.Fatal("duplicate registration unexpectedly succeeded")
	}
	binding, err := NewRuntimeBindingBuilder(runtime).Build(ProviderDefinitionRef(definition.ID, definition.ContractVersion), OperationChat)
	if err != nil {
		t.Fatal(err)
	}
	transport := binding.Transport.(*transportOptionsTestTransport)
	if transport.config.Attempts != 7 || transport.config.Label != "original" {
		t.Fatalf("registered options changed through input/getter mutation: %#v", transport.config)
	}
}

func TestTransportOptionsRequireTransport(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	definition := transportOptionsTestDefinition(t, runtime, nil)
	definition.Operations = map[Operation]OperationBinding{OperationModels: {
		ModelSource: PrimitiveRef{Kind: PrimitiveModelSource, ID: "static-models", ContractVersion: 1},
	}}
	// A static model source legitimately has no endpoint or transport. Prove
	// that baseline first, so the negative cannot pass on codec completeness.
	if err := runtime.Primitives.RegisterDefinition(definition); err != nil {
		t.Fatalf("valid transport-free models definition rejected: %v", err)
	}
	definition.ID += "-invalid"
	binding := definition.Operations[OperationModels]
	binding.TransportOptions = json.RawMessage(`{"attempts":2,"label":"x"}`)
	definition.Operations[OperationModels] = binding
	if err := runtime.Primitives.RegisterDefinition(definition); err == nil {
		t.Fatalf("options without transport error = %v", err)
	}
}

func TestTransportOptionsMakeDefinitionNonPortable(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	definition := transportOptionsTestDefinition(t, runtime, json.RawMessage(`{"attempts":2,"label":"opaque"}`))
	if portable, reason := ProviderDefinitionPortable(definition); portable || reason == "" {
		t.Fatalf("definition with opaque transportOptions is portable: portable=%t reason=%q", portable, reason)
	}
}
