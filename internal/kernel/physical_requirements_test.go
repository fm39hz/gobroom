package kernel

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/fm39hz/gobroom/internal/normalize"
)

func TestCompoundRequirementsUseOneRoute(t *testing.T) {
	headers := http.Header{}
	headers.Set("X-Gobroom-Min-Context-Tokens", "200000")
	result, err := normalize.JSON("/v1/chat/completions", headers, []byte(`{"model":"junior","reasoning_effort":"high","messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	req := CompileRequirements(result.Request)
	if req.MinimumContextTokens != 200000 || req.ReasoningEffort != "high" || !req.RequireExactEffort {
		t.Fatalf("requirements = %#v", req)
	}
	const high = `{"supported":true,"effort":["low","high","max"],"toggle":false}`
	for _, tc := range []struct {
		name        string
		window      int64
		state       SupportState
		constraints string
		want        bool
	}{
		{"exact", 200000, SupportNative, high, true},
		{"short", 199999, SupportNative, high, false},
		{"input limit only", 0, SupportNative, high, false},
		{"larger window with smaller effort", 1000000, SupportNative, `{"effort":["low"]}`, false},
		{"unspecified effort", 200000, SupportNative, "", false},
		{"conditional", 200000, SupportConditional, high, false},
		{"negative evidence", 200000, SupportNative, `{"supported":false,"effort":["high"]}`, false},
		{"duplicate", 200000, SupportNative, `{"effort":[],"effort":["high"]}`, false},
		{"unknown constraint", 200000, SupportNative, `{"effort":["high"],"condition":"premium"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Limits: TokenLimits{MaxTotalTokens: tc.window, MaxInputTokens: 1000000},
				Profile: CapabilityProfile{
					CapabilityReasoning: {State: tc.state, Constraints: json.RawMessage(tc.constraints)},
				},
			}
			if ok, reason := Eligible(route, req); ok != tc.want {
				t.Fatalf("eligible = %v, reason = %q", ok, reason)
			}
		})
	}
}

func TestExactEffortOptIn(t *testing.T) {
	body := []byte(`{"model":"junior","reasoning":{"effort":"high"},"input":"hello"}`)
	headers := http.Header{}
	for _, strict := range []bool{false, true} {
		if strict {
			headers.Set("X-Gobroom-Require-Exact-Effort", "true")
		}
		result, err := normalize.JSON("/v1/responses", headers, body)
		if err != nil {
			t.Fatal(err)
		}
		if ok, reason := Eligible(Route{}, CompileRequirements(result.Request)); ok == strict {
			t.Fatalf("strict = %v, eligible = %v, reason = %q", strict, ok, reason)
		}
	}
}

func TestInvalidRequirementHeaders(t *testing.T) {
	for _, values := range [][]string{{"0"}, {"-1"}, {"1.5"}, {"9223372036854775808"}, {"1", "2"}} {
		headers := http.Header{"X-Gobroom-Min-Context-Tokens": values}
		if _, err := normalize.JSON("/v1/chat/completions", headers, []byte(`{"model":"junior"}`)); err == nil {
			t.Errorf("accepted context header %q", values)
		}
	}
}
