package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/daemon"
	"github.com/fm39hz/gobroom/pkg/provider"
)

// These wire types deliberately live in the independent module: daemon quota
// group controls are ordinary public IPC, while their implementation types
// are private to GoBroom.
type independentQuotaGroup struct {
	ID          string   `json:"id"`
	Generation  string   `json:"generation"`
	Budget      string   `json:"budget"`
	Connections []string `json:"connections"`
}

type independentQuotaGroupsView struct {
	Revision uint64                  `json:"revision"`
	Groups   []independentQuotaGroup `json:"groups"`
}

type independentQuotaGroupMutation struct {
	independentQuotaGroup
	ExpectedRevision   uint64  `json:"expectedRevision"`
	ExpectedGeneration *string `json:"expectedGeneration,omitempty"`
}

type independentQuotaGroupResult struct {
	Revision uint64                `json:"revision"`
	Group    independentQuotaGroup `json:"group"`
}

type independentQuotaChatRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

// TestIndependentProviderQuotaSubject checks that an explicitly admitted
// network quota subject shares only the response-measured exhausted budget
// across two connections. A third connection remains independently routable.
func TestIndependentProviderQuotaSubject(t *testing.T) {
	root := t.TempDir()
	manifestDir := filepath.Join(root, "providers")
	if err := os.Mkdir(manifestDir, 0o700); err != nil {
		t.Fatal(err)
	}
	definition := opaqueStateManifest(t)
	chat := definition.Operations[provider.OperationChat]
	chat.ErrorClassifier = provider.PrimitiveRef{Kind: provider.PrimitiveErrorClassifier, ID: "http-json", ContractVersion: 1}
	chat.ErrorClassifierOptions = provider.ErrorClassifierOptions{HTTPJSON: &provider.HTTPJSONErrorClassifierOptions{
		TypePath: "/fault/kind", QuotaTypes: []string{"AllowanceSpent"}, QuotaScope: provider.ScopeOperation,
		LimitHeaders: []provider.HTTPHeaderLimitSignal{{Name: "daily", Kind: "requests", RemainingHeader: "X-Daily-Remaining", ResetHeader: "X-Daily-Reset"}},
	}}
	definition.Operations[provider.OperationChat] = chat
	manifest, err := provider.EncodeManifest(definition)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifestDir, "independent-quota.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}

	var dispatches atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dispatches.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer independent-quota-key" {
			t.Errorf("unexpected upstream credential")
			http.Error(w, "bad fixture credential", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if dispatches.Load() == 1 {
			w.Header().Set("X-Daily-Remaining", "0")
			w.Header().Set("X-Daily-Reset", time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"fault":{"kind":"AllowanceSpent","detail":"independent quota fixture"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"independent-ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(upstream.Close)

	config := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "daemon.sock"), ProviderManifestDir: manifestDir, HTTPEnabled: true, HTTPAddr: "127.0.0.1:0", HTTPToken: "independent-client-token"}
	service := daemon.NewWithProviderModules(config, opaqueStateModule{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		if err := service.Stop(stopCtx); err != nil {
			t.Errorf("stop daemon: %v", err)
		}
	})

	rpc := func(method string, params any) json.RawMessage {
		t.Helper()
		encodedParams, marshalErr := json.Marshal(params)
		if marshalErr != nil {
			t.Fatalf("encode %s parameters: %v", method, marshalErr)
		}
		var typedParams map[string]any
		decoder := json.NewDecoder(bytes.NewReader(encodedParams))
		decoder.UseNumber()
		if err := decoder.Decode(&typedParams); err != nil {
			t.Fatalf("decode %s parameters: %v", method, err)
		}
		callCtx, callCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer callCancel()
		response, callErr := daemon.CallIPC(callCtx, config.IPCPath, daemon.IPCRequest{Method: method, Params: typedParams})
		if callErr != nil || !response.OK {
			t.Fatalf("%s: response=%#v err=%v", method, response, callErr)
		}
		encoded, marshalErr := json.Marshal(response.Result)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		return encoded
	}
	createID := func(method string, params map[string]any) string {
		t.Helper()
		var result struct {
			ID string `json:"ID"`
		}
		if err := json.Unmarshal(rpc(method, params), &result); err != nil || result.ID == "" {
			t.Fatalf("%s returned id %q: %v", method, result.ID, err)
		}
		return result.ID
	}

	node := createID("providers.create", map[string]any{"name": "Independent quota provider", "prefix": "independent-quota", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": opaqueStateProviderID})
	connections := make([]string, 3)
	routes := make([]string, 3)
	physicals := make([]string, 3)
	credential, err := json.Marshal(opaqueCredentialDocument{Ticket: "independent-quota-key", Subject: "quota-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range connections {
		connections[i] = createID("connections.create", map[string]any{"providerNodeID": node, "name": "Independent quota account", "credentialType": "opaque_ticket", "secret": string(credential)})
		routes[i] = []string{"independent-shared-a", "independent-shared-b", "independent-other"}[i]
		physicals[i] = routes[i] + "-physical"
		rpc("custom_models.upsert", map[string]any{"id": routes[i], "providerNodeID": node, "kind": "custom", "externalID": routes[i], "displayName": routes[i], "connectionIds": []string{connections[i]}})
		rpc("physical_models.upsert", map[string]any{"name": physicals[i], "identity": map[string]any{"canonicalName": routes[i]}, "sources": []map[string]any{{"routeId": routes[i], "fidelity": "exact"}}, "enabled": true})
		rpc("combo_models.upsert", map[string]any{"name": routes[i] + "-role", "members": []map[string]any{{"kind": "physical", "id": physicals[i]}}, "discoverable": true, "enabled": true})
	}

	var before independentQuotaGroupsView
	if err := json.Unmarshal(rpc("network_quota_groups.list", nil), &before); err != nil {
		t.Fatal(err)
	}
	group := independentQuotaGroup{ID: "independent-office", Generation: "generation-1", Budget: "daily", Connections: connections[:2]}
	created := rpc("network_quota_groups.upsert", independentQuotaGroupMutation{independentQuotaGroup: group, ExpectedRevision: before.Revision})
	var createdView independentQuotaGroupResult
	if err := json.Unmarshal(created, &createdView); err != nil || createdView.Group.ID != group.ID {
		t.Fatalf("create quota group result=%s err=%v", created, err)
	}
	var fetched independentQuotaGroupResult
	if err := json.Unmarshal(rpc("network_quota_groups.get", struct {
		ID string `json:"id"`
	}{group.ID}), &fetched); err != nil || fetched.Group.Generation != group.Generation {
		t.Fatalf("get quota group=%#v err=%v", fetched, err)
	}
	// Update then delete exercise the revision and generation guarded IPC
	// lifecycle after the request assertions below.
	updatedGroup := group
	updatedGroup.Generation = "generation-2"
	updated := rpc("network_quota_groups.upsert", independentQuotaGroupMutation{independentQuotaGroup: updatedGroup, ExpectedRevision: createdView.Revision, ExpectedGeneration: &group.Generation})
	var updatedView independentQuotaGroupResult
	if err := json.Unmarshal(updated, &updatedView); err != nil || updatedView.Group.ID != group.ID {
		t.Fatalf("update quota group result=%s err=%v", updated, err)
	}

	post := func(role string) (int, []byte) {
		t.Helper()
		requestCtx, requestCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer requestCancel()
		requestBody, marshalErr := json.Marshal(independentQuotaChatRequest{
			Model: role,
			Messages: []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			}{{Role: "user", Content: "hello"}},
		})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		request, requestErr := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://"+service.Addresses().HTTP+"/v1/chat/completions", bytes.NewReader(requestBody))
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer independent-client-token")
		response, requestErr := (&http.Client{Timeout: 5 * time.Second}).Do(request)
		if requestErr != nil {
			t.Fatal(requestErr)
		}
		defer response.Body.Close()
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 65537))
		if readErr != nil {
			t.Fatal(readErr)
		}
		return response.StatusCode, body
	}
	status, rejection := post(routes[0] + "-role")
	type quotaFailure struct {
		Error struct {
			Code    string `json:"code"`
			Refusal *struct {
				Cause string `json:"cause"`
				Scope string `json:"effectiveScope"`
				Known bool   `json:"scopeKnown"`
			} `json:"refusal"`
		} `json:"error"`
	}
	var rejected quotaFailure
	if err := json.Unmarshal(rejection, &rejected); err != nil || status != http.StatusServiceUnavailable || rejected.Error.Code != "no_route" || rejected.Error.Refusal == nil || rejected.Error.Refusal.Cause != "quota_exhausted" {
		t.Fatalf("measured quota response status=%d body=%s err=%v", status, rejection, err)
	}
	if got := dispatches.Load(); got != 1 {
		t.Fatalf("initial upstream dispatches=%d, want 1", got)
	}
	status, siblingBody := post(routes[1] + "-role")
	var siblingFailure quotaFailure
	if err := json.Unmarshal(siblingBody, &siblingFailure); err != nil || status != http.StatusServiceUnavailable || siblingFailure.Error.Refusal == nil || !siblingFailure.Error.Refusal.Known || siblingFailure.Error.Refusal.Scope != "shared_group" {
		t.Fatalf("shared sibling lacks admitted ownership diagnostics: status=%d body=%s err=%v", status, siblingBody, err)
	}
	if got := dispatches.Load(); got != 1 {
		t.Fatalf("shared sibling reached upstream: dispatches=%d", got)
	}
	if status, body := post(routes[2] + "-role"); status != http.StatusOK {
		t.Fatalf("unrelated connection status=%d, want 200", status)
	} else {
		var success struct {
			ID      string `json:"id"`
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &success); err != nil || success.ID != "independent-ok" || len(success.Choices) != 1 || success.Choices[0].Message.Content != "ok" {
			t.Fatalf("unrelated response semantics=%#v err=%v body=%s", success, err, body)
		}
	}
	if got := dispatches.Load(); got != 2 {
		t.Fatalf("unrelated connection dispatches=%d, want 2 total", got)
	}

	var after independentQuotaGroupsView
	if err := json.Unmarshal(rpc("network_quota_groups.list", nil), &after); err != nil {
		t.Fatal(err)
	}
	deleteRequest := struct {
		ID                 string  `json:"id"`
		ExpectedRevision   uint64  `json:"expectedRevision"`
		ExpectedGeneration *string `json:"expectedGeneration"`
	}{ID: group.ID, ExpectedRevision: after.Revision, ExpectedGeneration: &updatedGroup.Generation}
	rpc("network_quota_groups.delete", deleteRequest)
	if status, _ := post(routes[1] + "-role"); status != http.StatusOK || dispatches.Load() != 3 {
		t.Fatal("removing explicit membership did not release the previously uncalled sibling")
	}
}
