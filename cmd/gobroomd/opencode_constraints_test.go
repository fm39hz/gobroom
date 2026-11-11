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
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/quota"
)

// This exercises admitted quota ownership through the stock OpenCode adapter,
// the public HTTP path, and daemon IPC. Provider headers are the only source of
// measured evidence in this fixture.
func TestStockOpenCodeConstraintWorkflow(t *testing.T) {
	var phase, calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"glm-5.3-flash-free","capabilities":{"tools":{"supported":true}},"limit":{"context":200000,"output":32000}}]}`)
			return
		}
		calls.Add(1)
		if phase.Load() != 0 {
			if phase.Load() == 1 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":{"type":"FreeUsageLimitError"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"provider-ok\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()

	root := t.TempDir()
	cfg := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0"}
	d := newDaemon(cfg)
	running := false
	start := func() {
		t.Helper()
		if err := d.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		running = true
	}
	stop := func() {
		t.Helper()
		if !running {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		running = false
	}
	start()
	defer func() { stop() }()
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
	var node, connection struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "stock OpenCode", "prefix": "oc", "definitionID": "opencode", "baseUrl": upstream.URL, "protocol": "openai_chat", "modelsPath": "/zen/v1/models"}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": "public", "credentialType": "none"}), &connection); err != nil {
		t.Fatal(err)
	}
	var sibling, unrelated struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": "sibling", "credentialType": "none"}), &sibling); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": "unrelated", "credentialType": "none"}), &unrelated); err != nil {
		t.Fatal(err)
	}
	call("network_profiles.upsert", map[string]any{"id": "wire", "name": "fixture transport", "transport": map[string]any{"kind": "network_transport", "id": "fingerprint-http", "contractVersion": 1}, "options": map[string]any{"mode": "direct"}, "enabled": true})
	for _, id := range []string{connection.ID, sibling.ID, unrelated.ID} {
		call("network_assignments.set", map[string]any{"connectionID": id, "profileID": "wire"})
	}
	call("providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": connection.ID})
	var models []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("models.list", nil), &models); err != nil || len(models) != 1 {
		t.Fatalf("discovery models=%d err=%v", len(models), err)
	}
	call("custom_models.upsert", map[string]any{"id": "stock-oc-route", "providerNodeID": node.ID, "kind": "custom", "externalID": "glm-5.3-flash-free", "displayName": "fixture native", "connectionIds": []string{connection.ID}})
	call("physical_models.upsert", map[string]any{"name": "oc-physical", "sources": []any{map[string]any{"routeId": "stock-oc-route", "fidelity": "exact"}}, "enabled": true, "policy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}, "lossPolicy": map[string]any{"allow": []string{"opencode.required-wire-profile"}}})
	call("combo_models.upsert", map[string]any{"name": "oc-public", "members": []any{map[string]any{"kind": "physical", "id": "oc-physical"}}, "enabled": true, "discoverable": true, "strategy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	for _, extra := range []struct{ route, model, role, conn string }{{"fixture-sibling-route", "fixture-sibling-free", "oc-sibling", sibling.ID}, {"fixture-unrelated-route", "fixture-unrelated-free", "oc-unrelated", unrelated.ID}} {
		call("custom_models.upsert", map[string]any{"id": extra.route, "providerNodeID": node.ID, "kind": "custom", "externalID": extra.model, "displayName": extra.model, "connectionIds": []string{extra.conn}})
		call("physical_models.upsert", map[string]any{"name": extra.role + "-physical", "sources": []any{map[string]any{"routeId": extra.route, "fidelity": "exact"}}, "enabled": true, "lossPolicy": map[string]any{"allow": []string{"opencode.required-wire-profile"}}})
		call("combo_models.upsert", map[string]any{"name": extra.role, "members": []any{map[string]any{"kind": "physical", "id": extra.role + "-physical"}}, "enabled": true, "discoverable": true})
	}
	listed, err := http.Get("http://" + d.Addresses().HTTP + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(listed.Body).Decode(&inventory); err != nil {
		listed.Body.Close()
		t.Fatal(err)
	}
	listed.Body.Close()
	if listed.StatusCode != 200 || len(inventory.Data) != 3 {
		t.Fatal("public model inventory did not follow role exposure")
	}
	for _, item := range inventory.Data {
		if item.ID != "oc-public" && item.ID != "oc-sibling" && item.ID != "oc-unrelated" {
			t.Fatal("physical/source leaked into public discovery")
		}
	}
	request := func(selected string, stream bool) (int, []byte) {
		t.Helper()
		model := "oc-public"
		if selected == sibling.ID {
			model = "oc-sibling"
		}
		if selected == unrelated.ID {
			model = "oc-unrelated"
		}
		payload, _ := json.Marshal(map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "content": "hello"}}, "stream": stream})
		body := bytes.NewReader(payload)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.Addresses().HTTP+"/v1/chat/completions", body)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Connection-Id", selected)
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
	for _, stream := range []bool{false, true} {
		status, body := request(connection.ID, stream)
		if status != 200 || !strings.Contains(string(body), "provider-ok") {
			t.Fatalf("initial response: %d %s", status, body)
		}
		if stream && !strings.Contains(string(body), "[DONE]") {
			t.Fatal("SSE lacked terminal marker")
		}
	}
	// A typed admission through the public IPC DTO binds this connection to the
	// operator asserted network budget without injecting internal subject state.
	var groups netpolicy.QuotaGroupsView
	if err := json.Unmarshal(call("network_quota_groups.list", nil), &groups); err != nil {
		t.Fatal(err)
	}
	group := netpolicy.QuotaGroup{ID: "fixture-egress", Generation: "v1", Budget: "rate_limit", Connections: []string{connection.ID, sibling.ID}}
	mutation := netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &groups.Revision}
	call("network_quota_groups.upsert", mutation)
	var explanations []struct {
		Route  struct{ ID, CredentialID string }
		Usable bool
		Reason string
	}
	if err := json.Unmarshal(call("routes.explain", map[string]any{"model": "oc-public"}), &explanations); err != nil {
		t.Fatal(err)
	}
	t.Logf("configured candidates: %+v", explanations)
	phase.Store(1)
	if status, _ := request(connection.ID, false); status < 400 {
		t.Fatal("measured rejection reported success")
	}
	before := calls.Load()
	if status, _ := request(sibling.ID, false); status < 400 || calls.Load() != before {
		t.Fatal("admitted sibling was dispatched after shared budget exhaustion")
	}
	phase.Store(0)
	if status, body := request(unrelated.ID, false); status != 200 || !strings.Contains(string(body), "provider-ok") {
		if err := json.Unmarshal(call("routes.explain", map[string]any{"model": "oc-public"}), &explanations); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("unrelated source suppressed: %d %s candidates=%+v calls=%d", status, body, explanations, calls.Load())
	}
	// OpenCode's FreeUsageLimitError is deliberately a separate, unmeasured
	// signal. It must not be interpreted as numeric balance evidence.
	var quotaRows map[string]quota.Snapshot
	if err := json.Unmarshal(call("quota.list", nil), &quotaRows); err != nil {
		t.Fatalf("quota list: %v", err)
	}
	if len(quotaRows) == 0 {
		t.Fatal("measured header evidence was not retained")
	}
	shared := false
	for _, row := range quotaRows {
		if row.Constraint != nil && row.Remaining != nil && *row.Remaining == 0 {
			shared = true
		}
	}
	if !shared {
		t.Fatal("typed shared measurement not retained")
	}
	stop()
	d = newDaemon(cfg)
	start()
	var restored netpolicy.QuotaGroupsView
	if err := json.Unmarshal(call("network_quota_groups.list", nil), &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.Groups) != 1 || restored.Groups[0].Generation != "v1" {
		t.Fatalf("group lost at restart: %+v", restored)
	}
	before = calls.Load()
	if status, _ := request(sibling.ID, false); status < 400 || calls.Load() != before {
		t.Fatal("restart lost shared suppression")
	}
	if status, _ := request(unrelated.ID, false); status != 200 {
		t.Fatal("restart widened shared budget to unrelated source")
	}
	count := len(quotaRows)
	phase.Store(2)
	if status, _ := request(unrelated.ID, false); status < 400 {
		t.Fatal("unquantified refusal reported success")
	}
	quotaRows = nil
	if err := json.Unmarshal(call("quota.list", nil), &quotaRows); err != nil {
		t.Fatal(err)
	}
	if len(quotaRows) != count {
		t.Fatal("free-error name alone fabricated a numeric quota")
	}
}
