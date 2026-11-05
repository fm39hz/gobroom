package provider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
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
