package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
)

type opencodeFixtureFunctionDelta struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type opencodeFixtureToolDelta struct {
	Index    int                          `json:"index"`
	ID       string                       `json:"id,omitempty"`
	Function opencodeFixtureFunctionDelta `json:"function"`
}

type opencodeFixtureDelta struct {
	Reasoning string                     `json:"reasoning_content,omitempty"`
	Content   string                     `json:"content,omitempty"`
	ToolCalls []opencodeFixtureToolDelta `json:"tool_calls,omitempty"`
}

type opencodeFixtureChoice struct {
	Delta        opencodeFixtureDelta `json:"delta"`
	FinishReason string               `json:"finish_reason,omitempty"`
}

type opencodeFixtureSSEEvent struct {
	Choices []opencodeFixtureChoice `json:"choices"`
}

type opencodeFixturePublicChunk struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Reasoning string `json:"reasoning_content"`
			Content   string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
}

func writeOpenCodeFixtureEvent(w io.Writer, event opencodeFixtureSSEEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	_, _ = io.WriteString(w, "data: ")
	_, _ = w.Write(data)
	_, _ = io.WriteString(w, "\n\n")
}

func decodeOpenCodeFixtureStream(t *testing.T, body []byte) []opencodeFixturePublicChunk {
	t.Helper()
	var chunks []opencodeFixturePublicChunk
	terminals := 0
	finished := false
	for _, line := range strings.Split(string(body), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			terminals++
			continue
		}
		if terminals != 0 {
			t.Fatal("public stream emitted data after its terminal")
		}
		var chunk opencodeFixturePublicChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			t.Fatalf("decode public SSE data: %v: %s", err, data)
		}
		chunks = append(chunks, chunk)
		for _, choice := range chunk.Choices {
			finished = finished || choice.FinishReason == "stop" || choice.FinishReason == "tool_calls"
		}
	}
	if terminals != 1 || !finished {
		t.Fatalf("public stream missing unique successful terminal: done=%d finish=%v", terminals, finished)
	}
	return chunks
}

func receiveOpenCodeFixture[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case value := <-values:
		return value
	case <-ctx.Done():
		t.Fatal("upstream observation did not arrive before fixture deadline")
		var zero T
		return zero
	}
}

func TestStockOpenCodeComboConversationToolsAndReasoning(t *testing.T) {
	type message struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolCalls  json.RawMessage `json:"tool_calls"`
		ToolCallID string          `json:"tool_call_id"`
	}
	type upstreamRequest struct {
		Model           string            `json:"model"`
		Stream          bool              `json:"stream"`
		ReasoningEffort string            `json:"reasoning_effort"`
		Messages        []message         `json:"messages"`
		Tools           []json.RawMessage `json:"tools"`
	}
	type toolCall struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	requests := make(chan upstreamRequest, 2)
	sessions := make(chan string, 2)
	var overflowRequests, dispatches atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/zen/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"glm-5.3-flash-free","capabilities":{"tools":{"supported":true}},"limit":{"context":200000,"output":32000}}]}`)
			return
		}
		if r.URL.Path != "/inference/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer public" {
			http.Error(w, "unexpected upstream binding", http.StatusBadRequest)
			return
		}
		dispatches.Add(1)
		var got upstreamRequest
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			http.Error(w, "invalid upstream JSON", http.StatusBadRequest)
			return
		}
		select {
		case requests <- got:
		default:
			overflowRequests.Add(1)
		}
		select {
		case sessions <- r.Header.Get("X-Opencode-Session"):
		default:
			overflowRequests.Add(1)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(got.Messages) <= 2 { // profile prompt and first caller turn
			first := opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{}}}
			first.Choices[0].Delta.Reasoning = "plan"
			first.Choices[0].Delta.ToolCalls = []opencodeFixtureToolDelta{{Index: 0, ID: "call-weather", Function: opencodeFixtureFunctionDelta{Name: "weather", Arguments: `{"city":"San`}}}
			writeOpenCodeFixtureEvent(w, first)
			second := opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{FinishReason: "tool_calls"}}}
			second.Choices[0].Delta.ToolCalls = []opencodeFixtureToolDelta{{Index: 0, Function: opencodeFixtureFunctionDelta{Arguments: ` Francisco"}`}}}
			writeOpenCodeFixtureEvent(w, second)
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		final := opencodeFixtureSSEEvent{Choices: []opencodeFixtureChoice{{}}}
		final.Choices[0].Delta.Reasoning = "done"
		final.Choices[0].Delta.Content = "sunny"
		writeOpenCodeFixtureEvent(w, final)
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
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
			t.Error(err)
		}
	}()
	call := func(method string, params map[string]any) json.RawMessage {
		t.Helper()
		response, err := daemon.CallIPC(t.Context(), cfg.IPCPath, daemon.IPCRequest{Method: method, Params: params})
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
	if err := json.Unmarshal(call("providers.create", map[string]any{"name": "OpenCode conversation", "prefix": "oc", "definitionID": "opencode", "baseUrl": upstream.URL, "protocol": "openai_chat", "modelsPath": "/zen/v1/models"}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(call("connections.create", map[string]any{"providerNodeID": node.ID, "name": "public", "credentialType": "none"}), &connection); err != nil {
		t.Fatal(err)
	}
	call("network_profiles.upsert", map[string]any{"id": "wire", "name": "fixture transport", "transport": map[string]any{"kind": "network_transport", "id": "fingerprint-http", "contractVersion": 1}, "options": map[string]any{"mode": "direct"}, "enabled": true})
	call("network_assignments.set", map[string]any{"connectionID": connection.ID, "profileID": "wire"})
	call("providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": connection.ID})
	var models []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(call("models.list", nil), &models); err != nil || len(models) != 1 {
		t.Fatalf("models=%d err=%v", len(models), err)
	}
	call("physical_models.upsert", map[string]any{"name": "conversation-physical", "sources": []any{map[string]any{"routeId": models[0].ID, "fidelity": "exact"}}, "enabled": true, "lossPolicy": map[string]any{"allow": []string{"opencode.required-wire-profile"}}})
	call("combo_models.upsert", map[string]any{"name": "conversation-combo", "members": []any{map[string]any{"kind": "physical", "id": "conversation-physical"}}, "enabled": true, "discoverable": true})

	toolSchema := map[string]any{"type": "function", "function": map[string]any{"name": "weather", "description": "Look up weather", "parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}}
	post := func(body map[string]any) (int, []byte) {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.Addresses().HTTP+"/v1/chat/completions", bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Session-Id", "task6-conversation")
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
	first := map[string]any{"model": "conversation-combo", "messages": []any{map[string]any{"role": "user", "content": "Weather in San Francisco?"}}, "tools": []any{toolSchema}, "reasoning_effort": "high", "stream": true}
	status, firstBody := post(first)
	if status != http.StatusOK {
		t.Fatalf("first status=%d body=%s", status, firstBody)
	}
	firstReq := receiveOpenCodeFixture(t, requests)
	firstSession := receiveOpenCodeFixture(t, sessions)
	if firstSession == "" || firstReq.Model != "glm-5.3-flash-free" || !firstReq.Stream || firstReq.ReasoningEffort != "high" {
		t.Fatalf("first upstream request lost model/stream/reasoning/session: %+v session=%q", firstReq, firstSession)
	}
	if len(firstReq.Tools) != 3 {
		t.Fatalf("upstream tools=%d, want caller tool plus two profile tools", len(firstReq.Tools))
	}
	var callerTool map[string]any
	if err := json.Unmarshal(firstReq.Tools[0], &callerTool); err != nil {
		t.Fatal(err)
	}
	wantTool, _ := json.Marshal(toolSchema)
	if !json.Valid(firstReq.Tools[0]) || !reflect.DeepEqual(callerTool, func() map[string]any { var m map[string]any; _ = json.Unmarshal(wantTool, &m); return m }()) {
		t.Fatalf("caller schema changed: %s", firstReq.Tools[0])
	}
	var streamedReasoning, streamedArguments strings.Builder
	var streamedID, streamedName string
	for _, chunk := range decodeOpenCodeFixtureStream(t, firstBody) {
		for _, choice := range chunk.Choices {
			streamedReasoning.WriteString(choice.Delta.Reasoning)
			for _, tool := range choice.Delta.ToolCalls {
				if tool.ID != "" {
					streamedID = tool.ID
				}
				if tool.Function.Name != "" {
					streamedName = tool.Function.Name
				}
				streamedArguments.WriteString(tool.Function.Arguments)
			}
		}
	}
	if streamedReasoning.String() != "plan" || streamedID != "call-weather" || streamedName != "weather" || streamedArguments.String() != `{"city":"San Francisco"}` {
		t.Fatalf("public stream semantics: reasoning=%q id=%q name=%q arguments=%q", streamedReasoning.String(), streamedID, streamedName, streamedArguments.String())
	}

	second := map[string]any{"model": "conversation-combo", "messages": []any{
		map[string]any{"role": "user", "content": "Weather in San Francisco?"},
		map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "call-weather", "type": "function", "function": map[string]any{"name": "weather", "arguments": `{"city":"San Francisco"}`}}}},
		map[string]any{"role": "tool", "tool_call_id": "call-weather", "content": `{"forecast":"sunny"}`},
		map[string]any{"role": "user", "content": "Summarize it."},
	}, "tools": []any{toolSchema}, "reasoning_effort": "high", "stream": true}
	status, secondBody := post(second)
	if status != http.StatusOK {
		t.Fatalf("second status=%d body=%s", status, secondBody)
	}
	secondReq := receiveOpenCodeFixture(t, requests)
	secondSession := receiveOpenCodeFixture(t, sessions)
	if secondSession != firstSession {
		t.Fatalf("session affinity changed: first=%q second=%q", firstSession, secondSession)
	}
	if secondReq.ReasoningEffort != "high" || len(secondReq.Messages) != 5 {
		t.Fatalf("second request lost reasoning/history: %+v", secondReq)
	}
	var calls []toolCall
	if err := json.Unmarshal(secondReq.Messages[2].ToolCalls, &calls); err != nil || len(calls) != 1 {
		t.Fatalf("assistant tool calls=%s err=%v", secondReq.Messages[2].ToolCalls, err)
	}
	callValue := calls[0]
	if secondReq.Messages[2].Role != "assistant" || callValue.ID != "call-weather" || callValue.Function.Name != "weather" || callValue.Function.Arguments != `{"city":"San Francisco"}` || secondReq.Messages[3].Role != "tool" || secondReq.Messages[3].ToolCallID != "call-weather" || string(secondReq.Messages[3].Content) != `"{\"forecast\":\"sunny\"}"` {
		t.Fatalf("tool roundtrip history changed: %+v", secondReq.Messages[2:4])
	}
	var finalReasoning, finalText strings.Builder
	for _, chunk := range decodeOpenCodeFixtureStream(t, secondBody) {
		for _, choice := range chunk.Choices {
			finalReasoning.WriteString(choice.Delta.Reasoning)
			finalText.WriteString(choice.Delta.Content)
		}
	}
	if finalReasoning.String() != "done" || finalText.String() != "sunny" {
		t.Fatalf("final response semantics: reasoning=%q text=%q", finalReasoning.String(), finalText.String())
	}
	if dispatches.Load() != 2 || overflowRequests.Load() != 0 {
		t.Fatalf("conversation dispatched unexpected attempts: calls=%d overflow=%d", dispatches.Load(), overflowRequests.Load())
	}
}
