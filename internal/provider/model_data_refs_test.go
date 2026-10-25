package provider

import (
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func modelDataRefRuntime(t *testing.T) (*RuntimeRegistry, extensions.Ref, ProviderDefinition) {
	t.Helper()
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	schema := extensions.Ref{Kind: extensions.SchemaKind, ID: "configured.native.schema", ContractVersion: 1}
	if err := runtime.RegisterSchemaDocument(schema, json.RawMessage(`{"type":"object"}`)); err != nil {
		t.Fatal(err)
	}
	ref := extensions.Ref{Kind: extensions.ModelExecutionKind, ID: "configured.native", ContractVersion: 1}
	if err := runtime.RegisterExtension(extensions.Descriptor{Ref: ref, InputSchemaRef: &schema, ImplementationVersion: "1", DisplayName: "Native", Description: "Native model input", ResourceBounds: extensions.ResourceBounds{MaxInputBytes: 4096}}, nil); err != nil {
		t.Fatal(err)
	}
	definition, ok := runtime.Primitives.Definition(ProviderDefinitionRef("openai-compatible-chat", 1))
	if !ok {
		t.Fatal("missing built-in definition")
	}
	definition.ID = "configured-native-fixture"
	return runtime, ref, definition
}

func TestModelDataRefsJoinDependencyClosureAndConfiguredSourceBinding(t *testing.T) {
	for _, declared := range []bool{false, true} {
		t.Run(map[bool]string{false: "undeclared", true: "declared"}[declared], func(t *testing.T) {
			runtime, ref, definition := modelDataRefRuntime(t)
			binding := definition.Operations[OperationModels]
			binding.ModelSource = PrimitiveRef{Kind: PrimitiveModelSource, ID: "http-json-models", ContractVersion: 1}
			options := HTTPJSONModelSourceOptions{ItemsPath: "/data", IDPath: "/id", ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: ref, ValuePath: "/native"}}}
			raw, err := json.Marshal(options)
			if err != nil {
				t.Fatal(err)
			}
			binding.ModelSourceOptions = raw
			if declared {
				binding.ModelDataRefs = []extensions.Ref{ref}
			}
			definition.Operations[OperationModels] = binding
			if err := runtime.Primitives.RegisterDefinition(definition); err != nil {
				t.Fatal(err)
			}
			bindings, err := runtime.BuildBindings()
			if !declared {
				if err == nil {
					t.Fatal("source hid native data refs in opaque options")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			bound := bindings[RuntimeBindingKey(ProviderDefinitionRef(definition.ID, 1), OperationModels)]
			if len(bound.ModelDataRefs) != 1 || bound.ModelDataRefs[0] != ref {
				t.Fatal("bound source lost output contract")
			}
			catalog, err := runtime.FreezeCatalog()
			if err != nil {
				t.Fatal(err)
			}
			descriptor, ok := catalog.Descriptor(ProviderDefinitionRef(definition.ID, 1))
			if !ok {
				t.Fatal("missing provider descriptor")
			}
			found := false
			for _, dependency := range descriptor.Dependencies {
				found = found || dependency == ref
			}
			if !found {
				t.Fatal("native output contract absent from dependency closure")
			}
		})
	}
}

func TestModelDataRefsRejectWrongKindDuplicateAndNonModelsOperation(t *testing.T) {
	for _, test := range []string{"wrong-kind", "duplicate", "inference"} {
		t.Run(test, func(t *testing.T) {
			runtime, ref, definition := modelDataRefRuntime(t)
			operation := OperationModels
			if test == "inference" {
				operation = OperationChat
			}
			binding := definition.Operations[operation]
			binding.ModelDataRefs = []extensions.Ref{ref}
			if test == "wrong-kind" {
				binding.ModelDataRefs[0].Kind = "operation"
			}
			if test == "duplicate" {
				binding.ModelDataRefs = append(binding.ModelDataRefs, ref)
			}
			definition.Operations[operation] = binding
			if err := runtime.Primitives.RegisterDefinition(definition); err == nil {
				t.Fatal("invalid native output declaration accepted")
			}
		})
	}
}

func TestStaticModelExecutionOptionsRemainExternalToSecretFreeBundle(t *testing.T) {
	_, ref, definition := modelDataRefRuntime(t)
	options := StaticModelSourceOptions{Models: []ModelDescriptor{{ID: "native", ExecutionData: []extensions.ModelExecutionValue{{TypeRef: ref, Value: json.RawMessage(`{"native":"private-static-marker"}`)}}}}}
	raw, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	binding := definition.Operations[OperationModels]
	binding.ModelSource = PrimitiveRef{Kind: PrimitiveModelSource, ID: "static-models", ContractVersion: 1}
	binding.ModelSourceOptions = raw
	binding.ModelDataRefs = []extensions.Ref{ref}
	definition.Operations[OperationModels] = binding
	if portable, _ := ProviderDefinitionPortable(definition); portable {
		t.Fatal("inline private model data became secret-free exportable definition")
	}
}
