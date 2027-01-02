package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
)

// departingBody delivers its text, then the client leaves while the upstream
// connection is still open, as SDKs do on the terminal frame.
type departingBody struct {
	io.Reader
	leave func()
}

func (b *departingBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == io.EOF {
		b.leave()
		return n, context.Canceled
	}
	return n, err
}
func (*departingBody) Close() error { return nil }

func TestClientLeavingAfterTheTerminalFrameIsASuccess(t *testing.T) {
	const text = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	const finish = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
	const usage = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2}}\n\n"
	chat := `{"model":"junior","stream":true,"messages":[{"role":"user","content":"hello"}]}`
	messages := `{"model":"junior","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"hello"}]}`
	for _, tc := range []struct {
		name, path, body, wire, want string
	}{
		{"after the whole stream", "/v1/chat/completions", chat, text + finish + usage + "data: [DONE]\n\n", "ok"},
		{"before the trailing blank line", "/v1/chat/completions", chat, text + finish + usage + "data: [DONE]\n", "ok"},
		{"in the middle of the answer", "/v1/chat/completions", chat, text, "cancelled"},
		{"translated terminal not yet written", "/v1/messages", messages, text + finish + "data: [DONE]\n\n", "cancelled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			composed := NewAdapter().(kernel.ComposedAdapter)
			composed.Transport = kernel.HTTPTransport{Client: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: &departingBody{strings.NewReader(tc.wire), cancel}, Request: request}, nil
			})}}
			engine := departureKernel(t, composed)
			parsed, err := normalize.JSON(tc.path, http.Header{"Anthropic-Version": {"2023-06-01"}}, []byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			err = engine.Execute(ctx, parsed.Request, kernel.Credential{Secret: "secret"}, httptest.NewRecorder())
			if (err == nil) != (tc.want == "ok") {
				t.Errorf("execute error = %v, want status %s", err, tc.want)
			}
			event := <-engine.Events
			if event.Status != tc.want {
				t.Errorf("recorded %q, want %q", event.Status, tc.want)
			}
			if tc.want == "ok" && (event.OutputTokens == nil || *event.OutputTokens != 2) {
				t.Errorf("usage was lost: %+v", event.OutputTokens)
			}
		})
	}
}

func departureKernel(t *testing.T, composed kernel.ComposedAdapter) *kernel.Kernel {
	t.Helper()
	snapshot, err := kernel.BuildSnapshot(kernel.SnapshotInput{
		PublicModels: []kernel.PublicModel{{Name: "junior", TargetRef: "physical"}},
		Nodes:        []kernel.ModelNode{{ID: "physical", Kind: kernel.ModelPhysical, Strategy: kernel.StrategyFallback, Members: []kernel.MemberRef{{Kind: kernel.MemberRoute, ID: "route", Fidelity: kernel.FidelityExact}}}},
		Routes: []kernel.Route{{
			ID: "route", Enabled: true, Protocol: kernel.ProtocolOpenAIChat, CredentialPresentation: kernel.CredentialPresentation{Header: "Authorization", Prefix: "Bearer "}, BaseURL: "https://provider.test/v1", ExternalModel: "upstream",
			OperationBindings: map[normalize.Operation]kernel.RouteOperationBinding{normalize.OperationChatGenerate: {ContractVersion: 1, AdapterIDs: []string{"openai-chat"}}},
		}},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := kernel.New(snapshot, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)
	engine.Adapters["openai-chat"] = composed
	return engine
}
