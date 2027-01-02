package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/netpolicy"
)

func newNetworkControlDaemon(t *testing.T) *Daemon {
	t.Helper()
	root, err := os.MkdirTemp("", "gobroom-net-control-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err := os.MkdirAll(filepath.Join(root, "providers"), 0700); err != nil {
		t.Fatal(err)
	}
	d := New(Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), ProviderManifestDir: filepath.Join(root, "providers"), ArtifactStoreDir: filepath.Join(root, "artifacts"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0", HTTPToken: "network-fixture-client", HTTPControl: true, HTTPControlAddr: "127.0.0.1:0", HTTPControlToken: "network-fixture-admin"})
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.Stop(ctx)
	})
	return d
}

func networkControlCall(t *testing.T, d *Daemon, method string, input any) IPCResponse {
	t.Helper()
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var params map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&params); err != nil {
		t.Fatal(err)
	}
	if binary := os.Getenv("GOBROOM_TEST_CLI"); binary != "" && d.config.IPCPath != "" && (strings.HasPrefix(method, "network_profiles.") || strings.HasPrefix(method, "network_assignments.") || strings.HasPrefix(method, "network_quota_groups.")) {
		args := []string{"--ipc", d.config.IPCPath, "--json", "network"}
		switch method {
		case "network_quota_groups.list":
			args = append(args, "quota-groups", "list")
		case "network_quota_groups.get":
			args = append(args, "quota-groups", "get", "--id", fmt.Sprint(params["id"]))
		case "network_quota_groups.upsert":
			args = append(args, "quota-groups", "upsert", "--file", "-")
		case "network_quota_groups.delete":
			args = append(args, "quota-groups", "delete", "--id", fmt.Sprint(params["id"]), "--expected-revision", fmt.Sprint(params["expectedRevision"]), "--expected-generation", fmt.Sprint(params["expectedGeneration"]))
		case "network_profiles.upsert":
			args = append(args, "profiles", "upsert", "--file", "-")
		case "network_profiles.list":
			args = append(args, "profiles", "list")
		case "network_profiles.get":
			args = append(args, "profiles", "get", "--id", params["id"].(string))
			if private, _ := params["includePrivate"].(bool); private {
				args = append(args, "--include-private")
			}
		case "network_profiles.delete":
			args = append(args, "profiles", "delete", "--id", params["id"].(string))
		case "network_assignments.list":
			args = append(args, "assignments", "list")
		case "network_assignments.set":
			args = append(args, "assignments", "set", "--connection-id", params["connectionID"].(string), "--profile-id", params["profileID"].(string))
		case "network_assignments.clear":
			args = append(args, "assignments", "clear", "--connection-id", params["connectionID"].(string))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, binary, args...)
		command.Stdin = strings.NewReader(string(data))
		output, err := command.CombinedOutput()
		if err != nil {
			return IPCResponse{Error: "installed network command rejected input"}
		}
		var result any
		decoder := json.NewDecoder(strings.NewReader(string(output)))
		decoder.UseNumber()
		if err := decoder.Decode(&result); err != nil {
			t.Fatal("installed network command returned invalid JSON")
		}
		return IPCResponse{OK: true, Result: result}
	}
	return d.handleIPC(t.Context(), IPCRequest{Method: method, Params: params})
}

func TestInstalledCLIConnectionNetworkWorkflow(t *testing.T) {
	if os.Getenv("GOBROOM_TEST_CLI") == "" {
		t.Skip("installed gate requires GOBROOM_TEST_CLI")
	}
	TestStoredNetworkAssignmentsControlPublicInferenceAndRestart(t)
}

func TestNetworkProfileControlsKeepOptionsPrivateAndRejectBadReplacement(t *testing.T) {
	d := newNetworkControlDaemon(t)
	profile := netpolicy.Profile{ID: "private-proxy", Name: "Private proxy", Transport: netpolicy.HTTPProxyTransportRef, Options: json.RawMessage(`{"mode":"proxy","proxyUrl":"http://private-user:private-password@proxy.invalid:8080"}`), Enabled: true}
	if response := networkControlCall(t, d, "network_profiles.upsert", profile); !response.OK {
		t.Fatalf("profile upsert: %s", response.Error)
	}
	for method, params := range map[string]map[string]any{"network_profiles.list": {}, "network_profiles.get": {"id": profile.ID}} {
		response := networkControlCall(t, d, method, params)
		data, _ := json.Marshal(response)
		if !response.OK || strings.Contains(string(data), "private-password") || strings.Contains(string(data), "private-user") || strings.Contains(string(data), "proxy.invalid") {
			t.Fatalf("default profile response leaked options or failed: %s", data)
		}
	}
	response := networkControlCall(t, d, "network_profiles.get", map[string]any{"id": profile.ID, "includePrivate": true})
	data, _ := json.Marshal(response.Result)
	if !response.OK || !strings.Contains(string(data), "private-password") {
		t.Fatal("explicit private read did not retain configuration")
	}
	before, err := d.store.NetworkConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	profile.Options = json.RawMessage(`{"mode":"proxy","proxyUrl":7}`)
	if response := networkControlCall(t, d, "network_profiles.upsert", profile); response.OK {
		t.Fatal("schema-invalid replacement accepted")
	}
	after, err := d.store.NetworkConfig(t.Context())
	if err != nil || after.Revision != before.Revision {
		t.Fatal("rejected replacement changed durable revision")
	}
	if response := networkControlCall(t, d, "network_assignments.set", map[string]any{"connectionID": "missing", "profileID": profile.ID}); response.OK {
		t.Fatal("missing connection assignment accepted")
	}
}

func TestQuotaGroupControlsUsePrivateNetworkCASAndProtectMembership(t *testing.T) {
	d := newNetworkControlDaemon(t)
	create := func(method string, input any) string {
		t.Helper()
		response := networkControlCall(t, d, method, input)
		if !response.OK {
			t.Fatalf("%s: %s", method, response.Error)
		}
		var item struct {
			ID string `json:"id"`
		}
		encoded, _ := json.Marshal(response.Result)
		if err := json.Unmarshal(encoded, &item); err != nil || item.ID == "" {
			t.Fatalf("%s returned no ID", method)
		}
		return item.ID
	}
	node := create("providers.create", map[string]any{"name": "quota-provider", "prefix": "quota", "definitionID": "openai-compatible-chat", "protocol": "openai_chat", "baseUrl": "http://quota.invalid/v1"})
	connection := create("connections.create", map[string]any{"providerNodeID": node, "name": "quota-connection", "credentialType": "api_key", "secret": "quota-key"})
	group := netpolicy.QuotaGroup{ID: "office", Generation: "v1", Budget: "daily", Connections: []string{connection}}
	before := quotaControlView(t, d)
	if response := networkControlCall(t, d, "network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &before.Revision}); !response.OK {
		t.Fatalf("quota group upsert: %s", response.Error)
	}
	listed := networkControlCall(t, d, "network_quota_groups.list", nil)
	if !listed.OK || !strings.Contains(string(mustJSON(t, listed.Result)), "office") {
		t.Fatalf("quota group list=%#v", listed)
	}
	if response := networkControlCall(t, d, "connections.delete", map[string]any{"id": connection}); response.OK || !strings.Contains(response.Error, "quota group") {
		t.Fatalf("dangling membership deletion was not rejected: %#v", response)
	}
	current := quotaControlView(t, d)
	if response := networkControlCall(t, d, "network_quota_groups.delete", netpolicy.QuotaGroupDelete{ID: group.ID, ExpectedRevision: &current.Revision, ExpectedGeneration: &group.Generation}); !response.OK {
		t.Fatalf("quota group delete: %s", response.Error)
	}
	if response := networkControlCall(t, d, "connections.delete", map[string]any{"id": connection}); !response.OK {
		t.Fatalf("connection delete after membership removal: %s", response.Error)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func TestStoredNetworkAssignmentsControlPublicInferenceAndRestart(t *testing.T) {
	d := newNetworkControlDaemon(t)
	var callsA, callsB atomic.Int32
	proxy := func(label string, calls *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Host != "network-origin.invalid" {
				t.Errorf("unexpected proxy target %s", r.URL)
			}
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
				_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"network-native","object":"model"}]}`)
				return
			}
			if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
				t.Errorf("unexpected proxy action %s %s", r.Method, r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "network-proof", "object": "chat.completion", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": label}, "finish_reason": "stop"}}})
		}))
	}
	a, b := proxy("proxy-a", &callsA), proxy("proxy-b", &callsB)
	defer a.Close()
	defer b.Close()
	ok := func(method string, input any) json.RawMessage {
		t.Helper()
		response := networkControlCall(t, d, method, input)
		if !response.OK {
			t.Fatalf("%s: %s", method, response.Error)
		}
		data, err := json.Marshal(response.Result)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	readID := func(method string, input any) string {
		t.Helper()
		var value struct{ ID string }
		if err := json.Unmarshal(ok(method, input), &value); err != nil || value.ID == "" {
			t.Fatalf("missing %s id: %v", method, err)
		}
		return value.ID
	}
	node := readID("providers.create", map[string]any{"name": "Network fixture", "prefix": "net", "definitionID": "openai-compatible-chat", "protocol": "openai_chat", "baseUrl": "http://network-origin.invalid/v1"})
	connections := []string{
		readID("connections.create", map[string]any{"providerNodeID": node, "name": "account-a", "credentialType": "api_key", "secret": "network-fixture-key-a"}),
		readID("connections.create", map[string]any{"providerNodeID": node, "name": "account-b", "credentialType": "api_key", "secret": "network-fixture-key-b"}),
	}
	for i, endpoint := range []string{a.URL, b.URL} {
		id := []string{"profile-a", "profile-b"}[i]
		options, _ := json.Marshal(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: endpoint})
		ok("network_profiles.upsert", netpolicy.Profile{ID: id, Name: id, Transport: netpolicy.HTTPProxyTransportRef, Options: options, Enabled: true})
		ok("network_assignments.set", map[string]any{"connectionID": connections[i], "profileID": id})
		ok("connections.preview_models", map[string]any{"connectionID": connections[i]})
		ok("connections.test_inference", map[string]any{"connectionID": connections[i], "modelID": "network-native"})
	}
	ok("custom_models.upsert", map[string]any{"id": "network-route", "providerNodeID": node, "kind": "custom", "externalID": "network-native", "displayName": "network-native", "connectionIds": connections})
	ok("physical_models.upsert", map[string]any{"name": "network-physical", "identity": map[string]any{"canonicalName": "network-native"}, "sources": []any{map[string]any{"routeId": "network-route", "fidelity": "exact"}}, "enabled": true})
	ok("combo_models.upsert", map[string]any{"name": "network-role", "members": []any{map[string]any{"kind": "physical", "id": "network-physical"}}, "enabled": true, "discoverable": true})
	request := func(connection, want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.Addresses().HTTP+"/v1/chat/completions", strings.NewReader(`{"model":"network-role","messages":[{"role":"user","content":"fixture"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer network-fixture-client")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Connection-Id", connection)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 8192))
		if err != nil || response.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
			t.Fatalf("public selected-network result HTTP%d %s err=%v", response.StatusCode, body, err)
		}
	}
	request(connections[0], "proxy-a")
	request(connections[1], "proxy-b")
	if callsA.Load() < 3 || callsB.Load() < 3 {
		t.Fatalf("discovery/probe/inference proxy calls missing: a=%d b=%d", callsA.Load(), callsB.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := d.Stop(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	request(connections[0], "proxy-a")
	request(connections[1], "proxy-b")
	beforeB, err := d.connectionNetworkContext(t.Context(), connections[1])
	if err != nil {
		t.Fatal(err)
	}
	options, _ := json.Marshal(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: b.URL})
	ok("network_profiles.upsert", netpolicy.Profile{ID: "profile-a", Name: "Changed A", Transport: netpolicy.HTTPProxyTransportRef, Options: options, Enabled: true})
	if err := netpolicy.ValidateContext(beforeB); err != nil {
		t.Fatal("editing A retired B's network binding")
	}
	request(connections[0], "proxy-b")
	request(connections[1], "proxy-b")
}
