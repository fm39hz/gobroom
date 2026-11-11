package operations

import (
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/normalize"
)

func TestChatImageRequirementsRecompileAndKeepExplicitIntent(t *testing.T) {
	snapshot, err := BuiltinSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	explicit := normalize.FeatureRequirement{Ref: extensions.Ref{Kind: "feature-evaluator", ID: "fixture.operator-intent", ContractVersion: 1}, Constraints: json.RawMessage(`{"keep":true}`)}
	request := normalize.Request{Model: "role", Operation: normalize.OperationChatGenerate, OperationContractVersion: 1, Requirements: []normalize.FeatureRequirement{explicit}, Modalities: normalize.Modalities{Vision: true}, Messages: []normalize.Message{{Role: "user", Content: []normalize.ContentPart{{Type: "image", MediaType: "image/png", Data: "AA=="}}}}}
	first, err := snapshot.Prepare(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Requirements) != 2 {
		t.Fatalf("requirements=%+v", first.Requirements)
	}
	request.Requirements = first.Requirements
	request = normalize.CloneRequest(request)
	request.Messages[0].Content = []normalize.ContentPart{{Type: "image", MediaType: "image/jpeg", Data: "AA=="}}
	second, err := snapshot.Prepare(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Requirements) != 2 {
		t.Fatalf("stale derived requirement survived recompilation: %+v", second.Requirements)
	}
	var foundExplicit, foundJPEG bool
	for _, requirement := range second.Requirements {
		if requirement.Ref == explicit.Ref {
			foundExplicit = string(requirement.Constraints) == string(explicit.Constraints)
		} else if requirement.Ref == normalize.ImageInputFeatureRef() {
			var constraint normalize.ImageInputConstraints
			if err := json.Unmarshal(requirement.Constraints, &constraint); err != nil {
				t.Fatal(err)
			}
			foundJPEG = len(constraint.MediaTypes) == 1 && constraint.MediaTypes[0] == "image/jpeg" && !constraint.Unknown
		}
	}
	if !foundExplicit || !foundJPEG {
		t.Fatalf("lost explicit or fresh derived intent: %+v", second.Requirements)
	}
}
