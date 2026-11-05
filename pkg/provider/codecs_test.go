package provider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

// A provider module must be able to add wire requirements without copying a
// protocol codec or importing the host's internal packages.
func TestPublicStandardCodecsComposeWithoutInternalImports(t *testing.T) {
	for _, tc := range []struct {
		name   string
		codec  func() (provider.RequestCodec, provider.ResponseDecoder)
		format provider.Format
		path   string
		raw    map[string]any
		wire   string
	}{
		{"chat", provider.NewChatCodecs, provider.FormatOpenAIChat, "/chat/completions", map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hello"}}}, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
		{"responses", provider.NewResponsesCodecs, provider.FormatOpenAIResponses, "/responses", map[string]any{"input": "hello"}, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture\",\"status\":\"completed\"}}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requestCodec, decoder := tc.codec()
			prepared, err := requestCodec.Prepare(context.Background(), provider.NormalizedRequest{SourceFormat: tc.format, Stream: true, Raw: tc.raw}, provider.Route{BaseURL: "https://upstream.test/v1", ExternalModel: "native-model"}, provider.Credential{})
			if err != nil {
				t.Fatal(err)
			}
			// A codec emits an operation path. The composed endpoint owns base URL
			// resolution, so modules can reuse it with another provider endpoint.
			if prepared.URL != tc.path {
				t.Fatalf("url=%s", prepared.URL)
			}
			var payload struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(prepared.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if payload.Model != "native-model" {
				t.Fatalf("model=%q", payload.Model)
			}
			var text strings.Builder
			err = decoder.Decode(context.Background(), provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.wire))}, func(event provider.ResponseEvent) error {
				if event.Kind == provider.EventTextDelta {
					text.WriteString(event.Text)
				}
				return nil
			}, provider.StreamHooks{})
			if err != nil {
				t.Fatal(err)
			}
			if text.String() != "hello" {
				t.Fatalf("decoded text=%q", text.String())
			}
		})
	}
}

func TestPublicStandardCodecsPreserveToolAndReasoningEvents(t *testing.T) {
	for _, tc := range []struct {
		name   string
		codec  func() (provider.RequestCodec, provider.ResponseDecoder)
		format provider.Format
		raw    string
		wire   string
	}{
		{"chat", provider.NewChatCodecs, provider.FormatOpenAIChat,
			`{"messages":[{"role":"user","content":"lookup"}],"reasoning_effort":"high","tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}}]}`,
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"consider\",\"tool_calls\":[{\"index\":0,\"id\":\"call_fixture\",\"function\":{\"name\":\"lookup\",\"arguments\":\"{\\\"q\\\":\\\"weather\\\"}\"}}]}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n"},
		{"responses", provider.NewResponsesCodecs, provider.FormatOpenAIResponses,
			`{"input":"lookup","reasoning":{"effort":"high"},"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}]}`,
			"data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"consider\"}\n\ndata: {\"type\":\"response.output_item.added\",\"item_id\":\"item_fixture\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call_fixture\",\"name\":\"lookup\",\"arguments\":\"\"}}\n\ndata: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"item_fixture\",\"delta\":\"{\\\"q\\\":\\\"weather\\\"}\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw map[string]any
			if err := json.Unmarshal([]byte(tc.raw), &raw); err != nil {
				t.Fatal(err)
			}
			codec, decoder := tc.codec()
			prepared, err := codec.Prepare(t.Context(), provider.NormalizedRequest{Raw: raw, SourceFormat: tc.format, Stream: true}, provider.Route{ExternalModel: "native"}, provider.Credential{})
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err = json.NewDecoder(prepared.Body).Decode(&wire); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"tools", "reasoning_effort", "reasoning"} {
				if !reflect.DeepEqual(wire[key], raw[key]) {
					t.Fatalf("%s changed at provider seam", key)
				}
			}
			var thinking, args strings.Builder
			var id, name string
			err = decoder.Decode(t.Context(), provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.wire))}, func(e provider.ResponseEvent) error {
				if e.Kind == provider.EventThinkingDelta {
					thinking.WriteString(e.Text)
				}
				if e.Kind == provider.EventToolCallDelta {
					if e.ToolCallID != "" {
						id = e.ToolCallID
					}
					if e.ToolName != "" {
						name = e.ToolName
					}
					args.WriteString(e.ToolArguments)
				}
				return nil
			}, provider.StreamHooks{})
			if err != nil {
				t.Fatal(err)
			}
			if thinking.String() != "consider" || id != "call_fixture" || name != "lookup" || args.String() != `{"q":"weather"}` {
				t.Fatalf("lost semantic events: thinking=%q id=%q name=%q args=%q", thinking.String(), id, name, args.String())
			}
		})
	}
}
