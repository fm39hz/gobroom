package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/operations"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

func TestModelsOnlyExposePublishedReferences(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertComboModel(store.ComboModel{Name: "tech-lead", Discoverable: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(s)

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 || body.Data[0]["id"] != "tech-lead" {
		t.Fatalf("unexpected /models: %#v", body.Data)
	}

	payload, _ := json.Marshal(map[string]string{"model": "deepseek-v4-flash"})
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload))
	rec = httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("hidden model status=%d", rec.Code)
	}

	payload, _ = json.Marshal(map[string]string{"model": "tech-lead"})
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload))
	rec = httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("published model status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestDataPlaneAccessLogRecordsSafeRequestSummaryAndPreservesStreaming(t *testing.T) {
	state, err := store.Open(t.TempDir() + "/access-logs.db")
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	server := NewServerWithRuntimeBindings(state, nil)
	server.SetDataPlaneToken("authorization-secret")
	var records []AccessLogRecord
	server.SetAccessLogger(func(record AccessLogRecord) { records = append(records, record) })
	server.SetExecutor(func(_ context.Context, _ normalize.Request, writer http.ResponseWriter) error {
		writer.WriteHeader(http.StatusAccepted)
		if _, err := writer.Write([]byte("partial")); err != nil {
			return err
		}
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		} else {
			t.Fatal("access middleware broke the streaming Flush contract")
		}
		_, err := writer.Write([]byte("-done"))
		return err
	})

	body := `{"model":"junior-test","stream":true,"messages":[{"role":"user","content":"body-secret"}],"credential_marker":"must-not-be-logged"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions?token=query-secret", bytes.NewBufferString(body))
	request.Header.Set("Authorization", "Bearer authorization-secret")
	request.Header.Set("X-Request-ID", "trace-test-123")
	response := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(response, request)

	if response.Code != http.StatusAccepted || response.Body.String() != "partial-done" || response.Header().Get("X-Request-ID") != "trace-test-123" {
		t.Fatalf("stream response status=%d body=%q requestID=%q", response.Code, response.Body.String(), response.Header().Get("X-Request-ID"))
	}
	if len(records) != 1 {
		t.Fatalf("access log records=%#v", records)
	}
	got := records[0]
	if got.RequestID != "trace-test-123" || got.Method != http.MethodPost || got.Path != "/v1/chat/completions" || got.Status != http.StatusAccepted || got.Bytes != int64(len("partial-done")) || got.Model != "junior-test" || got.Operation != normalize.OperationChatGenerate {
		t.Fatalf("access record=%#v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"body-secret", "must-not-be-logged", "authorization-secret", "query-secret"} {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Fatalf("access record contains sensitive request data %q: %s", secret, encoded)
		}
	}
}

func TestClientDisconnectCancelsDataPlaneExecution(t *testing.T) {
	state, err := store.Open(t.TempDir() + "/disconnect.db")
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	const concurrentRequests = 8
	transform := &disconnectResponseTransform{entered: make(chan struct{}, concurrentRequests), cancelled: make(chan error, concurrentRequests)}
	binding := kernel.TransformBinding{ID: "daemon.disconnect-response", TransformRef: transform.Definition().Ref, Enabled: true, Scope: kernel.TransformScope{Kind: kernel.TransformScopeDaemon}}
	snapshot, err := kernel.BuildSnapshot(kernel.SnapshotInput{
		PublicModels: []kernel.PublicModel{{Name: "disconnect-test", TargetRef: "role"}},
		Nodes:        []kernel.ModelNode{{ID: "role", Kind: kernel.ModelCombo, Strategy: kernel.StrategyFallback, Members: []kernel.MemberRef{{Kind: kernel.MemberRoute, ID: "route-a"}, {Kind: kernel.MemberRoute, ID: "route-b"}}}},
		Routes: []kernel.Route{
			disconnectRoute("route-a"),
			disconnectRoute("route-b"),
		},
		TransformBindings: []kernel.TransformBinding{binding},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	gate := &disconnectRecordingGate{
		outcomes: make(chan kernel.ClassifiedOutcome, concurrentRequests),
		usage:    make(chan kernel.UsageEvent, concurrentRequests),
	}
	engine, err := kernel.New(snapshot, gate, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := engine.ResponseTransforms.Register(transform); err != nil {
		t.Fatal(err)
	}
	attempts := make(chan string, concurrentRequests*2)
	completed := make(chan struct{}, concurrentRequests)
	engine.Adapters["disconnect-stream"] = disconnectStreamAdapter{attempts: attempts, completed: completed}
	server := NewServerWithRuntimeBindings(state, nil)
	executionResult := make(chan error, concurrentRequests)
	server.SetExecutor(func(ctx context.Context, request normalize.Request, writer http.ResponseWriter) error {
		err := engine.Execute(ctx, request, kernel.Credential{}, writer)
		executionResult <- err
		return err
	})
	httpServer := httptest.NewServer(server.HandlerWithOptions(HandlerOptions{DataPlane: true}))
	defer httpServer.Close()

	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: concurrentRequests}}
	defer client.CloseIdleConnections()
	type responseResult struct {
		response *http.Response
		err      error
	}
	responses := make(chan responseResult, concurrentRequests)
	for range concurrentRequests {
		go func() {
			requestBody := bytes.NewBufferString(`{"model":"disconnect-test","stream":true,"messages":[{"role":"user","content":"hello"}]}`)
			request, err := http.NewRequest(http.MethodPost, httpServer.URL+"/v1/chat/completions", requestBody)
			if err != nil {
				responses <- responseResult{err: err}
				return
			}
			request.Header.Set("Content-Type", "application/json")
			response, err := client.Do(request)
			responses <- responseResult{response: response, err: err}
		}()
	}
	activeResponses := make([]*http.Response, 0, concurrentRequests)
	for range concurrentRequests {
		select {
		case result := <-responses:
			if result.err != nil {
				t.Fatal(result.err)
			}
			line, err := bufio.NewReader(result.response.Body).ReadString('\n')
			if err != nil || line != "started\n" {
				result.response.Body.Close()
				t.Fatalf("stream did not reach client before disconnect: line=%q err=%v", line, err)
			}
			activeResponses = append(activeResponses, result.response)
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent streams did not all reach their first committed chunk")
		}
	}
	for range concurrentRequests {
		select {
		case <-transform.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("not all response transforms started behind committed streams")
		}
	}
	for _, response := range activeResponses {
		if err := response.Body.Close(); err != nil {
			t.Fatalf("close client response: %v", err)
		}
	}
	for range concurrentRequests {
		select {
		case err := <-transform.cancelled:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("response transform context ended with %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("client disconnect did not cancel all in-flight response transforms")
		}
	}
	for range concurrentRequests {
		select {
		case err := <-executionResult:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("kernel execution ended with %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("kernel executions did not all return after client disconnect")
		}
	}
	for range concurrentRequests {
		if route := <-attempts; route != "route-a" {
			t.Fatalf("attempted route=%q, want route-a only", route)
		}
	}
	select {
	case route := <-attempts:
		t.Fatalf("kernel attempted fallback route %q after client cancellation", route)
	default:
	}
	select {
	case <-completed:
		t.Fatal("cancelled stream emitted successful usage completion")
	default:
	}
	select {
	case outcome := <-gate.outcomes:
		t.Fatalf("client disconnect emitted provider health outcome: %#v", outcome)
	default:
	}
	select {
	case usage := <-gate.usage:
		t.Fatalf("client disconnect emitted successful usage: %#v", usage)
	default:
	}
}

type disconnectRecordingGate struct {
	outcomes chan kernel.ClassifiedOutcome
	usage    chan kernel.UsageEvent
}

func (*disconnectRecordingGate) Usable(kernel.Route, time.Time) bool { return true }
func (g *disconnectRecordingGate) ObserveOutcome(_ kernel.Route, outcome kernel.ClassifiedOutcome) {
	g.outcomes <- outcome
}
func (g *disconnectRecordingGate) ObserveUsage(_ kernel.Route, usage kernel.UsageEvent) {
	g.usage <- usage
}

type flushErrorResponseRecorder struct {
	*httptest.ResponseRecorder
	err error
}

func (w flushErrorResponseRecorder) FlushError() error { return w.err }

func TestTrackingWriterPreservesFlushError(t *testing.T) {
	want := errors.New("client flush failed")
	fake := flushErrorResponseRecorder{ResponseRecorder: httptest.NewRecorder(), err: want}
	accessLogWriter := &accessLogResponseWriter{ResponseWriter: fake}
	writer := &trackingWriter{ResponseWriter: accessLogWriter}
	err := http.NewResponseController(writer).Flush()
	if !errors.Is(err, want) {
		t.Fatalf("Flush error=%v, want underlying error %v", err, want)
	}
	if accessLogWriter.status != http.StatusOK {
		t.Fatalf("access log status=%d after flush, want %d", accessLogWriter.status, http.StatusOK)
	}
}

type disconnectResponseTransform struct {
	entered   chan struct{}
	cancelled chan error
}

func (transform *disconnectResponseTransform) Definition() kernel.ResponseTransformDefinition {
	return kernel.ResponseTransformDefinition{
		Ref:                   extensions.Ref{Kind: kernel.ResponseTransformKind, ID: "fixture.disconnect-response", ContractVersion: 1},
		ImplementationVersion: "1", Label: "Disconnect response transform", Description: "Wait for cancellation at the HTTP boundary.",
		Effects: []kernel.ResponseTransformEffect{kernel.ResponseEffectText},
	}
}

func (transform *disconnectResponseTransform) ApplyResponse(ctx context.Context, event kernel.ResponseEvent, _ json.RawMessage) (kernel.ResponseEvent, error) {
	transform.entered <- struct{}{}
	<-ctx.Done()
	transform.cancelled <- ctx.Err()
	return event, ctx.Err()
}

type disconnectStreamAdapter struct {
	attempts  chan<- string
	completed chan<- struct{}
}

func (disconnectStreamAdapter) ID() string { return "disconnect-stream" }
func (disconnectStreamAdapter) PlanCompatibility(input kernel.CompatibilityContext) kernel.CompatibilityPlan {
	requestFacets := kernel.RequiredRequestFacets(input.Request)
	responseFacets := []string{kernel.FacetWireResponse}
	for _, event := range kernel.RequiredResponseEvents(input.Request) {
		responseFacets = append(responseFacets, kernel.ResponseEventFacet(event))
	}
	allFacets := append(append([]string(nil), requestFacets...), responseFacets...)
	mappings := make([]kernel.FacetMapping, 0, len(allFacets))
	for _, facet := range allFacets {
		mappings = append(mappings, kernel.FacetMapping{Facet: facet, Disposition: kernel.FacetPreserved})
	}
	return kernel.ComposeCompatibilityPlan([][]kernel.FacetMapping{mappings}, kernel.CompatibilityPolicy{RequiredFacets: allFacets})
}
func (disconnectStreamAdapter) Prepare(_ context.Context, _ kernel.NormalizedRequest, route kernel.Route, _ kernel.Credential) (kernel.UpstreamRequest, error) {
	return kernel.UpstreamRequest{Method: http.MethodPost, URL: route.ID}, nil
}
func (adapter disconnectStreamAdapter) Execute(_ context.Context, request kernel.UpstreamRequest) (kernel.UpstreamResponse, error) {
	adapter.attempts <- request.URL
	return kernel.UpstreamResponse{Status: http.StatusOK, Body: http.NoBody}, nil
}
func (disconnectStreamAdapter) ClassifyError(int, []byte) kernel.ErrorClass {
	return kernel.ErrorRetryable
}
func (adapter disconnectStreamAdapter) RenderResponse(ctx context.Context, _ kernel.UpstreamResponse, writer http.ResponseWriter, _ normalize.Format, hooks kernel.StreamHooks) error {
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	if _, err := writer.Write([]byte("started\n")); err != nil {
		return err
	}
	if flusher, ok := writer.(http.Flusher); ok {
		flusher.Flush()
	}
	event := kernel.ResponseEvent{At: time.Now(), Kind: kernel.EventTextDelta, Text: "done"}
	if hooks.TransformResponse != nil {
		transformed, err := hooks.TransformResponse(ctx, event)
		if err != nil {
			if hooks.OnError != nil {
				hooks.OnError(err)
			}
			return err
		}
		event = transformed
	}
	if _, err := writer.Write([]byte(event.Text)); err != nil {
		return err
	}
	if hooks.OnComplete != nil {
		hooks.OnComplete(kernel.UsageEvent{Status: "ok"})
	}
	adapter.completed <- struct{}{}
	return nil
}

func disconnectRoute(id string) kernel.Route {
	return kernel.Route{
		ID: id, Enabled: true, Protocol: kernel.ProtocolOpenAIChat,
		OperationBindings: map[normalize.Operation]kernel.RouteOperationBinding{
			normalize.OperationChatGenerate: {ContractVersion: 1, AdapterIDs: []string{"disconnect-stream"}},
		},
	}
}

func TestProviderPrefixCollisionIsRejected(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := NewServer(s)
	body := bytes.NewBufferString(`{"name":"First","prefix":"g4f","baseUrl":"https://example.test/v1","protocol":"openai_chat"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/providers", body)
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	body = bytes.NewBufferString(`{"name":"Second","prefix":"g4f","baseUrl":"https://example.test/v1","protocol":"openai_chat"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/providers", body)
	rec = httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("collision status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAnthropicProviderDefaultsToMessagesDefinition(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := NewServer(s)
	first := httptest.NewRequest(http.MethodPost, "/api/providers", bytes.NewBufferString(`{"name":"OpenAI","prefix":"openai","baseUrl":"https://api.openai.com/v1","protocol":"openai_chat"}`))
	firstRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(firstRec, first)
	if firstRec.Code != http.StatusCreated {
		t.Fatalf("OpenAI create status=%d body=%s", firstRec.Code, firstRec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/providers", bytes.NewBufferString(`{"name":"Anthropic","prefix":"anthropic","baseUrl":"https://api.anthropic.com/v1","protocol":"anthropic"}`))
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	items, err := s.ProviderNodes()
	definitions := map[string]string{}
	for _, item := range items {
		definitions[item.Prefix] = item.DefinitionID
	}
	if err != nil || len(items) != 2 || definitions["openai"] != "openai-compatible-chat" || definitions["anthropic"] != "anthropic-messages" {
		t.Fatalf("providers=%#v err=%v", items, err)
	}
}

func TestDataPlaneBearerTokenIsOptionalButEnforcedWhenConfigured(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := NewServer(s)
	server.SetDataPlaneToken("secret")
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated status=%d", rec.Code)
	}
}

func TestNamespacedOperationIngressRegistersWithoutServerRouteBranch(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/operation-ingress.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	server := NewServer(s)
	operationCatalog := extensions.NewCatalog()
	operationRegistry, err := operations.NewRegistry(operationCatalog)
	if err != nil {
		t.Fatal(err)
	}
	if err := operations.RegisterChatGenerate(operationCatalog, operationRegistry); err != nil {
		t.Fatal(err)
	}
	operationRef := extensions.Ref{Kind: "operation", ID: "audio.transcribe.v1", ContractVersion: 1}
	if err := operationRegistry.RegisterRawPayload(operationRef, "Transcribe audio", "Audio payload contract", json.RawMessage(`{"type":"object","properties":{"audio":{"type":"string","minLength":1}},"required":["audio"],"additionalProperties":false}`), operations.ReplayNever); err != nil {
		t.Fatal(err)
	}
	extensionSnapshot, err := operationCatalog.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	operationSnapshot, err := operationRegistry.Seal(extensionSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.SetOperationSnapshot(operationSnapshot); err != nil {
		t.Fatal(err)
	}
	codec := JSONOperationIngress{CodecID: "audio-transcription-v1", IngressContractVersion: 1, Operation: "audio.transcribe.v1", OperationContractVersion: 1, Endpoints: []IngressRoute{{Method: http.MethodPost, Path: "/v1/audio/transcriptions"}}}
	if err := server.RegisterOperationIngress(codec); err != nil {
		t.Fatal(err)
	}
	if err := server.RegisterOperationIngress(codec); err == nil {
		t.Fatal("duplicate operation path registration must fail")
	}
	var got normalize.Operation
	var gotVersion uint64
	var gotPayload json.RawMessage
	server.SetExecutor(func(_ context.Context, request normalize.Request, writer http.ResponseWriter) error {
		got = request.Operation
		gotVersion = request.OperationContractVersion
		gotPayload = request.OperationPayload
		_, err := writer.Write([]byte(`{"ok":true}`))
		return err
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewBufferString(`{"model":"asr-model","operationPayload":{"audio":"hello"}}`))
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || got != "audio.transcribe.v1" || gotVersion != 1 || string(gotPayload) != `{"audio":"hello"}` {
		t.Fatalf("status=%d operation=%q version=%d payload=%s response=%s", recorder.Code, got, gotVersion, gotPayload, recorder.Body.String())
	}
}

func TestOperationSchemaFailureUsesClientErrorBoundary(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/operation-validation.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	catalog := extensions.NewCatalog()
	registry, err := operations.NewRegistry(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if err := operations.RegisterChatGenerate(catalog, registry); err != nil {
		t.Fatal(err)
	}
	const operationID = "audio.transcribe.v1"
	if err := registry.RegisterRawPayload(extensions.Ref{Kind: "operation", ID: operationID, ContractVersion: 1}, "Transcribe audio", "Audio payload schema fixture.", json.RawMessage(`{"type":"object","properties":{"audio":{"type":"string","minLength":1}},"required":["audio"],"additionalProperties":false}`), operations.ReplayNever); err != nil {
		t.Fatal(err)
	}
	extensionSnapshot, err := catalog.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	operationSnapshot, err := registry.Seal(extensionSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(s)
	if err := server.SetOperationSnapshot(operationSnapshot); err != nil {
		t.Fatal(err)
	}
	if err := server.RegisterOperationIngress(JSONOperationIngress{CodecID: "audio-json", IngressContractVersion: 1, Operation: operationID, OperationContractVersion: 1, Endpoints: []IngressRoute{{Method: http.MethodPost, Path: "/v1/audio/transcriptions"}}}); err != nil {
		t.Fatal(err)
	}
	server.SetExecutor(func(ctx context.Context, request normalize.Request, writer http.ResponseWriter) error {
		if _, err := operationSnapshot.Prepare(request); err != nil {
			return err
		}
		_, err := writer.Write([]byte(`{"ok":true}`))
		return err
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", bytes.NewBufferString(`{"model":"asr","operationPayload":{"unexpected":"field"}}`))
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid operation payload status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestProviderDefinitionMetadataIsAvailableThroughGenericControlAPI(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/provider-catalog.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	registry, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := registry.DefinitionCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.BuildBindings(); err != nil {
		t.Fatal(err)
	}
	extensionCatalog, err := registry.ExtensionCatalog()
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(s)
	server.SetProviderDefinitionCatalog(metadata)
	server.SetExtensionCatalog(extensionCatalog)
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{ControlPlane: true}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/provider-definitions", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("catalog status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Definitions []provider.DefinitionMetadata `json:"definitions"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Definitions) == 0 {
		t.Fatal("provider definition metadata was not exposed")
	}
	for _, definition := range response.Definitions {
		if definition.ID == "openai-compatible-chat" && len(definition.AuthModes) == 1 && definition.AuthModes[0].ID == "static-secret" && len(definition.AuthModes[0].SetupSchema.Fields) == 1 {
			return
		}
	}
	t.Fatal("provider metadata endpoint omitted auth setup schema")
}

func TestExtensionCatalogEndpointExposesContractVersionsAndOptionsSchemas(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/extension-catalog.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	registry, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.BuildBindings(); err != nil {
		t.Fatal(err)
	}
	catalog, err := registry.ExtensionCatalog()
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(s)
	server.SetExtensionCatalog(catalog)
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{ControlPlane: true}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/extensions", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("extension catalog status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var got struct {
		Fingerprint string `json:"fingerprint"`
		Descriptors []struct {
			Ref struct {
				ContractVersion uint64 `json:"contractVersion"`
			} `json:"ref"`
			OptionsSchemaRef *struct {
				ID string `json:"id"`
			} `json:"optionsSchemaRef"`
		} `json:"descriptors"`
		Schemas []struct {
			Ref struct {
				ID string `json:"id"`
			} `json:"ref"`
		} `json:"schemas"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Fingerprint == "" || len(got.Descriptors) == 0 || len(got.Schemas) < 4 {
		t.Fatalf("extension catalog is incomplete: fingerprint=%q descriptors=%d schemas=%d", got.Fingerprint, len(got.Descriptors), len(got.Schemas))
	}
	for _, descriptor := range got.Descriptors {
		if descriptor.Ref.ContractVersion == 0 {
			t.Fatal("extension descriptor omitted its contract version")
		}
	}
}

func TestOpenAIChatVerticalSliceReachesUpstream(t *testing.T) {
	upstreamHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization=%q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		if body["model"] != "upstream-model" {
			t.Errorf("upstream model=%v", body["model"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-test","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("network listener unavailable in test environment: %v", err)
	}
	upstreamServer := &http.Server{Handler: upstreamHandler}
	go upstreamServer.Serve(listener)
	defer upstreamServer.Close()
	upstreamURL := "http://" + listener.Addr().String()

	s, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`
INSERT INTO provider_nodes(id,name,base_url,protocol,prefix,definition_id) VALUES('node-a','A',?,'openai_chat','a','openai-compatible-chat');
INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name) VALUES('route:a','node-a','custom','upstream-model','Model A');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('conn-a','node-a','primary','api_key','secret');
INSERT INTO model_connection_assignments(model_id,connection_id,source) VALUES('route:a','conn-a','user_assignment');
		INSERT INTO physical_models(id,name,discoverable,enabled) VALUES('phy_test_a','physical-a',0,1);
		INSERT INTO physical_model_sources(physical_name,position,route_id,fidelity) VALUES('physical-a',0,'route:a','exact');`, upstreamURL); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(store.ComboModel{Name: "public-a", Members: []store.ModelReference{{Kind: store.PhysicalReference, ID: "physical-a"}}, Strategy: store.StrategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Discoverable: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	registry, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := registry.BuildBindings()
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithRuntimeBindings(s, bindings)
	k, err := kernel.New(server.Control().Snapshot(), kernel.AlwaysOpenGate{}, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	binding := bindings[provider.RuntimeBindingKey(provider.ProviderDefinitionRef("openai-compatible-chat", 1), provider.OperationChat)]
	k.Adapters[binding.AdapterID] = binding.Adapter
	k.AcquireCredential = func(_ context.Context, route kernel.Route) (*kernel.CredentialLease, error) {
		credential, ok := s.ConnectionCredentialByID(route.CredentialID)
		if !ok {
			return nil, fmt.Errorf("credential missing")
		}
		return kernel.NewCredentialLease(kernel.CredentialLeaseScopeForRoute(route), kernel.Credential{ConnectionID: route.CredentialID, Type: route.CredentialType, Secret: credential.Secret}, time.Now().Add(time.Minute), nil, nil)
	}
	server.SetExecutor(func(ctx context.Context, request normalize.Request, writer http.ResponseWriter) error {
		return k.Execute(ctx, request, kernel.Credential{}, writer)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"public-a","stream":false,"messages":[{"role":"user","content":"hi"}]}`))
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || !bytes.Contains(recorder.Body.Bytes(), []byte(`"content":"ok"`)) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestAnthropicMessagesAPIKeyVerticalSliceReachesUpstream(t *testing.T) {
	upstreamHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("upstream path=%q", r.URL.Path)
		}
		if got := r.Header.Get("x-api-key"); got != "anthropic-secret" {
			t.Errorf("x-api-key=%q", got)
		}
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Errorf("anthropic-version=%q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		if body["model"] != "claude-sonnet" {
			t.Errorf("upstream model=%v", body["model"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_test","type":"message","role":"assistant","model":"claude-sonnet","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`))
	})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("network listener unavailable in test environment: %v", err)
	}
	upstreamServer := &http.Server{Handler: upstreamHandler}
	go upstreamServer.Serve(listener)
	defer upstreamServer.Close()
	upstreamURL := "http://" + listener.Addr().String() + "/v1"

	s, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`
INSERT INTO provider_nodes(id,name,base_url,protocol,prefix,definition_id) VALUES('node-anthropic','Anthropic',?,'anthropic','anthropic','anthropic-messages');
INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name) VALUES('route:anthropic','node-anthropic','custom','claude-sonnet','Claude Sonnet');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('conn-anthropic','node-anthropic','primary','api_key','anthropic-secret');
INSERT INTO model_connection_assignments(model_id,connection_id,source) VALUES('route:anthropic','conn-anthropic','user_assignment');
		INSERT INTO physical_models(id,name,discoverable,enabled) VALUES('phy_test_claude','claude-sonnet-physical',0,1);
INSERT INTO physical_model_sources(physical_name,position,route_id,fidelity) VALUES('claude-sonnet-physical',0,'route:anthropic','exact');`, upstreamURL); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(store.ComboModel{Name: "claude-sonnet-public", Members: []store.ModelReference{{Kind: store.PhysicalReference, ID: "claude-sonnet-physical"}}, Strategy: store.StrategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Discoverable: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	registry, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := registry.BuildBindings()
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithRuntimeBindings(s, bindings)
	k, err := kernel.New(server.Control().Snapshot(), kernel.AlwaysOpenGate{}, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	binding := bindings[provider.RuntimeBindingKey(provider.ProviderDefinitionRef("anthropic-messages", 1), provider.OperationMessages)]
	k.Adapters[binding.AdapterID] = binding.Adapter
	k.AcquireCredential = func(_ context.Context, route kernel.Route) (*kernel.CredentialLease, error) {
		credential, ok := s.ConnectionCredentialByID(route.CredentialID)
		if !ok {
			return nil, fmt.Errorf("credential missing")
		}
		return kernel.NewCredentialLease(kernel.CredentialLeaseScopeForRoute(route), kernel.Credential{ConnectionID: route.CredentialID, Type: route.CredentialType, Secret: credential.Secret}, time.Now().Add(time.Minute), nil, nil)
	}
	server.SetExecutor(func(ctx context.Context, request normalize.Request, writer http.ResponseWriter) error {
		return k.Execute(ctx, request, kernel.Credential{}, writer)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewBufferString(`{"model":"claude-sonnet-public","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("anthropic-version", "2023-06-01")
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(HandlerOptions{DataPlane: true}).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK || !bytes.Contains(recorder.Body.Bytes(), []byte(`"text":"ok"`)) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
