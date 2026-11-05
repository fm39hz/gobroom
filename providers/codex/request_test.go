package codex

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func testCodexRoute() provider.Route {
	return provider.Route{NodeID: "node", BaseURL: "https://codex.test/backend-api/codex", ExternalModel: "gpt-5.6-luna", CredentialPresentation: provider.CredentialPresentation{Header: "Authorization", Prefix: "Bearer "}}
}

func TestCodexRequestPreservesPromptToolsAndRenewableAuth(t *testing.T) {
	codec := newRequestCodec()
	raw := map[string]any{"input": "hello", "instructions": "Keep exact policy.", "reasoning": map[string]any{"effort": "high"}, "tools": []any{map[string]any{"type": "function", "name": "lookup", "parameters": map[string]any{"type": "object"}}}}
	request := provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIResponses, Raw: raw}
	request.Session.ID = "conversation"
	credential := provider.Credential{Secret: "old-access", ConnectionID: "account", AuthContext: provider.AuthContext{accountContextKey: "account-private"}}
	prepared, err := codec.Prepare(t.Context(), request, testCodexRoute(), credential)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Input        []json.RawMessage
		Instructions string
		Stream       bool
		Store        bool
		Tools        []json.RawMessage
		Reasoning    struct{ Effort string }
	}
	encoded, err := io.ReadAll(prepared.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(encoded, &body); err != nil {
		t.Fatal(err)
	}
	if !body.Stream || body.Store || body.Instructions != "Keep exact policy." || len(body.Input) != 1 || len(body.Tools) != 1 || body.Reasoning.Effort != "high" {
		t.Fatal("Codex request lost caller semantics")
	}
	if prepared.Headers.Get("ChatGPT-Account-ID") != "account-private" || prepared.Headers.Get("Authorization") != "Bearer old-access" || prepared.Headers.Get("session_id") == "" {
		t.Fatal("missing selected account/token/session")
	}
	if raw["stream"] != nil || raw["store"] != nil {
		t.Fatal("caller payload mutated")
	}
	credential.Secret = "new-access"
	if prepared.Replay == nil {
		t.Fatal("auth renewal lacks frozen replay")
	}
	renewed, err := prepared.Replay(t.Context(), credential)
	if err != nil {
		t.Fatal(err)
	}
	next, err := io.ReadAll(renewed.Body)
	if err != nil || string(next) != string(encoded) || renewed.Headers.Get("Authorization") != "Bearer new-access" {
		t.Fatal("renewal changed business payload or kept rejected token")
	}
}

func TestCodexRequestRejectsUnrepresentableGenerationLimit(t *testing.T) {
	_, err := newRequestCodec().Prepare(t.Context(), provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIResponses, Raw: map[string]any{"input": "hi", "max_output_tokens": 64}}, provider.Route{}, provider.Credential{Secret: "token", AuthContext: provider.AuthContext{accountContextKey: "account"}})
	if err == nil {
		t.Fatal("Codex output cap silently dropped or forwarded despite unsupported backend contract")
	}
}

func TestCodexOutputLimitOmissionRequiresAdmittedLoss(t *testing.T) {
	codec := newRequestCodec()
	request := provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIResponses, Raw: map[string]any{"input": "hi", "max_output_tokens": 64}}
	credential := provider.Credential{Secret: "access", AuthContext: provider.AuthContext{accountContextKey: "account"}}
	if _, err := codec.PrepareWithCompatibility(t.Context(), request, testCodexRoute(), credential, provider.CompatibilityPlan{Supported: true}); err == nil {
		t.Fatal("ungranted output limit loss accepted")
	}
	plan := provider.CompatibilityPlan{Supported: true, Losses: []provider.LossRecord{{ID: "codex.output-limit-unavailable", Requested: 64, Effective: "omitted"}}}
	prepared, err := codec.PrepareWithCompatibility(t.Context(), request, testCodexRoute(), credential, plan)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err = json.NewDecoder(prepared.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if _, exists := body["max_output_tokens"]; exists {
		t.Fatal("unsupported cap still sent after explicit loss grant")
	}
	if request.Raw["max_output_tokens"] != 64 {
		t.Fatal("caller intent mutated by provider omission")
	}
}

func TestCodexSystemRoleMappingRequiresAdmittedLoss(t *testing.T) {
	request := provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIResponses, Raw: map[string]any{"input": []any{map[string]any{"type": "message", "role": "system", "content": "Exact policy."}, map[string]any{"type": "message", "role": "user", "content": "hi"}}}}
	credential := provider.Credential{Secret: "access", AuthContext: provider.AuthContext{accountContextKey: "account"}}
	codec := newRequestCodec()
	if _, err := codec.Prepare(t.Context(), request, testCodexRoute(), credential); err == nil {
		t.Fatal("system role silently demoted without policy grant")
	}
	plan := provider.CompatibilityPlan{Supported: true, Losses: []provider.LossRecord{{ID: "codex.system-role-demotion", Requested: "system", Effective: "developer"}}}
	prepared, err := codec.PrepareWithCompatibility(t.Context(), request, testCodexRoute(), credential, plan)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Input []struct {
			Role    string
			Content string
		}
	}
	if err := json.NewDecoder(prepared.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Input[0].Role != "developer" || body.Input[0].Content != "Exact policy." {
		t.Fatal("admitted role mapping replaced caller text")
	}
}

func TestCodexRequestSessionsAreAccountScoped(t *testing.T) {
	codec := newRequestCodec()
	request := provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIResponses, Raw: map[string]any{"input": "hello", "prompt_cache_key": "caller-cache"}}
	request.Session.ID = "shared-client-id"
	first, err := codec.Prepare(t.Context(), request, testCodexRoute(), provider.Credential{Secret: "one", AuthContext: provider.AuthContext{accountContextKey: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := codec.Prepare(t.Context(), request, testCodexRoute(), provider.Credential{Secret: "two", AuthContext: provider.AuthContext{accountContextKey: "two"}})
	if err != nil {
		t.Fatal(err)
	}
	if first.Headers.Get("session_id") == second.Headers.Get("session_id") {
		t.Fatal("two Codex accounts shared backend session identity")
	}
	var a, b struct {
		Cache string `json:"prompt_cache_key"`
	}
	if err := json.NewDecoder(first.Body).Decode(&a); err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(second.Body).Decode(&b); err != nil {
		t.Fatal(err)
	}
	if a.Cache == b.Cache || a.Cache == "caller-cache" {
		t.Fatal("caller cache key escaped account scoping")
	}
	request.Raw["prompt_cache_key"] = "another-cache"
	third, err := codec.Prepare(t.Context(), request, testCodexRoute(), provider.Credential{Secret: "one", AuthContext: provider.AuthContext{accountContextKey: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Cache string `json:"prompt_cache_key"`
	}
	if err := json.NewDecoder(third.Body).Decode(&c); err != nil {
		t.Fatal(err)
	}
	if c.Cache == a.Cache || third.Headers.Get("session_id") != first.Headers.Get("session_id") {
		t.Fatal("explicit cache key changes collapsed into conversation identity")
	}
}

func TestCodexSSEErrorBeforeOutputDoesNotCommitPrelude(t *testing.T) {
	_, base := provider.NewResponsesCodecs()
	decoder := codexDecoder{base: base}
	wire := "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_fixture\"}}\n\ndata: {\"type\":\"error\",\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"capacity busy\"}}\n\n"
	var count int
	err := decoder.Decode(t.Context(), provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}, func(provider.ResponseEvent) error { count++; return nil }, provider.StreamHooks{})
	if err == nil || count != 0 {
		t.Fatalf("bootstrap error committed client output: events=%d err=%v", count, err)
	}
}

func TestCodexConfiguredWireHeaderBinding(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistryWithModules(Module{})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	_, value, err := catalog.Bind(provider.Ref{Kind: "request_codec", ID: "codex-responses-json", ContractVersion: 1}, json.RawMessage(`{"version":"0.999.0","originator":"fixture-client"}`))
	if err != nil {
		t.Fatal(err)
	}
	codec, ok := value.(provider.RequestCodec)
	if !ok {
		t.Fatal("configured codec lost public contract")
	}
	request, err := codec.Prepare(t.Context(), provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIResponses, Raw: map[string]any{"input": "hello"}}, testCodexRoute(), provider.Credential{Secret: "access", AuthContext: provider.AuthContext{accountContextKey: "account"}})
	if err != nil {
		t.Fatal(err)
	}
	if request.Headers.Get("Version") != "0.999.0" || request.Headers.Get("User-Agent") != "codex_cli_rs/0.999.0" || request.Headers.Get("Originator") != "fixture-client" {
		t.Fatal("manifest-bound wire headers ignored")
	}
	if _, err := requestCodecFactory(json.RawMessage(`{"userAgent":"unsafe\r\nInjected: value"}`)); err == nil {
		t.Fatal("wire options accepted header injection")
	}
}

func TestCodexLossDoesNotUpgradeUnsupportedSourceMapping(t *testing.T) {
	request := provider.NormalizedRequest{SourceFormat: provider.Format("independent-wire"), Raw: map[string]any{"max_output_tokens": 64}}
	plan := newRequestCodec().DescribeCompatibility(provider.CompatibilityContext{Request: request, Policy: provider.CompatibilityPolicy{RequiredFacets: []string{"generation.options"}}})
	for _, mapping := range plan {
		if mapping.Facet == "generation.options" && mapping.Disposition != provider.FacetUnsupported && mapping.Disposition != provider.FacetUnknown {
			t.Fatal("provider option loss upgraded an unsupported base translation")
		}
	}
}

func TestCodexSSEEmptyCompletionAndPostOutputError(t *testing.T) {
	for _, tc := range []struct {
		name, wire string
		wantOutput bool
	}{
		{"empty", "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_fixture\"}}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture\",\"status\":\"completed\"}}\n\n", false},
		{"after output", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\ndata: {\"type\":\"error\",\"error\":{\"message\":\"upstream failed\"}}\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, base := provider.NewResponsesCodecs()
			decoder := codexDecoder{base: base}
			count := 0
			err := decoder.Decode(t.Context(), provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.wire))}, func(provider.ResponseEvent) error { count++; return nil }, provider.StreamHooks{})
			if err == nil || (count > 0) != tc.wantOutput {
				t.Fatalf("output=%d err=%v", count, err)
			}
		})
	}
}
