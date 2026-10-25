package externalprovider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type publicStrategyPrimitive struct{}

var _ provider.StrategyPrimitive = publicStrategyPrimitive{}

type publicStrategyOptions struct {
	Preferred    string `json:"preferred"`
	Failure      string `json:"failure"`
	AttemptLimit int    `json:"attemptLimit,omitempty"`
}

func (publicStrategyPrimitive) Plan(_ string, members []provider.MemberRef, state *provider.StrategyState) []provider.MemberRef {
	var options publicStrategyOptions
	if err := json.Unmarshal(state.Config, &options); err != nil {
		return nil
	}
	planned := append([]provider.MemberRef(nil), members...)
	if options.Preferred == "last" {
		for left, right := 0, len(planned)-1; left < right; left, right = left+1, right-1 {
			planned[left], planned[right] = planned[right], planned[left]
		}
	}
	if options.AttemptLimit > 0 && options.AttemptLimit < len(planned) {
		planned = planned[:options.AttemptLimit]
	}
	return planned
}

func (publicStrategyPrimitive) OnFailure(_ provider.StrategyFailure, state *provider.StrategyState) provider.FailureAction {
	var options publicStrategyOptions
	if err := json.Unmarshal(state.Config, &options); err != nil || options.Failure == "stop" {
		return provider.FailureStop
	}
	return provider.FailureContinue
}

var publicStrategyRef = provider.StrategyRef("example.public-policy", 1)
var publicIntegerStrategyRef = provider.StrategyRef("example.public-policy.integer", 1)
var publicStrategySchemaRef = provider.Ref{Kind: provider.SchemaKind, ID: "example.public-policy.options", ContractVersion: 1}

const publicStrategySchema = `{"type":"object","properties":{"preferred":{"type":"string","enum":["first","last"]},"failure":{"type":"string","enum":["continue","stop"]}},"required":["preferred","failure"],"additionalProperties":false}`

type publicStrategyModule struct{}

func (publicStrategyModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "example.public-policy", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

func (publicStrategyModule) Register(runtime *provider.RuntimeRegistry) error {
	if err := runtime.RegisterStrategyDefinition(provider.StrategyDefinition{
		Ref: publicIntegerStrategyRef, ID: publicIntegerStrategyRef.ID,
		Label: "External bounded attempts", Description: "Bound the external module's ordered member plan.",
		Runtime: provider.Strategy(publicIntegerStrategyRef.ID), Primitive: publicStrategyPrimitive{},
		Options: []provider.StrategyOptionDefinition{{Key: "attemptLimit", Label: "Attempt limit", Type: provider.StrategyOptionInteger, Default: 2, Minimum: 1, Maximum: 2}},
	}); err != nil {
		return err
	}
	if err := runtime.RegisterSchemaDocument(publicStrategySchemaRef, json.RawMessage(publicStrategySchema)); err != nil {
		return err
	}
	return runtime.RegisterExtension(provider.ExtensionDescriptor{
		Ref: publicStrategyRef, ImplementationVersion: "1", DisplayName: "External selection policy",
		Description:      "Select first or last and stop or continue after a rejected attempt.",
		OptionsSchemaRef: &publicStrategySchemaRef, LifecycleCapabilities: []string{"model.policy.strategy"},
	}, func(json.RawMessage) (any, error) {
		return provider.StrategyDefinition{
			Ref: publicStrategyRef, ID: publicStrategyRef.ID, Label: "External selection policy",
			Description: "Typed JSON controls independent member ordering and failure behavior.",
			Runtime:     provider.Strategy(publicStrategyRef.ID), Primitive: publicStrategyPrimitive{},
		}, nil
	})
}

func TestIndependentModulePolicyExtension(t *testing.T) {
	runPublicPolicyExtension(t, "")
}

func TestInstalledCLIPolicyExtension(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runPublicPolicyExtension(t, cli)
}

type publicPolicyFixture struct {
	host  *portabilityHost
	mu    sync.Mutex
	calls []string
	mode  string
	cli   string
}

func newPublicPolicyFixture(t *testing.T, cli string) *publicPolicyFixture {
	t.Helper()
	f := &publicPolicyFixture{cli: cli}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected policy upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		account := r.Header.Get("Authorization")
		var name string
		switch account {
		case "Bearer public-policy-fakeA":
			name = "fakeA"
		case "Bearer public-policy-fakeB":
			name = "fakeB"
		default:
			t.Errorf("unexpected policy account %q", account)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var wire struct {
			Model    string          `json:"model"`
			Messages json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || wire.Model != "policy-native" || !bytes.Contains(wire.Messages, []byte("policy question")) {
			t.Errorf("policy wire did not preserve model/prompt: model=%q err=%v", wire.Model, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, name)
		mode := f.mode
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if name == "fakeA" {
			switch mode {
			case "reject":
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"fixture rate limit","type":"rate_limit_error"}}`))
				return
			case "accepted-decode":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"choices":`))
				return
			case "accepted-202-decode":
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"choices":`))
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "policy-proof", "object": "chat.completion", "model": "policy-native", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": name}, "finish_reason": "stop"}}})
	}))
	t.Cleanup(upstream.Close)
	f.host = newPortabilityHost(t, publicStrategyModule{})
	for _, name := range []string{"fakeA", "fakeB"} {
		readID := func(method string, params map[string]any) string {
			t.Helper()
			var row struct{ ID string }
			if err := json.Unmarshal(portabilityOK(t, f.host.config.IPCPath, method, params), &row); err != nil || row.ID == "" {
				t.Fatalf("%s missing ID: %v", method, err)
			}
			return row.ID
		}
		node := readID("providers.create", map[string]any{"name": name, "prefix": name, "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": "openai-compatible-chat"})
		connection := readID("connections.create", map[string]any{"providerNodeID": node, "name": name, "credentialType": "api_key", "secret": "public-policy-" + name})
		portabilityOK(t, f.host.config.IPCPath, "custom_models.upsert", map[string]any{"id": name + "-route", "providerNodeID": node, "kind": "custom", "externalID": "policy-native", "displayName": name, "connectionIds": []string{connection}})
		portabilityOK(t, f.host.config.IPCPath, "physical_models.upsert", map[string]any{"name": name + "-physical", "identity": map[string]any{"canonicalName": "policy-native"}, "sources": []any{map[string]any{"routeId": name + "-route", "fidelity": "exact"}}, "enabled": true})
	}
	return f
}

func publicPolicyBinding(ref provider.Ref, options any) map[string]any {
	return map[string]any{"ref": ref, "config": options}
}

func publicPolicyCombo(name string, ref provider.Ref, options any) map[string]any {
	return map[string]any{"name": name, "members": []any{map[string]any{"kind": "physical", "id": "fakeA-physical"}, map[string]any{"kind": "physical", "id": "fakeB-physical"}}, "strategy": publicPolicyBinding(ref, options), "enabled": true, "discoverable": true}
}

func (f *publicPolicyFixture) combo(t *testing.T, name string, ref provider.Ref, options any) {
	t.Helper()
	if f.cli == "" {
		portabilityOK(t, f.host.config.IPCPath, "combo_models.upsert", publicPolicyCombo(name, ref, options))
		return
	}
	raw, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	portabilityCLI(t, f.cli, f.host.config.IPCPath, nil, "combo-models", "upsert", "--name", name, "--strategy", ref.ID, "--strategy-options", string(raw), "--member", `{"kind":"physical","id":"fakeA-physical"}`, "--member", `{"kind":"physical","id":"fakeB-physical"}`, "--discoverable")
}

func (f *publicPolicyFixture) call(t *testing.T, role string, success bool, want ...string) {
	t.Helper()
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	status, body := sg1Post(t, f.host, "/v1/chat/completions", map[string]any{"model": role, "messages": []any{map[string]any{"role": "user", "content": "policy question"}}}, "")
	f.mu.Lock()
	got := append([]string(nil), f.calls...)
	f.mu.Unlock()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s dispatched %v, want %v; HTTP %d: %s", role, got, want, status, body)
	}
	if success {
		var response struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &response); err != nil || status != http.StatusOK || len(response.Choices) != 1 || response.Choices[0].Message.Content != want[len(want)-1] {
			t.Fatalf("%s result HTTP %d: %s; err=%v", role, status, body, err)
		}
	} else if status < 400 {
		t.Fatalf("%s unexpectedly succeeded: HTTP %d: %s", role, status, body)
	}
}

func runPublicPolicyExtension(t *testing.T, cli string) {
	t.Helper()
	t.Run("configuration-routing-and-restart", func(t *testing.T) {
		f := newPublicPolicyFixture(t, cli)
		first := publicStrategyOptions{Preferred: "first", Failure: "continue"}
		last := publicStrategyOptions{Preferred: "last", Failure: "stop"}
		f.combo(t, "policy-first", publicStrategyRef, first)
		f.combo(t, "policy-last", publicStrategyRef, last)
		f.combo(t, "policy-integer", publicIntegerStrategyRef, map[string]any{"attemptLimit": 1})
		physical := map[string]any{"name": "policy-sources", "identity": map[string]any{"canonicalName": "policy-native"}, "sources": []any{map[string]any{"routeId": "fakeA-route", "fidelity": "exact"}, map[string]any{"routeId": "fakeB-route", "fidelity": "exact"}}, "policy": publicPolicyBinding(publicStrategyRef, last), "enabled": true}
		portabilityOK(t, f.host.config.IPCPath, "physical_models.upsert", physical)
		portabilityOK(t, f.host.config.IPCPath, "combo_models.upsert", map[string]any{"name": "policy-source-role", "members": []any{map[string]any{"kind": "physical", "id": "policy-sources"}}, "enabled": true, "discoverable": true})
		assertCatalog := func() {
			t.Helper()
			raw := portabilityOK(t, f.host.config.IPCPath, "strategies.list", nil)
			if cli != "" {
				raw = portabilityCLI(t, cli, f.host.config.IPCPath, nil, "combo-models", "strategies")
			}
			var definitions []provider.StrategyDefinition
			if err := json.Unmarshal(raw, &definitions); err != nil {
				t.Fatal(err)
			}
			for _, ref := range []provider.Ref{publicStrategyRef, publicIntegerStrategyRef} {
				found := false
				for _, definition := range definitions {
					found = found || definition.Ref == ref
				}
				if !found {
					t.Fatalf("catalog omitted exact strategy %v: %s", ref, raw)
				}
			}
		}
		assertServing := func() {
			t.Helper()
			for range 2 {
				f.call(t, "policy-first", true, "fakeA")
				f.call(t, "policy-last", true, "fakeB")
				f.call(t, "policy-source-role", true, "fakeB")
				f.call(t, "policy-integer", true, "fakeA")
			}
		}
		assertCatalog()
		assertServing()
		before := portabilityOK(t, f.host.config.IPCPath, "config.export", nil)
		// Reject malformed options and unknown exact versions through the same
		// controls used for healthy bindings, without replacing the active graph.
		for _, bad := range []any{map[string]any{"preferred": "middle", "failure": "continue"}, map[string]any{"preferred": "first", "failure": "retry"}, map[string]any{"preferred": 1, "failure": "continue"}, map[string]any{"preferred": "first", "failure": "continue", "extra": true}, map[string]any{"preferred": "first"}} {
			if response := portabilityCall(t, f.host.config.IPCPath, "combo_models.upsert", publicPolicyCombo("policy-first", publicStrategyRef, bad)); response.OK {
				t.Fatalf("invalid Combo options accepted: %v", bad)
			}
			candidate := map[string]any{}
			for key, value := range physical {
				candidate[key] = value
			}
			candidate["policy"] = publicPolicyBinding(publicStrategyRef, bad)
			if response := portabilityCall(t, f.host.config.IPCPath, "physical_models.upsert", candidate); response.OK {
				t.Fatalf("invalid Physical options accepted: %v", bad)
			}
		}
		for _, bad := range []any{map[string]any{"attemptLimit": 0}, map[string]any{"attemptLimit": 3}, map[string]any{"attemptLimit": 1.5}, map[string]any{"attemptLimit": "1"}} {
			if response := portabilityCall(t, f.host.config.IPCPath, "combo_models.upsert", publicPolicyCombo("policy-integer", publicIntegerStrategyRef, bad)); response.OK {
				t.Fatalf("invalid integer options accepted: %v", bad)
			}
		}
		if response := portabilityCall(t, f.host.config.IPCPath, "combo_models.upsert", publicPolicyCombo("policy-first", provider.StrategyRef(publicStrategyRef.ID, 2), first)); response.OK {
			t.Fatal("unregistered exact strategy version accepted")
		}
		// Portable validation/apply must reject the same bad configuration.
		badBundle := portabilityParams(t, before)
		rows, ok := badBundle["comboModels"].([]any)
		if !ok {
			t.Fatal("export omitted Combo records")
		}
		changed := false
		for _, value := range rows {
			row, ok := value.(map[string]any)
			if ok && row["name"] == "policy-first" {
				row["strategy"] = publicPolicyBinding(publicStrategyRef, map[string]any{"preferred": "invalid", "failure": "continue"})
				changed = true
			}
		}
		if !changed {
			t.Fatal("export omitted configured policy-first")
		}
		for _, method := range []string{"config.validate", "config.apply"} {
			if response := portabilityCall(t, f.host.config.IPCPath, method, badBundle); response.OK {
				t.Fatalf("%s accepted invalid strategy options", method)
			}
		}
		after := portabilityOK(t, f.host.config.IPCPath, "config.export", nil)
		canonical := func(raw []byte) string {
			t.Helper()
			normalized, err := json.Marshal(portabilityParams(t, raw))
			if err != nil {
				t.Fatal(err)
			}
			return string(normalized)
		}
		if canonical(before) != canonical(after) {
			t.Fatal("rejected strategy configuration changed exported active graph")
		}
		assertServing()
		if cli != "" {
			before = portabilityCLI(t, cli, f.host.config.IPCPath, nil, "config-export")
		}
		var exported struct {
			Combos []struct {
				Name     string `json:"name"`
				Strategy struct {
					Ref    provider.Ref          `json:"ref"`
					Config publicStrategyOptions `json:"config"`
				} `json:"strategy"`
			} `json:"comboModels"`
		}
		if err := json.Unmarshal(before, &exported); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range exported.Combos {
			if row.Name == "policy-last" {
				found = row.Strategy.Ref == publicStrategyRef && row.Strategy.Config == last
			}
		}
		if !found {
			t.Fatalf("export lost exact ref or string options: %s", before)
		}
		if cli == "" {
			portabilityOK(t, f.host.config.IPCPath, "config.validate", portabilityParams(t, before))
			portabilityOK(t, f.host.config.IPCPath, "config.apply", portabilityParams(t, before))
		} else {
			portabilityCLI(t, cli, f.host.config.IPCPath, before, "config-validate")
			portabilityCLI(t, cli, f.host.config.IPCPath, before, "config-apply")
			portabilityCLI(t, cli, f.host.config.IPCPath, nil, "combo-models", "list")
		}
		assertServing()
		// Applying a valid edited export must activate the binding's JSON,
		// rather than merely persist a catalog record. Restore the original
		// export before restart so opposite node configurations remain covered.
		edited := portabilityParams(t, before)
		editedRows, ok := edited["comboModels"].([]any)
		if !ok {
			t.Fatal("export omitted editable Combo records")
		}
		changed = false
		for _, value := range editedRows {
			row, ok := value.(map[string]any)
			if ok && row["name"] == "policy-last" {
				row["strategy"] = publicPolicyBinding(publicStrategyRef, first)
				changed = true
			}
		}
		if !changed {
			t.Fatal("export omitted editable policy-last")
		}
		apply := func(bundle map[string]any) {
			t.Helper()
			if cli == "" {
				portabilityOK(t, f.host.config.IPCPath, "config.apply", bundle)
				return
			}
			raw, err := json.Marshal(bundle)
			if err != nil {
				t.Fatal(err)
			}
			portabilityCLI(t, cli, f.host.config.IPCPath, raw, "config-apply")
		}
		apply(edited)
		f.call(t, "policy-last", true, "fakeA")
		f.call(t, "policy-first", true, "fakeA")
		apply(portabilityParams(t, before))
		assertServing()
		f.host.restart(t)
		assertCatalog()
		assertServing()
	})
	// Each case owns a fresh host/credential/health generation. A previous
	// confirmed rejection must not cool fakeA out of a later replay-veto proof.
	for _, test := range []struct {
		name, mode, failure string
		integer             bool
		success             bool
		want                []string
	}{
		{"confirmed-reject-continue", "reject", "continue", false, true, []string{"fakeA", "fakeB"}},
		{"confirmed-reject-stop", "reject", "stop", false, false, []string{"fakeA"}},
		{"integer-bounds-attempts", "reject", "continue", true, false, []string{"fakeA"}},
		{"accepted-200-decode-veto", "accepted-decode", "continue", false, false, []string{"fakeA"}},
		{"accepted-202-decode-veto", "accepted-202-decode", "continue", false, false, []string{"fakeA"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newPublicPolicyFixture(t, cli)
			f.mu.Lock()
			f.mode = test.mode
			f.mu.Unlock()
			if test.integer {
				f.combo(t, "policy-failure", publicIntegerStrategyRef, map[string]any{"attemptLimit": 1})
			} else {
				f.combo(t, "policy-failure", publicStrategyRef, publicStrategyOptions{Preferred: "first", Failure: test.failure})
			}
			f.call(t, "policy-failure", test.success, test.want...)
		})
	}
}
