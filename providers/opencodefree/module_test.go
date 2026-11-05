package opencodefree

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestOpenCodeNoAuthSetupAndModelImport(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistryWithModules(Module{})
	if err != nil {
		t.Fatal(err)
	}
	def, ok := runtime.Primitives.Definition(provider.ProviderDefinitionRef("opencode", 1))
	if !ok || def.DefaultCredentialType != "none" {
		t.Fatal("missing no-auth provider definition")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zen/v1/models" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"glm-5.3-flash-free","capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["low","high","max"]}},"modalities":{"input":["text","image/png"],"output":["text"]},"limit":{"context":200000,"output":32000}},{"id":"paid-model"},{"id":"big-pickle"}]}`)
	}))
	defer server.Close()
	source, err := newModelsSource()
	if err != nil {
		t.Fatal(err)
	}
	models, err := source.List(t.Context(), provider.ModelSourceInput{URL: server.URL + "/zen/v1/models"})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "glm-5.3-flash-free" || models[1].ID != "big-pickle" {
		t.Fatalf("unexpected free inventory: %#v", models)
	}
	if models[0].Profile["tools.function"].State != provider.SupportNative || models[0].Limits.MaxTotalTokens != 200000 || models[0].Limits.MaxOutputTokens != 32000 {
		t.Fatal("advertised route capabilities/limits discarded")
	}
	if len(models[1].Profile) != 0 || models[1].Limits.MaxTotalTokens != 0 {
		t.Fatal("unknown route facts fabricated")
	}
	if models[0].Profile["reasoning"].State != provider.SupportNative || models[0].Profile["input.image"].State != provider.SupportNative {
		t.Fatal("advertised reasoning/image evidence discarded")
	}
}

func TestOpenCodeNeverExposesSyntheticToolExecution(t *testing.T) {
	_, base := provider.NewChatCodecs()
	decoder := profileDecoder{base: base}
	if containsRaw(decoder.PossibleEvents()) {
		t.Fatal("profile decoder advertises unsafe raw passthrough")
	}
	response := provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_bad\",\"function\":{\"name\":\"shell\",\"arguments\":\"{}\"}}]}}]}\n\ndata: [DONE]\n\n"))}
	err := decoder.Decode(t.Context(), response, func(e provider.ResponseEvent) error {
		if e.Kind == provider.EventToolCallDelta {
			t.Fatal("synthetic tool escaped to harness")
		}
		return nil
	}, provider.StreamHooks{})
	if err == nil {
		t.Fatal("synthetic tool counted as success")
	}
}

func containsRaw(events []provider.ResponseEventKind) bool {
	for _, e := range events {
		if e == provider.EventRawFrame {
			return true
		}
	}
	return false
}

func TestOpenCodeGuardRejectsFragmentedSyntheticToolName(t *testing.T) {
	_, base := provider.NewChatCodecs()
	decoder := profileDecoder{base: base}
	wire := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_bad\",\"function\":{\"name\":\"s\"}}]}}]}\n\ndata: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"name\":\"hell\",\"arguments\":\"{}\"}}]}}]}\n\ndata: [DONE]\n\n"
	response := provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}
	var calls int
	err := decoder.Decode(t.Context(), response, func(e provider.ResponseEvent) error {
		if e.Kind == provider.EventToolCallDelta {
			calls++
		}
		return nil
	}, provider.StreamHooks{})
	if err == nil || calls != 0 {
		t.Fatalf("fragmented synthetic name escaped guard: calls=%d err=%v", calls, err)
	}
}

func TestOpenCodeOwnedNetworkAcceptsStockHTTPClient(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistryWithModules(Module{})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	_, compiled, err := catalog.Bind(networkRef, []byte(`{"mode":"direct"}`))
	if err != nil {
		t.Fatal(err)
	}
	plan := compiled.(provider.NetworkPlan)
	owned, err := plan.Build(http.DefaultTransport)
	if err != nil {
		cloned, cloneErr := provider.CloneNetworkHTTPTransport(http.DefaultTransport)
		if cloneErr == nil && cloned.TLSClientConfig != nil {
			t.Logf("stock cloned TLS: ALPN=%v min=%d max=%d cipherCount=%d", cloned.TLSClientConfig.NextProtos, cloned.TLSClientConfig.MinVersion, cloned.TLSClientConfig.MaxVersion, len(cloned.TLSClientConfig.CipherSuites))
		}
		t.Fatalf("stock daemon HTTP base rejected: %v", err)
	}
	defer owned.CloseIdleConnections()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "owned") }))
	defer server.Close()
	response, err := (&http.Client{Transport: owned}).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != "owned" {
		t.Fatalf("body=%q err=%v", data, err)
	}
}
