package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestLogsExplainWhyARequestFailed(t *testing.T) {
	const secret = "private-upstream-credential-77"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		switch input.Model {
		case "broken":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"worker pool lost, caller %s","type":"server_error","code":"pool_lost"}}`, secret)
		case "refused":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"messages are malformed","type":"invalid_request_error"}}`)
		case "small":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"longer than the free tier allows","code":"free_rate_limited"}}`)
		case "limited":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"Provider returned error","code":429,"metadata":{"raw":"free tier is exhausted"}}}`)
		case "cut":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"model\":\"cut\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hel\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"backend restarted\"}}\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","model":"good","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		}
	}))
	defer upstream.Close()

	d := newNetworkControlDaemon(t)
	call := func(method string, params map[string]any, result any) {
		t.Helper()
		response := d.handleIPC(t.Context(), IPCRequest{Method: method, Params: params})
		if !response.OK {
			t.Fatalf("%s: %s", method, response.Error)
		}
		data, err := json.Marshal(response.Result)
		if err == nil && result != nil {
			err = json.Unmarshal(data, result)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var node control.Provider
	var account control.Connection
	call("providers.create", map[string]any{"name": "Fixture", "prefix": "fix", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat"}, &node)
	call("connections.create", map[string]any{"providerNodeId": node.ID, "name": "Fixture", "credentialType": "api_key", "secret": secret}, &account)
	for _, model := range []string{"broken", "refused", "small", "limited", "cut", "good"} {
		call("custom_models.upsert", map[string]any{"id": model, "providerNodeId": node.ID, "kind": "custom", "externalId": model, "displayName": model, "connectionIds": []string{account.ID}}, nil)
		call("physical_models.upsert", map[string]any{"name": "p-" + model, "identity": map[string]any{"canonicalName": model}, "sources": []map[string]any{{"routeId": model, "fidelity": "exact"}}, "enabled": true}, nil)
	}
	combo := func(name string, members ...string) {
		t.Helper()
		var refs []map[string]any
		for _, member := range members {
			refs = append(refs, map[string]any{"kind": "physical", "id": "p-" + member})
		}
		call("combo_models.upsert", map[string]any{"name": name, "members": refs, "enabled": true, "discoverable": true}, nil)
	}
	combo("stops", "broken", "good")
	combo("refuses", "refused", "good")
	combo("outgrows", "small", "good")
	combo("streams", "cut")
	combo("falls-back", "limited", "good")
	combo("exhausted", "limited")

	ask := func(model string, stream bool) (int, []LogRecord) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"private-prompt"}]}`, model, stream)))
		request.Header.Set("Authorization", "Bearer network-fixture-client")
		request.Header.Set("X-Request-ID", "ask-"+model)
		response := httptest.NewRecorder()
		d.http.Handler.ServeHTTP(response, request)
		var logs []LogRecord
		call("logs.list", map[string]any{"limit": 256}, &logs)
		logs = slices.DeleteFunc(logs, func(record LogRecord) bool { return record.RequestID != "ask-"+model })
		encoded, _ := json.Marshal(logs)
		for _, private := range []string{secret, "private-prompt"} {
			if strings.Contains(string(encoded), private) {
				t.Errorf("%s: log contains %q: %s", model, private, encoded)
			}
		}
		return response.Code, logs
	}

	status, logs := ask("stops", false)
	if status != http.StatusBadGateway || len(logs) != 2 {
		t.Fatalf("stops: status=%d logs=%+v", status, logs)
	}
	if got := logs[0]; got.Message != "route failed" || got.Route != "fix/broken" || got.Connection != account.ID || got.UpstreamStatus != 500 || got.Cause == "" || got.Next != "stop" || got.Model != "stops" || got.Error != "worker pool lost, caller [redacted] (server_error, pool_lost)" {
		t.Errorf("stops: route record=%+v", got)
	}
	if got := logs[1]; got.Level != "error" || got.Error != "fix/broken: "+logs[0].Error {
		t.Errorf("stops: request record=%+v", got)
	}

	// A confirmed rejection may be replayed, but the strategy stops here.
	status, logs = ask("refuses", false)
	if status < 400 || len(logs) != 2 || logs[0].UpstreamStatus != 400 || logs[0].Next != "stop" || logs[1].Error != "fix/refused: messages are malformed (invalid_request_error)" {
		t.Errorf("refuses: status=%d logs=%+v", status, logs)
	}

	// Too large for one route says nothing about the next. The size is
	// remembered, so the same request does not pay for the refusal again.
	status, logs = ask("outgrows", false)
	if status != http.StatusOK || len(logs) != 2 || logs[0].Cause != "capability_mismatch" || logs[0].Next != "fallback" {
		t.Errorf("outgrows: status=%d logs=%+v", status, logs)
	}
	status, logs = ask("outgrows", false)
	if status != http.StatusOK || len(logs) != 3 {
		t.Errorf("outgrows again: status=%d logs=%+v", status, logs)
	}

	explain := func(prompt string) control.RouteExplanation {
		t.Helper()
		var routes []control.RouteExplanation
		call("routes.explain", map[string]any{"model": "outgrows", "request": map[string]any{"messages": []map[string]any{{"role": "user", "content": prompt}}}}, &routes)
		index := slices.IndexFunc(routes, func(route control.RouteExplanation) bool { return route.Route.ExternalModel == "small" })
		if index < 0 || len(routes[index].Compatibility) != 1 {
			t.Fatalf("explanation=%+v", routes)
		}
		return routes[index]
	}
	if got := explain(strings.Repeat("private-prompt ", 50)).Compatibility[0]; got.Compatible || !strings.Contains(got.Reason, "recently refused") {
		t.Errorf("a refused size is explained as %+v", got)
	}
	if got := explain("x").Compatibility[0]; !got.Compatible {
		t.Errorf("a smaller request is explained as %+v", got)
	}

	status, logs = ask("streams", true)
	if status != http.StatusOK || len(logs) != 2 || logs[0].Error != "backend restarted" || logs[1].Level != "error" || logs[1].Error != "fix/cut: backend restarted" {
		t.Errorf("streams: status=%d logs=%+v", status, logs)
	}

	status, logs = ask("falls-back", false)
	if status != http.StatusOK || len(logs) != 2 || logs[0].Next != "fallback" || !strings.HasSuffix(logs[0].Error, ": free tier is exhausted") || logs[1].Level != "info" || logs[1].Error != "" {
		t.Errorf("falls-back: status=%d logs=%+v", status, logs)
	}

	var health json.RawMessage
	call("health.list", nil, &health)
	if !strings.Contains(string(health), "worker pool lost, caller [redacted]") || strings.Contains(string(health), secret) {
		t.Errorf("health keeps the raw answer: %s", health)
	}

	// The same route is now cooling down, so nothing is dispatched.
	status, logs = ask("exhausted", false)
	if status < 400 || len(logs) != 1 || !strings.Contains(logs[0].Error, "fix/limited: ") {
		t.Errorf("exhausted: status=%d logs=%+v", status, logs)
	}
}

func TestRouteFailureLogKeepsDeadlinesAndDropsDepartures(t *testing.T) {
	expired, stop := context.WithTimeout(t.Context(), 0)
	defer stop()
	departed, leave := context.WithCancel(t.Context())
	leave()
	for _, tc := range []struct {
		ctx  context.Context
		want int
	}{{t.Context(), 1}, {expired, 1}, {departed, 0}} {
		d := &Daemon{}
		d.appendRouteFailure(tc.ctx, kernel.RouteFailure{Message: "no answer"})
		if len(d.logs) != tc.want {
			t.Errorf("context error %v: %d records, want %d", tc.ctx.Err(), len(d.logs), tc.want)
		}
	}
}
