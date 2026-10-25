package externalprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

const (
	publicCapabilityID          = "example.public.minimum-window"
	publicCapabilityTransformID = "example.public.require-minimum-window"
	publicCapabilitySchema      = `{"type":"object","properties":{"minimum":{"type":"integer","minimum":1,"maximum":100000}},"required":["minimum"],"additionalProperties":false}`
	publicCapabilityOptions     = `{"type":"object","properties":{"minimum":{"type":"integer","minimum":1,"maximum":100000}},"required":["minimum"],"additionalProperties":false}`
)

var (
	publicCapabilityRef              = provider.Ref{Kind: provider.FeatureEvaluatorKind, ID: publicCapabilityID, ContractVersion: 1}
	publicCapabilitySchemaRef        = provider.Ref{Kind: provider.SchemaKind, ID: "example.public.minimum-window.constraints", ContractVersion: 1}
	publicCapabilityOptionsSchemaRef = provider.Ref{Kind: provider.SchemaKind, ID: "example.public.minimum-window.options", ContractVersion: 1}
)

type publicCapabilityValues struct {
	Minimum int `json:"minimum"`
}

type publicCapabilityEvidence struct {
	Window int `json:"window"`
}

type publicCapabilityEvaluator struct{}

var _ provider.FeatureEvaluator = publicCapabilityEvaluator{}

func (publicCapabilityEvaluator) Evaluate(capability provider.Capability, raw json.RawMessage) (bool, string) {
	var evidence publicCapabilityEvidence
	var required publicCapabilityValues
	if err := json.Unmarshal(capability.Constraints, &evidence); err != nil {
		return false, "capability constraints are invalid"
	}
	if err := json.Unmarshal(raw, &required); err != nil {
		return false, "requirement constraints are invalid"
	}
	if capability.State != provider.SupportNative || evidence.Window < required.Minimum {
		return false, "minimum window is unavailable"
	}
	return true, ""
}

type publicCapabilityTransform struct{}

func (publicCapabilityTransform) Definition() provider.TransformDefinition {
	optionsRef := publicCapabilityOptionsSchemaRef
	return provider.TransformDefinition{
		Ref:                   provider.Ref{Kind: provider.RequestTransformKind, ID: publicCapabilityTransformID, ContractVersion: 1},
		ImplementationVersion: "1", Label: "Require minimum window",
		Description:      "Adds a typed minimum-window requirement before routing.",
		OptionsSchemaRef: &optionsRef, Stage: provider.TransformBeforeRequirements,
		Effects: []provider.TransformEffect{provider.TransformInput},
	}
}

func (publicCapabilityTransform) Apply(_ context.Context, request *provider.NormalizedRequest, raw json.RawMessage) error {
	var options publicCapabilityValues
	if err := json.Unmarshal(raw, &options); err != nil {
		return err
	}
	constraints, err := json.Marshal(options)
	if err != nil {
		return err
	}
	return provider.AppendFeatureRequirement(request, provider.FeatureRequirement{Ref: publicCapabilityRef, Constraints: constraints})
}

type publicCapabilityModule struct{}

func (publicCapabilityModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "example.public-capability", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

func (publicCapabilityModule) Register(runtime *provider.RuntimeRegistry) error {
	if err := runtime.RegisterFeatureEvaluator(publicCapabilityRef, "1", "Minimum window", "Checks a minimum-window requirement against route capability evidence.", publicCapabilitySchemaRef, json.RawMessage(publicCapabilitySchema), publicCapabilityEvaluator{}); err != nil {
		return err
	}
	return runtime.RegisterRequestTransform(publicCapabilityTransform{}, json.RawMessage(publicCapabilityOptions))
}

func TestIndependentModuleCapabilityExtension(t *testing.T) {
	runPublicCapabilityExtension(t, "")
}

func TestInstalledCLICapabilityExtension(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runPublicCapabilityExtension(t, cli)
}

func runPublicCapabilityExtension(t *testing.T, cli string) {
	t.Helper()
	root := t.TempDir()
	var mu sync.Mutex
	var reached []string
	secrets := map[string]string{"key-low": "cap-low", "key-high": "cap-high"}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		account := secrets[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || account == "" {
			t.Errorf("bad upstream request account=%q err=%v", account, err)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		reached = append(reached, account+":"+body.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"capability-proof","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"accepted"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(upstream.Close)
	host := newPortabilityHost(t, publicCapabilityModule{})
	call := func(method string, params map[string]any) json.RawMessage {
		t.Helper()
		return portabilityOK(t, host.config.IPCPath, method, params)
	}
	cliCall := func(args ...string) json.RawMessage {
		t.Helper()
		return portabilityCLI(t, cli, host.config.IPCPath, nil, args...)
	}
	type idResult struct {
		ID string `json:"ID"`
	}
	comboMembers := make([]map[string]any, 0, 2)
	routes := make(map[string]map[string]any)
	for _, account := range []struct {
		name, key string
		window    int
	}{{"cap-low", "key-low", 32}, {"cap-high", "key-high", 128}} {
		var node, connection idResult
		if err := json.Unmarshal(call("providers.create", map[string]any{
			"name": account.name, "prefix": account.name, "baseUrl": upstream.URL + "/v1",
			"protocol": "openai_chat", "definitionID": "openai-compatible-chat",
		}), &node); err != nil || node.ID == "" {
			t.Fatalf("provider create: %#v err=%v", node, err)
		}
		if err := json.Unmarshal(call("connections.create", map[string]any{
			"providerNodeID": node.ID, "name": account.name, "credentialType": "api_key", "secret": account.key,
		}), &connection); err != nil || connection.ID == "" {
			t.Fatalf("connection create: %#v err=%v", connection, err)
		}
		profileConstraints, err := json.Marshal(publicCapabilityEvidence{Window: account.window})
		if err != nil {
			t.Fatal(err)
		}
		routeID := account.name + "-route"
		routes[account.name] = map[string]any{
			"id": routeID, "providerNodeID": node.ID, "kind": "custom", "externalID": account.name + "-upstream",
			"displayName": account.name, "connectionIds": []string{connection.ID},
			"profile": provider.CapabilityProfile{publicCapabilityID: {State: provider.SupportNative, Constraints: profileConstraints}},
		}
		call("custom_models.upsert", routes[account.name])
		physical := account.name + "-physical"
		call("physical_models.upsert", map[string]any{
			"name": physical, "identity": map[string]any{"canonicalName": account.name},
			"sources": []map[string]any{{"routeId": routeID, "fidelity": "exact"}}, "enabled": true,
		})
		comboMembers = append(comboMembers, map[string]any{"kind": "physical", "id": physical})
	}
	call("combo_models.upsert", map[string]any{"name": "public-capability-combo", "members": comboMembers, "enabled": true, "discoverable": true})

	binding := provider.TransformBinding{
		ID: "minimum-window-binding", TransformRef: provider.Ref{Kind: provider.RequestTransformKind, ID: publicCapabilityTransformID, ContractVersion: 1},
		Enabled: true, Scope: provider.TransformScope{Kind: provider.TransformScopeModel, ID: "public-capability-combo"},
		FailureMode: provider.TransformFailClosed, Options: json.RawMessage(`{"minimum":64}`),
	}
	writeBinding := func(value provider.TransformBinding) string {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "capability-transform.json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	putBinding := func(value provider.TransformBinding) {
		t.Helper()
		if cli == "" {
			call("transform_bindings.upsert", map[string]any{"id": value.ID, "transformRef": value.TransformRef, "enabled": value.Enabled, "scope": value.Scope, "failureMode": value.FailureMode, "options": value.Options})
			return
		}
		cliCall("transforms", "upsert", "--file", writeBinding(value))
	}
	listBindings := func() []provider.TransformBinding {
		t.Helper()
		var result []provider.TransformBinding
		var raw []byte
		if cli == "" {
			raw = call("transform_bindings.list", nil)
		} else {
			raw = cliCall("transforms", "list")
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("decode transform bindings: %v", err)
		}
		return result
	}
	request := func() int {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+host.service.Addresses().HTTP+"/v1/chat/completions", strings.NewReader(`{"model":"public-capability-combo","messages":[{"role":"user","content":"hello"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer client-key-4b7e")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)
		return response.StatusCode
	}
	resetReached := func() { mu.Lock(); reached = nil; mu.Unlock() }
	gotReached := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), reached...) }
	assertReached := func(want ...string) {
		t.Helper()
		if got := gotReached(); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("upstream dispatches=%v want %v", got, want)
		}
	}

	putBinding(binding)
	if status := request(); status != http.StatusOK {
		t.Fatalf("minimum 64 request status=%d", status)
	}
	assertReached("cap-high:cap-high-upstream")
	// A sufficient numeric window must not promote absent, unknown or
	// explicitly unsupported capability evidence into a usable route.
	for _, state := range []provider.SupportState{provider.SupportUnknown, provider.SupportUnsupported} {
		resetReached()
		routes["cap-low"]["profile"] = provider.CapabilityProfile{publicCapabilityID: {State: state, Constraints: json.RawMessage(`{"window":128}`)}}
		call("custom_models.upsert", routes["cap-low"])
		if status := request(); status != http.StatusOK {
			t.Fatalf("state %s request status=%d", state, status)
		}
		assertReached("cap-high:cap-high-upstream")
	}
	resetReached()
	routes["cap-low"]["profile"] = provider.CapabilityProfile{}
	call("custom_models.upsert", routes["cap-low"])
	if status := request(); status != http.StatusOK {
		t.Fatalf("absent evidence request status=%d", status)
	}
	assertReached("cap-high:cap-high-upstream")
	resetReached()
	routes["cap-high"]["profile"] = provider.CapabilityProfile{}
	call("custom_models.upsert", routes["cap-high"])
	if status := request(); status == http.StatusOK {
		t.Fatal("all absent evidence unexpectedly succeeded")
	}
	assertReached()
	for name, window := range map[string]int{"cap-low": 32, "cap-high": 128} {
		constraints, err := json.Marshal(publicCapabilityEvidence{Window: window})
		if err != nil {
			t.Fatal(err)
		}
		routes[name]["profile"] = provider.CapabilityProfile{publicCapabilityID: {State: provider.SupportNative, Constraints: constraints}}
		call("custom_models.upsert", routes[name])
	}
	resetReached()
	binding.Options = json.RawMessage(`{"minimum":200}`)
	putBinding(binding)
	if status := request(); status == http.StatusOK {
		t.Fatal("unsatisfied capability unexpectedly succeeded")
	}
	assertReached()

	// Invalid replacement must leave the previous valid binding active.
	binding.Options = json.RawMessage(`{"minimum":64}`)
	putBinding(binding)
	if response := portabilityCall(t, host.config.IPCPath, "transform_bindings.upsert", map[string]any{
		"id": binding.ID, "transformRef": binding.TransformRef, "enabled": true, "scope": binding.Scope,
		"failureMode": binding.FailureMode, "options": json.RawMessage(`{"minimum":"invalid"}`),
	}); response.OK {
		t.Fatal("invalid typed transform options were accepted")
	}
	listed := listBindings()
	var retained publicCapabilityValues
	if len(listed) != 1 {
		t.Fatalf("invalid replacement changed binding count: %d", len(listed))
	}
	if err := json.Unmarshal(listed[0].Options, &retained); err != nil || retained.Minimum != 64 {
		t.Fatalf("invalid replacement changed persisted binding: %#v", listed)
	}
	resetReached()
	if status := request(); status != http.StatusOK {
		t.Fatalf("rejected invalid replacement did not retain healthy routing: status=%d", status)
	}
	assertReached("cap-high:cap-high-upstream")
	binding.Options = json.RawMessage(`{"minimum":64}`)
	binding.Enabled = false
	putBinding(binding)
	resetReached()
	if status := request(); status != http.StatusOK {
		t.Fatalf("disabled transform request status=%d", status)
	}
	assertReached("cap-low:cap-low-upstream")

	binding.Enabled = true
	putBinding(binding)
	host.restart(t)
	resetReached()
	if status := request(); status != http.StatusOK {
		t.Fatalf("restarted transform request status=%d", status)
	}
	assertReached("cap-high:cap-high-upstream")
	if len(listBindings()) != 1 {
		t.Fatal("restart did not retain capability transform binding")
	}
}
