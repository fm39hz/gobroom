package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestStockDaemonCommittedToolDoesNotFallback(t *testing.T) {
	var primaryCalls, backupCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"primary"},{"id":"backup"}]}`)
			return
		}
		var request struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if request.Model == "primary" {
			primaryCalls.Add(1)
			writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{Delta: opencodeFixtureDelta{ToolCalls: []opencodeFixtureToolDelta{{Index: 0, ID: "call-proof", Function: opencodeFixtureFunctionDelta{Name: "lookup", Arguments: `{"city":"San`}}}}}}})
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{Delta: opencodeFixtureDelta{ToolCalls: []opencodeFixtureToolDelta{{Index: 0, Function: opencodeFixtureFunctionDelta{Arguments: ` Francisco"}`}}}}}}})
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return // accepted tool data, then EOF without finish or [DONE]
		}
		if request.Model == "backup" {
			backupCalls.Add(1)
		}
		writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{Delta: opencodeFixtureDelta{Content: "backup-called"}, FinishReason: "stop"}}})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	root := t.TempDir()
	cfg := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0"}
	d := newDaemon(cfg)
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
		response, err := daemon.CallIPC(t.Context(), cfg.IPCPath, daemon.IPCRequest{Method: method, Params: params})
		if err != nil || !response.OK {
			t.Fatalf("%s: %v %s", method, err, response.Error)
		}
		data, err := json.Marshal(response.Result)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var node, primary, backup struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "tool commit fixture", "prefix": "tc", "definitionID": "openai-compatible-chat", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat"}), &node); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		name string
		dst  *struct {
			ID string `json:"id"`
		}
	}{{"primary", &primary}, {"backup", &backup}} {
		if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": item.name, "credentialType": "api_key", "secret": "fixture-key"}), item.dst); err != nil {
			t.Fatal(err)
		}
	}
	call("providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": primary.ID})
	call("custom_models.upsert", map[string]any{"id": "tc-primary", "providerNodeID": node.ID, "kind": "custom", "externalID": "primary", "displayName": "primary", "connectionIds": []string{primary.ID}, "profile": map[string]any{"tools.function": map[string]any{"state": "native"}}})
	call("custom_models.upsert", map[string]any{"id": "tc-backup", "providerNodeID": node.ID, "kind": "custom", "externalID": "backup", "displayName": "backup", "connectionIds": []string{backup.ID}, "profile": map[string]any{"tools.function": map[string]any{"state": "native"}}})
	for _, item := range []struct{ route, physical string }{{"tc-primary", "tc-primary-physical"}, {"tc-backup", "tc-backup-physical"}} {
		call("physical_models.upsert", map[string]any{"name": item.physical, "sources": []any{map[string]any{"routeId": item.route, "fidelity": "exact"}}, "enabled": true, "policy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	}
	call("combo_models.upsert", map[string]any{"name": "tool-commit-role", "members": []any{map[string]any{"kind": "physical", "id": "tc-primary-physical"}, map[string]any{"kind": "physical", "id": "tc-backup-physical"}}, "enabled": true, "discoverable": true, "strategy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	body, _ := json.Marshal(map[string]any{"model": "tool-commit-role", "max_tokens": 128, "stream": true, "messages": []any{map[string]any{"role": "user", "content": "Look up the weather"}}, "tools": []any{map[string]any{"name": "lookup", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}}}}})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.Addresses().HTTP+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	output, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("committed tool stream status=%d body=%s", resp.StatusCode, output)
	}
	var sawTool bool
	var arguments strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var event struct {
			Type         string `json:"type"`
			ContentBlock struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			t.Fatalf("invalid Anthropic stream data: %v", err)
		}
		if event.Type == "content_block_start" && event.ContentBlock.Type == "tool_use" {
			sawTool = event.ContentBlock.ID == "call-proof" && event.ContentBlock.Name == "lookup"
		}
		if event.Type == "content_block_delta" && event.Delta.Type == "input_json_delta" {
			arguments.WriteString(event.Delta.PartialJSON)
		}
		if event.Type == "message_stop" || event.Delta.StopReason != "" {
			t.Fatalf("truncated committed tool stream reported a successful terminal: %s", output)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !sawTool || arguments.String() != `{"city":"San Francisco"}` {
		t.Fatalf("client lost tool identity or argument fragments: tool=%v arguments=%q body=%s", sawTool, arguments.String(), output)
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 0 {
		t.Fatalf("dispatches primary=%d backup=%d; want 1 and 0", primaryCalls.Load(), backupCalls.Load())
	}
}
