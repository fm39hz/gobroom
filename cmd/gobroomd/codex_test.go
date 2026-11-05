package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
	"github.com/fm39hz/gobroom/pkg/provider"
	"github.com/fm39hz/gobroom/providers/codex"
)

func TestStockCodexAuthorizationInferenceRefreshAndRestart(t *testing.T) {
	var rejectNext atomic.Bool
	var rotated atomic.Bool
	var refreshes atomic.Int32
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			w.Header().Set("Content-Type", "application/json")
			if r.Form.Get("grant_type") == "refresh_token" {
				refreshes.Add(1)
				rotated.Store(true)
				_, _ = io.WriteString(w, `{"access_token":"fixture-rotated","token_type":"Bearer","expires_in":3600,"account_id":"fixture-account"}`)
				return
			}
			if r.Form.Get("code") != "fixture-code" || r.Form.Get("code_verifier") == "" {
				t.Error("callback exchange omitted code/PKCE verifier")
			}
			_, _ = io.WriteString(w, `{"access_token":"fixture-access","refresh_token":"fixture-refresh","token_type":"Bearer","expires_in":3600,"account_id":"fixture-account"}`)
			return
		}
		if r.URL.Path != "/responses" {
			http.NotFound(w, r)
			return
		}
		if rejectNext.CompareAndSwap(true, false) {
			http.Error(w, `{"error":{"code":"token_expired"}}`, 401)
			return
		}
		want := "Bearer fixture-access"
		if rotated.Load() {
			want = "Bearer fixture-rotated"
		}
		if r.Header.Get("Authorization") != want || r.Header.Get("ChatGPT-Account-ID") != "fixture-account" || r.Header.Get("session_id") == "" {
			t.Error("inference used wrong account/credential/session")
			http.Error(w, "bad binding", 403)
			return
		}
		var body struct {
			Model  string
			Stream bool
			Store  bool
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "gpt-5.6-luna" || !body.Stream || body.Store {
			t.Error("Codex wire requirements not applied")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_fixture\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"codex-ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture\",\"status\":\"completed\"}}\n\n")
	}))
	defer issuer.Close()
	runtime, err := provider.NewRuntimeRegistryWithModules(codex.Module{})
	if err != nil {
		t.Fatal(err)
	}
	definition, ok := runtime.Primitives.Definition(provider.ProviderDefinitionRef("codex", 1))
	if !ok {
		t.Fatal("module definition missing")
	}
	definition.ID = "codex-fixture"
	definition.Aliases = []string{"cx-fixture"}
	definition.AuthModes[0].AuthOptions = provider.AuthOptions{OAuth: &provider.OAuthFlowOptions{ClientID: "fixture-client", AuthURL: issuer.URL + "/authorize", TokenURL: issuer.URL + "/token", RedirectURL: "http://127.0.0.1:0/callback"}}
	manifest, err := provider.EncodeManifest(definition)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	manifests := filepath.Join(root, "providers")
	if err := os.Mkdir(manifests, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifests, "fixture.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	config := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), HTTPEnabled: true, HTTPAddr: "127.0.0.1:0", ProviderManifestDir: manifests}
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
		result, err := daemon.CallIPC(t.Context(), config.IPCPath, daemon.IPCRequest{Method: method, Params: params})
		if err != nil || !result.OK {
			t.Fatalf("%s: %v %s", method, err, result.Error)
		}
		raw, err := json.Marshal(result.Result)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var node, account struct{ ID string }
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "Codex fixture", "prefix": "cx-fixture", "baseUrl": issuer.URL, "protocol": "openai_responses", "definitionID": "codex-fixture"}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": "OAuth fixture", "credentialType": "oauth2"}), &account); err != nil {
		t.Fatal(err)
	}
	var setup daemon.AuthorizationSetupView
	if err := json.Unmarshal(call("auth.setup.start", map[string]any{"connectionID": account.ID}), &setup); err != nil {
		t.Fatal(err)
	}
	var consent string
	for _, action := range setup.Actions {
		if action.Kind == provider.AuthorizationOpenURL {
			consent = action.URL
		}
	}
	u, err := url.Parse(consent)
	if err != nil || consent == "" {
		t.Fatal("missing authorization action")
	}
	callback, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal(err)
	}
	q := callback.Query()
	q.Set("code", "fixture-code")
	q.Set("state", u.Query().Get("state"))
	callback.RawQuery = q.Encode()
	response, err := http.Get(callback.String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := json.Unmarshal(call("auth.setup.get", map[string]any{"sessionID": setup.SessionID}), &setup); err != nil {
			t.Fatal(err)
		}
		if setup.Status == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("authorization did not complete: %s", setup.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	call("providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": account.ID, "modelIDs": []string{"gpt-5.6-luna"}})
	var models []struct{ ID string }
	if err := json.Unmarshal(call("models.list", nil), &models); err != nil || len(models) != 1 {
		t.Fatal("static candidate assignment did not import one model")
	}
	call("physical_models.upsert", map[string]any{"name": "codex-luna-fixture", "sources": []any{map[string]any{"routeId": models[0].ID, "fidelity": "exact"}}, "enabled": true, "policy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	call("combo_models.upsert", map[string]any{"name": "codex-role-fixture", "members": []any{map[string]any{"kind": "physical", "id": "codex-luna-fixture"}}, "enabled": true, "discoverable": true, "strategy": map[string]any{"ref": map[string]any{"kind": "strategy", "id": "ordered-fallback", "contractVersion": 1}}})
	check := func(stream bool) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"model": "codex-role-fixture", "input": "hi", "stream": stream})
		r, err := http.Post("http://"+d.Addresses().HTTP+"/v1/responses", "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		data, err := io.ReadAll(r.Body)
		if err != nil || r.StatusCode != 200 || !strings.Contains(string(data), "codex-ok") {
			t.Fatalf("Codex inference status=%d err=%v body=%s", r.StatusCode, err, data)
		}
	}
	check(false)
	rejectNext.Store(true)
	check(true)
	if refreshes.Load() != 1 {
		t.Fatalf("rejected access token refreshed %d times", refreshes.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	d = newDaemon(config)
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(false)
}
