package opencodefree

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestOpenCodeProfilePreservesCallerInput(t *testing.T) {
	codec := newChatCodec(true)
	raw := map[string]any{"messages": []any{map[string]any{"role": "system", "content": "Keep this exact instruction."}, map[string]any{"role": "user", "content": "hello"}}, "temperature": 0.4, "tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "lookup", "parameters": map[string]any{"type": "object"}}}}}
	req, err := codec.Prepare(t.Context(), provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIChat, Raw: raw}, provider.Route{NodeID: "node", ExternalModel: "glm-5.3-flash-free"}, provider.Credential{ConnectionID: "account"})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Stream      bool
		Temperature float64
		Messages    []struct {
			Role    string
			Content string
		}
		Tools []struct{ Function struct{ Name string } }
	}
	if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.Stream || got.Temperature != 0.4 || got.Messages[0].Content != "Keep this exact instruction." || len(got.Messages) != 3 || !strings.Contains(got.Messages[2].Content, "<env>") {
		t.Fatalf("caller payload lost: %#v", got)
	}
	if len(got.Tools) != 3 || got.Tools[0].Function.Name != "lookup" || got.Tools[1].Function.Name != "read" || got.Tools[2].Function.Name != "shell" {
		t.Fatalf("tool set changed incorrectly: %#v", got.Tools)
	}
	if req.Headers.Get("Authorization") != "Bearer public" || req.Headers.Get("X-Opencode-Session") == "" || req.Headers.Get("X-Opencode-Session") != req.Headers.Get("X-Opencode-Session-Id") {
		t.Fatal("missing account/session headers")
	}
	if req.URL != "/inference/v1/chat/completions" {
		t.Fatalf("path=%s", req.URL)
	}
	if len(raw["tools"].([]any)) != 1 || raw["stream"] != nil {
		t.Fatal("input mutated")
	}
}

func TestOpenCodeProfileRejectsUnapprovedMutation(t *testing.T) {
	codec := newChatCodec(false)
	_, err := codec.Prepare(t.Context(), provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIChat, Raw: map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hello"}}}}, provider.Route{}, provider.Credential{})
	if err == nil {
		t.Fatal("missing explicit profile approval accepted")
	}
}

func TestOpenCodeProfileDoesNotReplaceCallerTool(t *testing.T) {
	_, err := newChatCodec(true).Prepare(t.Context(), provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIChat, Raw: map[string]any{"messages": []any{}, "tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "read", "parameters": map[string]any{"type": "object"}}}}}}, provider.Route{}, provider.Credential{})
	if err == nil {
		t.Fatal("caller read tool silently replaced by provider tool")
	}
}

func TestOpenCodeProfileBindsToolChoiceAsJSONValue(t *testing.T) {
	_, err := newChatCodec(true).Prepare(t.Context(), provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIChat, Raw: map[string]any{"messages": []any{}, "tool_choice": json.RawMessage(`"n\u006fne"`)}}, provider.Route{}, provider.Credential{})
	if err == nil {
		t.Fatal("escaped tool_choice none bypassed profile validation")
	}
}
