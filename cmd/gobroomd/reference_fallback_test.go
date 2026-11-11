package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

func TestReferenceProviderFallbackCommitBoundary(t *testing.T) {
	for _, test := range []struct {
		name               string
		value              int32
		visible, forbidden string
	}{{"precommit rejection", 0, "fallback-ok", ""}, {"committed text", 1, "visible-text", "fallback-ok"}, {"accepted buffered tool", 2, "", "fallback-ok"}} {
		t.Run(test.name, func(t *testing.T) { runReferenceFallbackFixture(t, test.value, test.visible, test.forbidden) })
	}
}

func runReferenceFallbackFixture(t *testing.T, fixturePhase int32, visible, forbidden string) {
	t.Helper()
	// phase: 0 = reject first candidate before commit, 1 = partial text then
	// wire loss, 2 = partial tool call then wire loss.
	var phase atomic.Int32
	phase.Store(fixturePhase)
	var counts sync.Map // external model -> *atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"preferred"},{"id":"shared-sibling"},{"id":"independent"}]}`)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		counter, _ := counts.LoadOrStore(body.Model, &atomic.Int32{})
		counter.(*atomic.Int32).Add(1)
		switch phase.Load() {
		case 0:
			if body.Model == "preferred" {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"message":"fixture precommit rejection"}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{Delta: opencodeFixtureDelta{Content: "fallback-ok"}}}})
			writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{FinishReason: "stop"}}})
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case 1:
			w.Header().Set("Content-Type", "text/event-stream")
			writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{Delta: opencodeFixtureDelta{Content: "visible-text"}}}})
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			if hijacker, ok := w.(http.Hijacker); ok {
				conn, _, err := hijacker.Hijack()
				if err == nil {
					_ = conn.Close()
				}
			}
		case 2:
			w.Header().Set("Content-Type", "text/event-stream")
			writeOpenCodeFixtureEvent(w, opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{Delta: opencodeFixtureDelta{ToolCalls: []opencodeFixtureToolDelta{{Index: 0, ID: "call-1", Function: opencodeFixtureFunctionDelta{Name: "lookup", Arguments: `{"q":"x"}`}}}}}}})
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			if hijacker, ok := w.(http.Hijacker); ok {
				conn, _, err := hijacker.Hijack()
				if err == nil {
					_ = conn.Close()
				}
			}
		}
	}))
	defer upstream.Close()

	root := t.TempDir()
	cfg := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0"}
	d := newDaemon(cfg)
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Stop(ctx); err != nil {
			t.Errorf("stop daemon: %v", err)
		}
	}()
	call := func(method string, params any) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		var values map[string]any
		if params != nil {
			if err := json.Unmarshal(raw, &values); err != nil {
				t.Fatal(err)
			}
		}
		response, err := daemon.CallIPC(t.Context(), cfg.IPCPath, daemon.IPCRequest{Method: method, Params: values})
		if err != nil || !response.OK {
			t.Fatalf("%s: %v %s", method, err, response.Error)
		}
		encoded, err := json.Marshal(response.Result)
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	var providerNode, preferred, sibling, independent struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "fallback fixture", "prefix": "rf", "definitionID": "opencode", "baseUrl": upstream.URL, "protocol": "openai_chat", "modelsPath": "/zen/v1/models"}), &providerNode); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		name string
		dst  *struct {
			ID string `json:"id"`
		}
	}{{"preferred", &preferred}, {"shared sibling", &sibling}, {"independent", &independent}} {
		if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": providerNode.ID, "name": item.name, "credentialType": "none"}), item.dst); err != nil {
			t.Fatal(err)
		}
	}
	call("network_profiles.upsert", map[string]any{"id": "reference-wire", "name": "fixture transport", "transport": map[string]any{"kind": "network_transport", "id": "fingerprint-http", "contractVersion": 1}, "options": map[string]any{"mode": "direct"}, "enabled": true})
	for _, id := range []string{preferred.ID, sibling.ID, independent.ID} {
		call("network_assignments.set", map[string]any{"connectionID": id, "profileID": "reference-wire"})
	}
	call("providers.refresh_models", map[string]any{"nodeID": providerNode.ID, "connectionID": preferred.ID})
	for _, src := range []struct {
		route, model, physical string
		conn                   string
	}{{"rf-preferred", "preferred", "rf-pref-physical", preferred.ID}, {"rf-shared-sibling", "shared-sibling", "rf-sibling-physical", sibling.ID}, {"rf-independent", "independent", "rf-independent-physical", independent.ID}} {
		call("custom_models.upsert", map[string]any{"id": src.route, "providerNodeID": providerNode.ID, "kind": "custom", "externalID": src.model, "displayName": src.model, "connectionIds": []string{src.conn}})
		call("physical_models.upsert", map[string]any{"name": src.physical, "sources": []any{map[string]any{"routeId": src.route, "fidelity": "exact"}}, "enabled": true, "policy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}, "lossPolicy": map[string]any{"allow": []string{"opencode.required-wire-profile"}}})
	}
	call("combo_models.upsert", map[string]any{"name": "reference-fallback-role", "members": []any{map[string]any{"kind": "physical", "id": "rf-pref-physical"}, map[string]any{"kind": "physical", "id": "rf-sibling-physical"}, map[string]any{"kind": "physical", "id": "rf-independent-physical"}}, "enabled": true, "discoverable": true, "strategy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	var groups netpolicy.QuotaGroupsView
	if err := json.Unmarshal(call("network_quota_groups.list", nil), &groups); err != nil {
		t.Fatal(err)
	}
	group := netpolicy.QuotaGroup{ID: "reference-shared-egress", Generation: "v1", Budget: "rate_limit", Connections: []string{preferred.ID, sibling.ID}}
	call("network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &groups.Revision})
	request := func(stream bool) (int, []byte) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"model": "reference-fallback-role", "messages": []any{map[string]any{"role": "user", "content": "hello"}}, "stream": stream})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.Addresses().HTTP+"/v1/chat/completions", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		// This is a preference hint. The role graph above contains independent
		// physical branches, so an alternate may be selected after rejection.
		req.Header.Set("X-Connection-Id", preferred.ID)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, data
	}

	status, body := request(true)
	if fixturePhase == 0 {
		if status != http.StatusOK || !strings.Contains(string(body), visible) {
			t.Fatalf("precommit fallback status=%d body=%s", status, body)
		}
		assertReferenceCompleteSSE(t, body, visible)
		if got := loadDispatches(&counts, "preferred"); got != 1 {
			t.Fatalf("preferred dispatches=%d, want 1", got)
		}
		if got := loadDispatches(&counts, "shared-sibling"); got != 0 {
			t.Fatalf("exhausted shared sibling dispatched %d times", got)
		}
		if got := loadDispatches(&counts, "independent"); got != 1 {
			t.Fatalf("independent fallback dispatches=%d, want 1", got)
		}
		return
	}
	if strings.Contains(string(body), "[DONE]") {
		t.Fatalf("truncated committed stream reported complete: %s", body)
	}
	if fixturePhase == 2 {
		// The profile validates fragmented tool names before exposing them.
		// Accepted execution is still non-replayable even without client output.
		var failure struct {
			Error struct {
				Effect string `json:"effect"`
				Retry  string `json:"retry"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &failure); err != nil || status != http.StatusBadGateway || failure.Error.Effect != "accepted" || failure.Error.Retry != "retry_never" {
			t.Fatalf("accepted buffered tool failure lost effect/replay safety: status=%d body=%s err=%v", status, body, err)
		}
	} else if !strings.Contains(string(body), visible) || strings.Contains(string(body), forbidden) {
		t.Fatalf("committed output was lost or replayed: %s", body)
	}
	if loadDispatches(&counts, "preferred") != 1 || loadDispatches(&counts, "shared-sibling") != 0 || loadDispatches(&counts, "independent") != 0 {
		t.Fatalf("postcommit replay dispatched another source: preferred=%d sibling=%d independent=%d", loadDispatches(&counts, "preferred"), loadDispatches(&counts, "shared-sibling"), loadDispatches(&counts, "independent"))
	}
}

func assertReferenceCompleteSSE(t *testing.T, body []byte, want string) {
	t.Helper()
	var text strings.Builder
	var sawStop bool
	for _, chunk := range decodeOpenCodeFixtureStream(t, body) {
		for _, choice := range chunk.Choices {
			text.WriteString(choice.Delta.Content)
			sawStop = sawStop || choice.FinishReason == "stop"
		}
	}
	if !sawStop || text.String() != want {
		t.Fatalf("fallback SSE incomplete or wrong text: stop=%v text=%q", sawStop, text.String())
	}
}

func loadDispatches(counts *sync.Map, model string) int32 {
	value, ok := counts.Load(model)
	if !ok {
		return 0
	}
	return value.(*atomic.Int32).Load()
}
