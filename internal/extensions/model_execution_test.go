package extensions

import (
	"encoding/json"
	"strings"
	"testing"
)

func modelExecutionFixture(t *testing.T, schemaDocument string, maxInput int64) (*Catalog, *Snapshot, Ref, Ref) {
	t.Helper()
	catalog := NewCatalog()
	schema := ref(SchemaKind, "vendor.example.model-execution.value", 1)
	testSchema(t, catalog, schema, schemaDocument)
	typeRef := ref(ModelExecutionKind, "vendor.example.model-execution.native-config", 1)
	if err := catalog.RegisterDescriptor(Descriptor{
		Ref: typeRef, ImplementationVersion: "1", DisplayName: "Native config", Description: "Provider execution configuration.",
		InputSchemaRef: &schema, ResourceBounds: ResourceBounds{MaxInputBytes: maxInput},
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := catalog.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return catalog, snapshot, typeRef, schema
}

func TestOwnModelExecutionValuesOwnsCompactJSONAndPreservesNumbers(t *testing.T) {
	input := []ModelExecutionValue{{
		TypeRef: ref(ModelExecutionKind, "vendor.example.precise", 3),
		Value:   json.RawMessage(" { \"n\" : 9007199254740993.012345000, \"e\":1e+09 } "),
	}}
	owned, err := OwnModelExecutionValues(input)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(owned[0].Value), `{"n":9007199254740993.012345000,"e":1e+09}`; got != want {
		t.Fatalf("canonical JSON changed numeric tokens: got %q, want %q", got, want)
	}
	input[0].Value[5] = 'x'
	if string(owned[0].Value) != `{"n":9007199254740993.012345000,"e":1e+09}` {
		t.Fatal("owned value aliases the caller's RawMessage buffer")
	}
	owned[0].Value[2] = 'x'
	if input[0].TypeRef.ID != "vendor.example.precise" {
		t.Fatal("mutating owned JSON changed caller input")
	}
}

func TestOwnModelExecutionValuesRejectsInvalidAndDuplicateRefs(t *testing.T) {
	base := ModelExecutionValue{TypeRef: ref(ModelExecutionKind, "vendor.example.duplicate", 1), Value: json.RawMessage(`true`)}
	for _, tc := range []struct {
		name   string
		values []ModelExecutionValue
	}{
		{name: "malformed JSON", values: []ModelExecutionValue{{TypeRef: base.TypeRef, Value: json.RawMessage(`{"secret":`)}}},
		{name: "duplicate exact ref", values: []ModelExecutionValue{base, base}},
		{name: "invalid ref", values: []ModelExecutionValue{{TypeRef: Ref{Kind: ModelExecutionKind, ID: "x"}, Value: json.RawMessage(`true`)}}},
		{name: "wrong kind", values: []ModelExecutionValue{{TypeRef: ref(UsageKind, "vendor.example.x", 1), Value: json.RawMessage(`true`)}}},
		{name: "nil raw message", values: []ModelExecutionValue{{TypeRef: base.TypeRef}}},
		{name: "oversized ref id", values: []ModelExecutionValue{{TypeRef: ref(ModelExecutionKind, strings.Repeat("x", 64<<10+1), 1), Value: json.RawMessage(`true`)}}},
		{name: "oversized raw message", values: []ModelExecutionValue{{TypeRef: base.TypeRef, Value: json.RawMessage(strings.Repeat("x", 64<<10+1))}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := OwnModelExecutionValues(tc.values); err == nil {
				t.Fatal("invalid model execution values were accepted")
			} else if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error disclosed payload bytes: %v", err)
			}
		})
	}
}

func TestOwnModelExecutionValuesEnforcesDistinctCountAndEncodedBudgets(t *testing.T) {
	values := make([]ModelExecutionValue, 9)
	for i := range values {
		values[i] = ModelExecutionValue{TypeRef: ref(ModelExecutionKind, "vendor.example.value-"+string(rune('a'+i)), 1), Value: json.RawMessage(`null`)}
	}
	if _, err := OwnModelExecutionValues(values); err == nil {
		t.Fatal("accepted more than eight distinct refs")
	}
	if _, err := OwnModelExecutionValues([]ModelExecutionValue{{TypeRef: values[0].TypeRef, Value: json.RawMessage(`"` + strings.Repeat("x", 64<<10) + `"`)}}); err == nil {
		t.Fatal("accepted an encoded value over 64 KiB")
	}
	seven := make([]ModelExecutionValue, 7)
	for i := range seven {
		seven[i] = ModelExecutionValue{TypeRef: values[i].TypeRef, Value: json.RawMessage(`"` + strings.Repeat("x", 40<<10) + `"`)}
	}
	if _, err := OwnModelExecutionValues(seven); err == nil {
		t.Fatal("accepted aggregate encoded values over 256 KiB")
	}
}

func TestValidateModelExecutionValuesUsesExactFrozenSchemaAndDescriptorBound(t *testing.T) {
	_, snapshot, typeRef, _ := modelExecutionFixture(t, `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"$id-placeholder","type":"object","properties":{"mode":{"enum":["fast","safe"]}},"required":["mode"],"additionalProperties":false}`, 128)
	valid := []ModelExecutionValue{{TypeRef: typeRef, Value: json.RawMessage(`{"mode":"fast"}`)}}
	if err := snapshot.ValidateModelExecutionValues(valid); err != nil {
		t.Fatalf("valid value rejected: %v", err)
	}
	for _, tc := range []struct {
		name  string
		value ModelExecutionValue
	}{
		{name: "schema mismatch", value: ModelExecutionValue{TypeRef: typeRef, Value: json.RawMessage(`{"mode":"secret"}`)}},
		{name: "unknown exact version", value: ModelExecutionValue{TypeRef: ref(ModelExecutionKind, typeRef.ID, 2), Value: json.RawMessage(`{"mode":"fast"}`)}},
		{name: "wrong kind", value: ModelExecutionValue{TypeRef: ref(UsageKind, typeRef.ID, 1), Value: json.RawMessage(`{"mode":"fast"}`)}},
		{name: "over descriptor bound", value: ModelExecutionValue{TypeRef: typeRef, Value: json.RawMessage(`{"mode":"fast","x":"` + strings.Repeat("x", 160) + `"}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := snapshot.ValidateModelExecutionValues([]ModelExecutionValue{tc.value}); err == nil {
				t.Fatal("invalid value was accepted")
			} else if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error disclosed payload bytes: %v", err)
			}
		})
	}
}

func TestOwnModelExecutionValuesCountsArrayFraming(t *testing.T) {
	for _, test := range []struct {
		name      string
		adjust    int
		wantBytes int
		reject    bool
	}{{"exact", 5, 256 << 10, false}, {"framing-overflow", 0, (256 << 10) + 5, true}} {
		t.Run(test.name, func(t *testing.T) {
			values := make([]ModelExecutionValue, 4)
			for i := range values {
				values[i] = ModelExecutionValue{TypeRef: ref(ModelExecutionKind, "boundary-"+string(rune('a'+i)), 1), Value: json.RawMessage(`""`)}
				base, err := json.Marshal(values[i])
				if err != nil {
					t.Fatal(err)
				}
				size := 64 << 10
				if i == 0 {
					size -= test.adjust
				}
				values[i].Value = json.RawMessage(`"` + strings.Repeat("x", size-len(base)) + `"`)
			}
			encoded, err := json.Marshal(values)
			if err != nil || len(encoded) != test.wantBytes {
				t.Fatalf("boundary fixture: %d %v", len(encoded), err)
			}
			_, err = OwnModelExecutionValues(values)
			if (err != nil) != test.reject {
				t.Fatalf("encoded array size %d accepted=%v", len(encoded), err == nil)
			}
		})
	}
}

func TestValidateModelExecutionValuesNilSnapshotIsSafe(t *testing.T) {
	values := []ModelExecutionValue{{TypeRef: ref(ModelExecutionKind, "vendor.example.value", 1), Value: json.RawMessage(`null`)}}
	if err := (*Snapshot)(nil).ValidateModelExecutionValues(values); err == nil {
		t.Fatal("nil snapshot accepted nonempty model execution data")
	}
}

func TestModelExecutionExplicitNullDependsOnRegisteredSchema(t *testing.T) {
	_, allowsNull, nullRef, _ := modelExecutionFixture(t, `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"$id-placeholder","type":"null"}`, 128)
	if err := allowsNull.ValidateModelExecutionValues([]ModelExecutionValue{{TypeRef: nullRef, Value: json.RawMessage(`null`)}}); err != nil {
		t.Fatalf("explicit null rejected by null schema: %v", err)
	}
	_, rejectsNull, objectRef, _ := modelExecutionFixture(t, `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"$id-placeholder","type":"object"}`, 128)
	if err := rejectsNull.ValidateModelExecutionValues([]ModelExecutionValue{{TypeRef: objectRef, Value: json.RawMessage(`null`)}}); err == nil {
		t.Fatal("explicit null accepted by object schema")
	}
}

func TestModelExecutionDescriptorRequiresSchemaAndPositiveBoundAtMost64KiB(t *testing.T) {
	for _, tc := range []struct {
		name   string
		schema *Ref
		bound  int64
	}{
		{name: "missing schema", bound: 32},
		{name: "zero bound", schema: ptrRef(ref(SchemaKind, "vendor.example.value", 1))},
		{name: "negative bound", schema: ptrRef(ref(SchemaKind, "vendor.example.value", 1)), bound: -1},
		{name: "over maximum", schema: ptrRef(ref(SchemaKind, "vendor.example.value", 1)), bound: 64<<10 + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := NewCatalog()
			testSchema(t, catalog, ref(SchemaKind, "vendor.example.value", 1), `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"$id-placeholder","type":"null"}`)
			if err := catalog.RegisterDescriptor(Descriptor{Ref: ref(ModelExecutionKind, "vendor.example.data", 1), ImplementationVersion: "1", DisplayName: "Data", Description: "Data.", InputSchemaRef: tc.schema, ResourceBounds: ResourceBounds{MaxInputBytes: tc.bound}}); err != nil {
				return
			}
			if _, err := catalog.Freeze(); err == nil {
				t.Fatal("invalid descriptor was accepted")
			}
		})
	}
}

func TestModelExecutionDescriptorsRejectFactoriesOnEveryRegistrationPath(t *testing.T) {
	catalog := NewCatalog()
	schema := ref(SchemaKind, "vendor.example.factory-schema", 1)
	testSchema(t, catalog, schema, `{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"$id-placeholder","type":"null"}`)
	descriptor := Descriptor{Ref: ref(ModelExecutionKind, "vendor.example.factory", 1), ImplementationVersion: "1", DisplayName: "Data", Description: "Data.", InputSchemaRef: &schema, ResourceBounds: ResourceBounds{MaxInputBytes: 32}}
	factory := func(json.RawMessage) (any, error) { return struct{}{}, nil }
	if err := catalog.Register(descriptor, factory); err == nil {
		t.Fatal("Register accepted an execution data factory")
	}
	if err := catalog.RegisterDescriptor(descriptor); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterFactory(descriptor.Ref, factory); err == nil {
		t.Fatal("RegisterFactory accepted an execution data factory")
	}
	if _, err := catalog.Freeze(); err != nil {
		t.Fatalf("descriptor-only model execution kind should freeze: %v", err)
	}
}
