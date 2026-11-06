package main

import (
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestStockOpenCodeWorkflow(t *testing.T) {
	runStockOpenCodeWorkflow(t, false)
}

func TestInstalledCLIOpenCodeRefusal(t *testing.T) {
	if os.Getenv("GOBROOM_TEST_CLI") == "" {
		t.Skip("requires absolute installed CLI path")
	}
	runStockOpenCodeWorkflow(t, true)
}

func runStockOpenCodeWorkflow(t *testing.T, exerciseRefusal bool) {
	t.Helper()
	var continuation atomic.Bool
	var refusal atomic.Bool
	var inferenceCalls atomic.Int32
	upstreamSessions := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"glm-5.3-flash-free","capabilities":{"tools":{"supported":true}},"limit":{"context":200000,"output":32000}}]}`)
			return
		}
		if r.URL.Path != "/inference/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer public" || r.Header.Get("X-Opencode-Session") == "" {
			t.Error("wrong provider binding")
			http.Error(w, "bad binding", 400)
			return
		}
		inferenceCalls.Add(1)
		if refusal.Load() {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"type":"FreeUsageLimitError","message":"Free usage limit reached"}}`)
			return
		}
		var body struct {
			Model    string
			Stream   bool
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "glm-5.3-flash-free" || !body.Stream || len(body.Tools) != 2 {
			t.Error("missing explicit wire profile")
		}
		if continuation.Load() {
			found := false
			for _, message := range body.Messages {
				if message.Role == "assistant" && string(message.Content) == `"provider-ok"` {
					found = true
				}
			}
			if !found {
				t.Error("continuation after restart lost caller assistant history")
			}
		}
		upstreamSessions <- r.Header.Get("X-Opencode-Session")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"provider-ok\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	root := t.TempDir()
	config := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0"}
	d := newDaemon(config)
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	call := func(method string, params map[string]any) json.RawMessage {
		t.Helper()
		response, err := daemon.CallIPC(t.Context(), config.IPCPath, daemon.IPCRequest{Method: method, Params: params})
		if err != nil || !response.OK {
			t.Fatalf("%s: %v %s", method, err, response.Error)
		}
		raw, err := json.Marshal(response.Result)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var node, account struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "OpenCode fixture", "prefix": "oc", "definitionID": "opencode", "baseUrl": upstream.URL, "protocol": "openai_chat", "modelsPath": "/zen/v1/models"}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": "Public fixture", "credentialType": "none"}), &account); err != nil {
		t.Fatal(err)
	}
	call("network_profiles.upsert", map[string]any{"id": "fingerprint", "name": "Fingerprint", "transport": map[string]any{"kind": "network_transport", "id": "fingerprint-http", "contractVersion": 1}, "options": map[string]any{"mode": "direct"}, "enabled": true})
	call("network_assignments.set", map[string]any{"connectionID": account.ID, "profileID": "fingerprint"})
	call("providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": account.ID})
	var models []struct {
		ID     string `json:"id"`
		Limits struct {
			MaxTotalTokens  int64 `json:"maxTotalTokens"`
			MaxOutputTokens int64 `json:"maxOutputTokens"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(call("models.list", nil), &models); err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 {
		t.Fatalf("imported %d models", len(models))
	}
	if models[0].Limits.MaxTotalTokens != 200000 || models[0].Limits.MaxOutputTokens != 32000 {
		t.Fatalf("discovery lost native limits before storage: %#v", models[0].Limits)
	}
	call("physical_models.upsert", map[string]any{"name": "glm-fixture", "sources": []any{map[string]any{"routeId": models[0].ID, "fidelity": "exact"}}, "enabled": true, "policy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}, "lossPolicy": map[string]any{"allow": []string{"opencode.required-wire-profile"}}})
	call("combo_models.upsert", map[string]any{"name": "e2e-opencode-fixture", "members": []any{map[string]any{"kind": "physical", "id": "glm-fixture"}}, "enabled": true, "discoverable": true, "strategy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	check := func(stream bool) {
		t.Helper()
		messages := []map[string]any{{"role": "user", "content": "hi"}}
		if continuation.Load() {
			messages = append(messages, map[string]any{"role": "assistant", "content": "provider-ok"}, map[string]any{"role": "user", "content": "continue"})
		}
		payload, err := json.Marshal(map[string]any{"model": "e2e-opencode-fixture", "messages": messages, "stream": stream})
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, "http://"+d.Addresses().HTTP+"/v1/chat/completions", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Session-Id", "fixture-conversation")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 200 || !strings.Contains(string(body), "provider-ok") {
			t.Logf("route explanation: %s", call("routes.explain", map[string]any{"model": "e2e-opencode-fixture", "request": map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}}}))
			t.Fatalf("stream=%t status=%d body=%s", stream, response.StatusCode, body)
		}
		if stream && !strings.Contains(string(body), "[DONE]") {
			t.Fatal("missing stream terminal")
		}
	}
	check(false)
	firstSession := <-upstreamSessions
	call("reload", nil)
	check(true)
	if next := <-upstreamSessions; next != firstSession {
		t.Fatal("conversation affinity changed without restart")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	d = newDaemon(config) // a fresh process/module lifetime, not a hot reload
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	continuation.Store(true)
	check(false)
	if next := <-upstreamSessions; next == firstSession {
		t.Fatal("fixture unexpectedly claimed durable provider cache affinity")
	}
	if exerciseRefusal {
		refusal.Store(true)
		before := inferenceCalls.Load()
		response, err := http.Post("http://"+d.Addresses().HTTP+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"e2e-opencode-fixture","messages":[{"role":"user","content":"fixture refusal"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode < 400 || inferenceCalls.Load() != before+1 {
			t.Fatal("refusal became success or unbounded retry")
		}
		cli := func(args ...string) []byte {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			output, err := exec.CommandContext(ctx, os.Getenv("GOBROOM_TEST_CLI"), append([]string{"--ipc", config.IPCPath}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("installed CLI failed: %v %s", err, output)
			}
			return output
		}
		var explanations []struct {
			Health struct {
				LastCause     string
				LastScope     string
				CooldownUntil time.Time
			}
		}
		if err := json.Unmarshal(cli("route-explain", "--model", "e2e-opencode-fixture"), &explanations); err != nil {
			t.Fatal(err)
		}
		if len(explanations) != 1 || explanations[0].Health.LastCause != "unknown" || explanations[0].Health.LastScope != "route" || explanations[0].Health.CooldownUntil.Before(time.Now().Add(50*time.Second)) {
			t.Fatalf("refusal evidence lost or widened: %+v", explanations)
		}
		var quotas map[string]json.RawMessage
		if err := json.Unmarshal(cli("quota"), &quotas); err != nil || len(quotas) != 0 {
			t.Fatalf("unmeasured refusal created numeric quota: %v %s", err, cli("quota"))
		}
	}
}
