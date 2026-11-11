package normalize

import (
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestCompilerCannotDiscardExplicitFeatureIntent(t *testing.T) {
	explicit := FeatureRequirement{Ref: extensions.Ref{Kind: "feature-evaluator", ID: "fixture.required", ContractVersion: 1}, Constraints: json.RawMessage(`{"required":true}`)}
	compiled := CompiledFeatureRequirements(nil, []FeatureRequirement{explicit})
	if len(compiled) != 1 || compiled[0].Ref != explicit.Ref || string(compiled[0].Constraints) != string(explicit.Constraints) {
		t.Fatal("compiler that omitted passthrough erased explicit requirements")
	}
}

func TestDerivedFeatureOriginSurvivesCloneWithoutBecomingClientJSON(t *testing.T) {
	explicit := FeatureRequirement{Ref: extensions.Ref{Kind: "feature-evaluator", ID: "fixture.explicit", ContractVersion: 1}}
	derived := FeatureRequirement{Ref: ImageInputFeatureRef(), Constraints: json.RawMessage(`{"mediaTypes":["image/png"]}`)}
	compiled := CompiledFeatureRequirements([]FeatureRequirement{derived}, []FeatureRequirement{explicit})
	cloned := CloneRequest(Request{Requirements: compiled})
	remaining := ExplicitFeatureRequirements(cloned.Requirements)
	if len(remaining) != 1 || remaining[0].Ref != explicit.Ref {
		t.Fatalf("cloning converted derived facts into explicit constraints: %+v", remaining)
	}
	raw, err := json.Marshal(compiled)
	if err != nil {
		t.Fatal(err)
	}
	var public []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &public); err != nil {
		t.Fatal(err)
	}
	for _, requirement := range public {
		for field := range requirement {
			if field != "ref" && field != "constraints" {
				t.Fatalf("private provenance exposed as %s", field)
			}
		}
	}
}

func TestEqualDerivedFeatureCannotReplaceExplicitOrigin(t *testing.T) {
	pinned := FeatureRequirement{Ref: ImageInputFeatureRef(), Constraints: json.RawMessage(`{"mediaTypes":["image/png"]}`)}
	compiled := CompiledFeatureRequirements([]FeatureRequirement{pinned}, []FeatureRequirement{pinned})
	if len(compiled) != 1 {
		t.Fatal("equal requirements were not deduplicated")
	}
	cloned := CloneRequest(Request{Requirements: compiled})
	if kept := ExplicitFeatureRequirements(cloned.Requirements); len(kept) != 1 || string(kept[0].Constraints) != string(pinned.Constraints) {
		t.Fatal("derived fact replaced a caller's equal explicit requirement")
	}
}
