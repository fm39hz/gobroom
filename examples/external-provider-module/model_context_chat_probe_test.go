package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/daemon"
)

// The public chat-probe proof exercises discovered native context using only
// the selected connection and model through the public control surface.
func TestIndependentModuleModelContextChatProbe(t *testing.T) {
	runModelContextChatProbe(t, "")
}

// The installed gate uses the same proof through the installed CLI controls.
func TestInstalledCLIModelContextChatProbe(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runModelContextChatProbe(t, cli)
}

func runModelContextChatProbe(t *testing.T, cli string) {
	t.Helper()
	const modelID = "native-chat-probe"
	const prompt = "Reply with OK."
	configs := map[string]modelExecutionNative{
		"probe-account-a": {Marker: "private-chat-probe-a-50431", Revision: 1},
		"probe-account-b": {Marker: "private-chat-probe-b-50431", Revision: 1},
	}
	var configMu sync.Mutex
	var modelRequests, inferenceRequests atomic.Int32
	var seenMu sync.Mutex
	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		configMu.Lock()
		config, ok := configs[account]
		configMu.Unlock()
		if !ok {
			t.Errorf("upstream received unexpected account credential")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			modelRequests.Add(1)
			raw, err := json.Marshal(config)
			if err != nil {
				t.Errorf("encode fixture native config: %v", err)
				http.Error(w, "fixture error", http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(modelExecutionCatalog{Data: []modelExecutionCatalogItem{{ID: modelID, NativeConfig: raw}}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			inferenceRequests.Add(1)
			var wire modelExecutionWire
			if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || wire.Model != modelID || wire.MaxTokens != 1 || wire.NativeConfig != config || !bytes.Contains(wire.Messages, []byte(prompt)) {
				t.Errorf("probe wire did not carry exact account context and one-token prompt")
				http.Error(w, "invalid probe", http.StatusBadRequest)
				return
			}
			seenMu.Lock()
			seen = append(seen, account)
			seenMu.Unlock()
			_, _ = io.WriteString(w, `{"id":"chat-context-probe","object":"chat.completion","model":"native-chat-probe","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`)
		default:
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	host := newPortabilityHost(t, modelExecutionModule{})
	markers := [][]byte{[]byte(configs["probe-account-a"].Marker), []byte(configs["probe-account-b"].Marker)}
	assertPrivate := func(label string, raw []byte) {
		t.Helper()
		for _, marker := range markers {
			if bytes.Contains(raw, marker) {
				t.Fatalf("private native config leaked via %s", label)
			}
		}
	}
	readID := func(raw []byte) string {
		t.Helper()
		var row struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &row); err != nil || row.ID == "" {
			t.Fatalf("public create omitted ID: %s (%v)", raw, err)
		}
		return row.ID
	}
	var nodeID string
	connections := make(map[string]string, 2)
	expectedAccounts := map[string]string{"probe-account-a": "probe-account-a", "probe-account-b": "probe-account-b"}
	for _, account := range []string{"probe-account-a", "probe-account-b"} {
		if nodeID == "" {
			nodeID = readID(portabilityOK(t, host.config.IPCPath, "providers.create", map[string]any{
				"name": "native chat probe", "prefix": "nativeprobe", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": modelExecutionID,
			}))
		}
		connectionID := readID(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{
			"providerNodeID": nodeID, "name": account, "credentialType": "api_key", "secret": account,
		}))
		connections[account] = connectionID
		result := portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{
			"nodeID": nodeID, "connectionID": connectionID, "entitlementsOnly": true,
		})
		assertPrivate("entitlements-only refresh", result)
	}
	assertNoInventory := func() {
		t.Helper()
		for _, method := range []string{"models.list", "discovered_models.list", "physical_models.list", "combo_models.list"} {
			raw := portabilityOK(t, host.config.IPCPath, method, nil)
			assertPrivate(method, raw)
			var rows []json.RawMessage
			if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 0 {
				t.Fatalf("entitlements-only setup unexpectedly populated %s: %s (%v)", method, raw, err)
			}
		}
	}
	assertNoInventory()
	assertState := func(label string, baseline map[string][]byte) {
		t.Helper()
		for method, before := range baseline {
			raw := portabilityOK(t, host.config.IPCPath, method, nil)
			assertPrivate(label+" "+method, raw)
			if !bytes.Equal(raw, before) {
				t.Fatalf("probe changed observational state %s", method)
			}
		}
	}
	snapshot := func() map[string][]byte {
		t.Helper()
		state := make(map[string][]byte)
		for _, method := range []string{"usage.list", "logs.list", "health.list", "providers.catalog", "config.export", "models.list", "discovered_models.list", "physical_models.list", "combo_models.list"} {
			state[method] = append([]byte(nil), portabilityOK(t, host.config.IPCPath, method, nil)...)
			assertPrivate("baseline "+method, state[method])
		}
		return state
	}
	probe := func(account string) {
		t.Helper()
		connectionID := connections[account]
		beforeModels := modelRequests.Load()
		beforeInference := inferenceRequests.Load()
		var raw []byte
		if cli == "" {
			response := portabilityCall(t, host.config.IPCPath, "connections.test_inference", map[string]any{"connectionID": connectionID, "modelID": modelID})
			if !response.OK {
				t.Fatalf("chat probe failed for selected connection: %s", response.Error)
			}
			raw, _ = json.Marshal(response.Result)
		} else {
			raw = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "test-inference", "--connection-id", connectionID, "--model-id", modelID)
		}
		assertPrivate("chat probe result", raw)
		if modelRequests.Load() != beforeModels || inferenceRequests.Load() != beforeInference+1 {
			t.Fatalf("probe made model catalog requests=%d and inference requests=%d", modelRequests.Load()-beforeModels, inferenceRequests.Load()-beforeInference)
		}
		seenMu.Lock()
		got := seen[len(seen)-1]
		seenMu.Unlock()
		if got != expectedAccounts[account] {
			t.Fatalf("probe used account %q for selected connection %q", got, account)
		}
	}
	for turn := range 2 {
		if turn > 0 {
			host.restart(t)
		}
		before := snapshot()
		probe("probe-account-a")
		assertState("after account A probe", before)
		probe("probe-account-b")
		assertState("after account B probe", before)
		assertNoInventory()
	}
	// Replacing one account invalidates its cached native observation. The
	// probe remains pinned to that connection and cannot borrow the other one.
	portabilityOK(t, host.config.IPCPath, "connections.update", map[string]any{"id": connections["probe-account-a"], "secret": "probe-account-a-replaced"})
	staleState := snapshot()
	before := inferenceRequests.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, callErr := daemon.CallIPC(ctx, host.config.IPCPath, daemon.IPCRequest{Method: "connections.test_inference", Params: map[string]any{"connectionID": connections["probe-account-a"], "modelID": modelID}})
	if callErr != nil && response.Error == "" {
		t.Fatalf("unexpected probe transport failure: %v", callErr)
	}
	assertPrivate("stale probe error", []byte(response.Error))
	if response.OK || inferenceRequests.Load() != before {
		t.Fatal("probe used stale or other-account native context after credential replacement")
	}
	assertState("after stale-context rejection", staleState)
	markers = append(markers, []byte("private-chat-probe-a-refreshed-50431"))
	configMu.Lock()
	configs["probe-account-a-replaced"] = modelExecutionNative{Marker: string(markers[len(markers)-1]), Revision: 2}
	delete(configs, "probe-account-a")
	configMu.Unlock()
	expectedAccounts["probe-account-a"] = "probe-account-a-replaced"
	portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": nodeID, "connectionID": connections["probe-account-a"], "entitlementsOnly": true})
	assertNoInventory()
	refreshedState := snapshot()
	probe("probe-account-a")
	assertState("after refreshed account A probe", refreshedState)
	probe("probe-account-b")
	assertState("after refreshed account B probe", refreshedState)
}
