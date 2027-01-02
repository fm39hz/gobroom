package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestHTTPResourcesRunTheControlMethods(t *testing.T) {
	dir := t.TempDir()
	d := New(Config{DBPath: dir + "/gobroom.db", IPCPath: dir + "/ipc.sock", HTTPControlToken: "token"})
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Stop(context.Background()) })
	handler := d.controlHTTPHandler()
	call := func(verb, target, body string) (int, map[string]json.RawMessage) {
		t.Helper()
		request := httptest.NewRequest(verb, target, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer token")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(recorder.Body.Bytes(), &fields)
		return recorder.Code, fields
	}
	const openAI = `{"name":"OpenAI","prefix":"openai","baseUrl":"https://api.openai.test/v1","protocol":"openai_chat"}`
	status, created := call("POST", "/api/providers", openAI)
	var provider control.Provider
	if err := json.Unmarshal(created["provider"], &provider); err != nil || status != http.StatusCreated || provider.DefinitionID != "openai-compatible-chat" {
		t.Fatalf("create: status=%d body=%s err=%v", status, created, err)
	}
	if status, body := call("POST", "/api/providers", `{"name":"Anthropic","prefix":"anthropic","baseUrl":"https://api.anthropic.test/v1","protocol":"anthropic"}`); status != http.StatusCreated || !strings.Contains(string(body["provider"]), `"anthropic-messages"`) {
		t.Fatalf("anthropic: status=%d body=%s", status, body)
	}
	status, created = call("POST", "/api/connections", `{"providerNodeId":"`+provider.ID+`","name":"key","credentialType":"api_key","secret":"fixture"}`)
	var connection control.Connection
	if err := json.Unmarshal(created["connection"], &connection); err != nil || status != http.StatusCreated {
		t.Fatalf("connection: status=%d body=%s err=%v", status, created, err)
	}
	// The quota group guard used to exist on the IPC path only.
	revision := uint64(0)
	if cfg, err := d.store.NetworkConfig(t.Context()); err == nil {
		revision = cfg.Revision
	}
	group := map[string]any{"id": "group", "generation": "g1", "budget": "shared", "connections": []string{connection.ID}, "expectedRevision": revision}
	if response := d.handleIPC(t.Context(), IPCRequest{Method: control.NetworkQuotaGroupsUpsert.Name(), Params: group}); !response.OK {
		t.Fatalf("quota group: %s", response.Error)
	}
	status, created = call("POST", "/api/providers", `{"name":"Own","prefix":"own","baseUrl":"https://own.test/v1","protocol":"openai_chat"}`)
	var own control.Provider
	if err := json.Unmarshal(created["provider"], &own); err != nil || status != http.StatusCreated {
		t.Fatalf("own provider: status=%d body=%s err=%v", status, created, err)
	}
	if status, body := call("PUT", "/api/providers", `{"id":"`+own.ID+`","protocol":"anthropic"}`); status != http.StatusOK || !strings.Contains(string(body["provider"]), `"anthropic-messages"`) {
		t.Errorf("a new protocol kept the old definition: status=%d body=%s", status, body)
	}
	for _, tc := range []struct {
		name, verb, target, body string
		status                   int
		code                     control.ErrorCode
	}{
		{"prefix collision", "POST", "/api/providers", openAI, http.StatusConflict, control.CodeConflict},
		{"protocol foreign to a built-in prefix", "PUT", "/api/providers", `{"id":"` + provider.ID + `","protocol":"anthropic"}`, http.StatusConflict, control.CodeConflict},
		{"misspelled field", "POST", "/api/providers", `{"naem":"x"}`, http.StatusBadRequest, control.CodeInvalidParams},
		{"broken body", "POST", "/api/providers", `{`, http.StatusBadRequest, control.CodeInvalidRequest},
		{"grouped connection", "DELETE", "/api/connections?id=" + connection.ID, "", http.StatusConflict, control.CodeConflict},
		{"grouped provider", "DELETE", "/api/providers?id=" + provider.ID, "", http.StatusConflict, control.CodeConflict},
		{"invalid network change", "POST", "/api/network/control", `{"method":"network_assignments.set","params":{"connectionId":"absent","profileId":"absent"}}`, http.StatusBadRequest, control.CodeInvalidParams},
		{"missing id", "DELETE", "/api/custom-models", "", http.StatusBadRequest, control.CodeInvalidParams},
		{"no such verb", "PATCH", "/api/providers", "", http.StatusMethodNotAllowed, control.CodeInvalidRequest},
		{"list", "GET", "/api/connections?nodeID=" + provider.ID, "", http.StatusOK, ""},
	} {
		status, body := call(tc.verb, tc.target, tc.body)
		var code control.ErrorCode
		_ = json.Unmarshal(body["code"], &code)
		if status != tc.status || code != tc.code {
			t.Errorf("%s: status=%d code=%q body=%s, want %d %q", tc.name, status, code, body, tc.status, tc.code)
		}
	}
}
