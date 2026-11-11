package kernel

import (
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestImageInputFeatureEvaluatesDeclaredFormatConstraint(t *testing.T) {
	for _, tc := range []struct {
		name        string
		state       SupportState
		formats     []string
		constraints string
		want        bool
	}{
		{"matching", SupportNative, []string{"image/png"}, `{"mediaTypes":["image/png"]}`, true},
		{"mismatch", SupportNative, []string{"image/jpeg"}, `{"mediaTypes":["image/png"]}`, false},
		{"every image must fit", SupportNative, []string{"image/png"}, `{"mediaTypes":["image/png","image/jpeg"]}`, false},
		{"canonical MIME", SupportNative, []string{"IMAGE/PNG; charset=binary"}, `{"mediaTypes":["image/png"]}`, true},
		{"no configured format restriction", SupportNative, nil, `{"mediaTypes":["image/png"]}`, true},
		{"unknown URL with finite formats", SupportNative, []string{"image/png"}, `{"unknown":true}`, false},
		{"unknown URL without format restriction", SupportNative, nil, `{"unknown":true}`, true},
		{"unknown capability", SupportUnknown, nil, `{"mediaTypes":["image/png"]}`, false},
		{"unsupported capability", SupportUnsupported, nil, `{"mediaTypes":["image/png"]}`, false},
		{"invalid advertised format", SupportNative, []string{"png"}, `{"mediaTypes":["image/png"]}`, false},
		{"invalid request MIME", SupportNative, nil, `{"mediaTypes":["text/plain"]}`, false},
		{"unexpected field", SupportNative, nil, `{"mediaTypes":["image/png"],"allowAll":true}`, false},
		{"missing format facts", SupportNative, nil, `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{Profile: CapabilityProfile{"input.image": {State: tc.state, Formats: tc.formats}}}
			requirements := []FeatureRequirement{{Ref: extensions.Ref{Kind: FeatureEvaluatorKind, ID: "input.image", ContractVersion: 1}, Constraints: json.RawMessage(tc.constraints)}}
			got, reason := NewFeatureRegistry().Evaluate(route, requirements)
			if got != tc.want || !got && reason == "" {
				t.Fatalf("eligible=%v reason=%q want=%v", got, reason, tc.want)
			}
		})
	}
}
