package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
)

// brokenFlushWriter accepts bytes into its buffer but cannot send the frame
// that ends the answer.
type brokenFlushWriter struct{ *httptest.ResponseRecorder }

func (w brokenFlushWriter) FlushError() error {
	if strings.Contains(w.Body.String(), "[DONE]") || strings.Contains(w.Body.String(), "message_stop") {
		return errors.New("connection reset")
	}
	return nil
}

func TestUnsentTerminalFrameIsNotASuccess(t *testing.T) {
	wire := "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	for path, body := range map[string]string{
		"/v1/chat/completions": `{"model":"junior","stream":true,"messages":[{"role":"user","content":"hello"}]}`,
		"/v1/messages":         `{"model":"junior","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"hello"}]}`,
	} {
		t.Run(path, func(t *testing.T) {
			composed := NewAdapter().(kernel.ComposedAdapter)
			composed.Transport = kernel.HTTPTransport{Client: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire)), Request: request}, nil
			})}}
			engine := departureKernel(t, composed)
			parsed, err := normalize.JSON(path, http.Header{"Anthropic-Version": {"2023-06-01"}}, []byte(body))
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.Execute(context.Background(), parsed.Request, kernel.Credential{Secret: "secret"}, brokenFlushWriter{httptest.NewRecorder()}); err == nil {
				t.Error("an unsent terminal frame was reported as delivered")
			}
			if event := <-engine.Events; event.Status == "ok" {
				t.Errorf("recorded %q", event.Status)
			}
		})
	}
}
