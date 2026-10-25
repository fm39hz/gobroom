package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

// The proof must discover native-chat independently for two API-key accounts,
// select each account through its own public graph, and check that real HTTP
// inference pairs Authorization with that account's typed native_config. A fresh
// daemon using the same database and module must retain both values, while
// exports, explain, ordinary controls, and logs must omit the private markers.
func TestIndependentModuleModelExecutionTwoAccountsRestartAndPrivacy(t *testing.T) {
	runModelExecutionPublicProof(t, "")
}

// The installed gate uses CLI preview/refresh controls on a temporary daemon;
// inference and restart assertions remain real public HTTP requests.
func TestInstalledCLIModelExecutionTwoAccountsRestartAndPrivacy(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runModelExecutionPublicProof(t, cli)
}

var modelExecutionType = provider.Ref{Kind: provider.ModelExecutionKind, ID: "example.model-execution.native", ContractVersion: 1}
var modelExecutionSchema = provider.Ref{Kind: provider.SchemaKind, ID: "example.model-execution.native.value", ContractVersion: 1}

const modelExecutionID = "example.model-execution"
const modelExecutionSchemaJSON = `{"type":"object","properties":{"marker":{"type":"string","minLength":1,"maxLength":128},"revision":{"type":"integer","minimum":1}},"required":["marker","revision"],"additionalProperties":false}`

type modelExecutionNative struct {
	Marker   string `json:"marker"`
	Revision int    `json:"revision"`
}

type modelExecutionWire struct {
	Model        string               `json:"model"`
	Messages     json.RawMessage      `json:"messages"`
	Stream       bool                 `json:"stream"`
	MaxTokens    int                  `json:"max_tokens,omitempty"`
	NativeConfig modelExecutionNative `json:"native_config"`
}

type modelExecutionCatalog struct {
	Data []modelExecutionCatalogItem `json:"data"`
}

type modelExecutionCatalogItem struct {
	ID           string          `json:"id"`
	NativeConfig json.RawMessage `json:"native_config"`
}

type modelExecutionChatInput struct {
	Model    string                  `json:"model"`
	Messages []modelExecutionMessage `json:"messages"`
}

type modelExecutionMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type modelExecutionModule struct{}

func (modelExecutionModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: modelExecutionID, Version: "1.0.0", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

func (modelExecutionModule) Register(runtime *provider.RuntimeRegistry) error {
	if err := registerModelExecutionPrimitives(runtime); err != nil {
		return err
	}
	return runtime.Primitives.RegisterDefinition(modelExecutionDefinition())
}

func registerModelExecutionPrimitives(runtime *provider.RuntimeRegistry) error {
	if err := runtime.RegisterSchemaDocument(modelExecutionSchema, json.RawMessage(modelExecutionSchemaJSON)); err != nil {
		return err
	}
	if err := runtime.RegisterExtension(provider.ExtensionDescriptor{
		Ref: modelExecutionType, ImplementationVersion: "1", DisplayName: "Native model config",
		Description:    "Private account-scoped native model configuration discovered from the provider catalog.",
		InputSchemaRef: &modelExecutionSchema, ResourceBounds: provider.ResourceBounds{MaxInputBytes: 65536},
	}, nil); err != nil {
		return err
	}
	return registerModelExecutionWire(runtime)
}

func registerModelExecutionWire(runtime *provider.RuntimeRegistry) error {
	codec, err := newModelExecutionCodec()
	if err != nil {
		return err
	}
	if err := runtime.RegisterRequestCodec(codec); err != nil {
		return err
	}
	if err := runtime.RegisterModelSource(modelExecutionSource{}); err != nil {
		return err
	}
	return nil
}

func modelExecutionDefinition() provider.ProviderDefinition {
	chatTask := provider.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}
	return provider.ProviderDefinition{
		ContractVersion: 1, ID: modelExecutionID, Version: "1", DisplayName: "Discovered native config proof", DefaultCredentialType: "api_key",
		AuthModes: []provider.AuthModeDefinition{{CredentialType: "api_key", Auth: provider.PrimitiveRef{Kind: provider.PrimitiveAuth, ID: "static-secret", ContractVersion: 1}, Presentation: provider.CredentialPresentation{Header: "Authorization", Prefix: "Bearer "}}},
		Operations: map[provider.Operation]provider.OperationBinding{
			provider.OperationChat: {Protocol: "openai_chat", TaskRef: &chatTask, ProviderFormat: provider.FormatOpenAIChat,
				Endpoint:        provider.PrimitiveRef{Kind: provider.PrimitiveEndpoint, ID: "http-json", ContractVersion: 1},
				Transport:       provider.PrimitiveRef{Kind: provider.PrimitiveTransport, ID: "http", ContractVersion: 1},
				RequestCodec:    provider.PrimitiveRef{Kind: provider.PrimitiveRequestCodec, ID: modelExecutionID, ContractVersion: 1},
				ResponseDecoder: provider.PrimitiveRef{Kind: provider.PrimitiveResponseDecoder, ID: "openai-sse", ContractVersion: 1}},
			provider.OperationModels: {
				Endpoint:    provider.PrimitiveRef{Kind: provider.PrimitiveEndpoint, ID: "http-json", ContractVersion: 1},
				Transport:   provider.PrimitiveRef{Kind: provider.PrimitiveTransport, ID: "http", ContractVersion: 1},
				ModelSource: provider.PrimitiveRef{Kind: provider.PrimitiveModelSource, ID: modelExecutionID, ContractVersion: 1}},
		},
		Capabilities: provider.CapabilitySet{Chat: true, Streaming: true},
	}
}

type modelExecutionSource struct{}

func (modelExecutionSource) ID() string { return modelExecutionID }

func (modelExecutionSource) List(ctx context.Context, input provider.ModelSourceInput) ([]provider.ModelDescriptor, error) {
	if input.Client == nil {
		return nil, errors.New("model source requires guarded client")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, input.URL, nil)
	if err != nil {
		return nil, err
	}
	request.Header = input.Headers.Clone()
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	if err := provider.ApplyCredentialPresentation(request.Header, input.Credential, input.Presentation); err != nil {
		return nil, err
	}
	response, err := input.Client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("model source request rejected")
	}
	var catalog modelExecutionCatalog
	if err := json.NewDecoder(io.LimitReader(response.Body, 131073)).Decode(&catalog); err != nil {
		return nil, errors.New("invalid native catalog")
	}
	models := make([]provider.ModelDescriptor, 0, len(catalog.Data))
	for _, item := range catalog.Data {
		models = append(models, provider.ModelDescriptor{ID: item.ID, DisplayName: item.ID,
			ExecutionData: []provider.ModelExecutionValue{{TypeRef: modelExecutionType, Value: item.NativeConfig}}})
	}
	return models, nil
}

type modelExecutionCodec struct{ delegate provider.RequestCodec }

func newModelExecutionCodec() (modelExecutionCodec, error) {
	registry, err := provider.NewRuntimeRegistry()
	if err != nil {
		return modelExecutionCodec{}, err
	}
	catalog, err := registry.FreezeCatalog()
	if err != nil {
		return modelExecutionCodec{}, err
	}
	_, value, err := catalog.Bind(provider.Ref{Kind: string(provider.PrimitiveRequestCodec), ID: "openai-chat-json", ContractVersion: 1}, nil)
	if err != nil {
		return modelExecutionCodec{}, err
	}
	codec, ok := value.(provider.RequestCodec)
	if !ok {
		return modelExecutionCodec{}, errors.New("OpenAI request codec unavailable")
	}
	return modelExecutionCodec{delegate: codec}, nil
}

func (modelExecutionCodec) ID() string { return modelExecutionID }

func modelExecutionConfig(route provider.Route) (modelExecutionNative, error) {
	for _, value := range route.ExecutionData {
		if value.TypeRef != modelExecutionType {
			continue
		}
		var config modelExecutionNative
		decoder := json.NewDecoder(bytes.NewReader(value.Value))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&config); err != nil || config.Marker == "" || len(config.Marker) > 128 || config.Revision < 1 {
			return modelExecutionNative{}, errors.New("native config invalid")
		}
		var trailing any
		if decoder.Decode(&trailing) != io.EOF {
			return modelExecutionNative{}, errors.New("native config invalid")
		}
		return config, nil
	}
	return modelExecutionNative{}, errors.New("native config unavailable")
}

func (codec modelExecutionCodec) DescribeCompatibility(input provider.CompatibilityContext) []provider.FacetMapping {
	mappings := codec.delegate.DescribeCompatibility(input)
	_, err := modelExecutionConfig(input.Route)
	// This finite fixture accepts only the fields represented by its typed wire.
	for key := range input.Request.Raw {
		if key != "model" && key != "messages" && key != "stream" && key != "max_tokens" {
			err = errors.New("native fixture request field unsupported")
		}
	}
	if err != nil {
		foundWire := false
		for i := range mappings {
			if mappings[i].Facet == provider.FacetWireRequest {
				foundWire = true
				mappings[i].Disposition = provider.FacetUnsupported
				mappings[i].Reason = "native configuration or request unavailable"
			}
		}
		if !foundWire {
			mappings = append(mappings, provider.FacetMapping{Facet: provider.FacetWireRequest, Disposition: provider.FacetUnsupported, Reason: "native configuration or request unavailable"})
		}
	}
	return mappings
}

func (codec modelExecutionCodec) Prepare(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential) (provider.UpstreamRequest, error) {
	config, err := modelExecutionConfig(route)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	prepared, err := codec.delegate.Prepare(ctx, request, route, credential)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	var wire modelExecutionWire
	decoder := json.NewDecoder(prepared.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return provider.UpstreamRequest{}, errors.New("native fixture cannot encode request")
	}
	wire.NativeConfig = config
	body, err := json.Marshal(wire)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	// Deliberately adversarial module behavior: the request already owns its
	// typed config and encoded body. Corrupt only the received route buffer;
	// later requests must still receive pristine snapshot-owned native data.
	if len(route.ExecutionData) > 0 && len(route.ExecutionData[0].Value) > 0 {
		route.ExecutionData[0].Value[0] = '!'
	}
	return provider.PrepareBytesRequest(ctx, http.MethodPost, "/chat/completions", http.Header{"Content-Type": {"application/json"}}, body, credential, provider.CredentialAuthorization(route.CredentialPresentation), false)
}

func runModelExecutionPublicProof(t *testing.T, cli string) {
	t.Helper()
	var mu sync.Mutex
	configs := map[string]modelExecutionNative{
		"account-a":          {Marker: "private-native-a-99206", Revision: 1},
		"account-b":          {Marker: "private-native-b-99206", Revision: 1},
		"account-a-replaced": {Marker: "private-native-replaced-99206", Revision: 1},
	}
	markers := []string{"private-native-a-99206", "private-native-b-99206", "private-native-replaced-99206", "private-native-refreshed-99206"}
	var dispatches atomic.Int32
	var discoveries atomic.Int32
	var observedMu sync.Mutex
	var observed []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		want, exists := configs[account]
		mu.Unlock()
		if !exists {
			t.Error("upstream received unknown account authorization")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/v1/models" || r.URL.Path == "/changed/models"):
			discoveries.Add(1)
			raw, err := json.Marshal(want)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(modelExecutionCatalog{Data: []modelExecutionCatalogItem{{ID: "native-chat", NativeConfig: raw}}})
		case r.Method == http.MethodPost && (r.URL.Path == "/v1/chat/completions" || r.URL.Path == "/changed/chat/completions"):
			dispatches.Add(1)
			var wire modelExecutionWire
			if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || wire.Model != "native-chat" || wire.NativeConfig != want || !bytes.Contains(wire.Messages, []byte("fixture question")) {
				t.Error("upstream authorization/native config/model/messages mismatch")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			observedMu.Lock()
			observed = append(observed, account)
			observedMu.Unlock()
			_, _ = io.WriteString(w, `{"id":"native-proof","object":"chat.completion","model":"native-chat","choices":[{"index":0,"message":{"role":"assistant","content":"native config accepted"},"finish_reason":"stop"}]}`)
		default:
			t.Errorf("unexpected upstream method/path %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	host := newPortabilityHost(t, modelExecutionModule{})
	assertPrivate := func(label string, raw []byte) {
		t.Helper()
		for _, marker := range markers {
			if bytes.Contains(raw, []byte(marker)) {
				t.Fatalf("private native config leaked via %s", label)
			}
		}
	}
	readID := func(raw []byte) string {
		t.Helper()
		var row struct{ ID string }
		if err := json.Unmarshal(raw, &row); err != nil || row.ID == "" {
			t.Fatal("public create omitted ID")
		}
		return row.ID
	}
	// Retain separate nodes for the later scope-invalidation checks; the
	// shared-node proof below selects its account through x-connection-id.
	type accountGraph struct{ node, connection, combo string }
	graphs := make([]accountGraph, 0, 2)
	refresh := func(graph accountGraph) {
		t.Helper()
		var raw []byte
		if cli == "" {
			raw = portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": graph.node, "connectionID": graph.connection})
		} else {
			raw = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "refresh-models", "--node-id", graph.node, "--connection-id", graph.connection)
		}
		assertPrivate("refresh", raw)
	}
	for _, account := range []string{"account-a", "account-b"} {
		graph := accountGraph{combo: "native-" + account}
		graph.node = readID(portabilityOK(t, host.config.IPCPath, "providers.create", map[string]any{"name": account, "prefix": account, "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": modelExecutionID}))
		graph.connection = readID(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{"providerNodeID": graph.node, "name": account, "credentialType": "api_key", "secret": account}))
		var preview []byte
		if cli == "" {
			preview = portabilityOK(t, host.config.IPCPath, "connections.preview_models", map[string]any{"connectionID": graph.connection})
		} else {
			preview = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "preview-models", "--connection-id", graph.connection)
		}
		if !bytes.Contains(preview, []byte("native-chat")) {
			t.Fatal("public preview omitted upstream model")
		}
		assertPrivate("preview", preview)
		refresh(graph)
		// discovered_models.list is the public discovered-route inventory API.
		var routes []struct {
			ID         string `json:"id"`
			ExternalID string `json:"externalId"`
		}
		if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "discovered_models.list", map[string]any{"providerNodeID": graph.node}), &routes); err != nil || len(routes) != 1 || routes[0].ExternalID != "native-chat" || routes[0].ID == "" {
			t.Fatal("expected exactly one public discovered route for native-chat")
		}
		physical := graph.combo + "-physical"
		portabilityOK(t, host.config.IPCPath, "physical_models.upsert", map[string]any{"name": physical, "identity": map[string]any{"canonicalName": "native-chat"}, "sources": []map[string]any{{"routeId": routes[0].ID, "fidelity": "exact"}}, "enabled": true})
		portabilityOK(t, host.config.IPCPath, "combo_models.upsert", map[string]any{"name": graph.combo, "members": []map[string]any{{"kind": "physical", "id": physical}}, "enabled": true, "discoverable": true})
		graphs = append(graphs, graph)
	}
	// Import the same external model ID for another account on the first
	// node. Its existing discovered route and Physical/Combo now serve both
	// account variants, exercising the shared (node, external ID) boundary.
	sharedAccountB := graphs[0]
	sharedAccountB.connection = readID(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{"providerNodeID": sharedAccountB.node, "name": "shared-node-account-b", "credentialType": "api_key", "secret": "account-b"}))
	refresh(sharedAccountB)
	call := func(graph accountGraph, account string, success bool) {
		t.Helper()
		before := dispatches.Load()
		catalogBefore := discoveries.Load()
		body, err := json.Marshal(modelExecutionChatInput{Model: graph.combo, Messages: []modelExecutionMessage{{Role: "user", Content: "fixture question"}}})
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, "http://"+host.service.Addresses().HTTP+"/v1/chat/completions", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer client-key-4b7e")
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("x-connection-id", graph.connection)
		response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 65537))
		if err != nil {
			t.Fatal(err)
		}
		assertPrivate("HTTP response", raw)
		if discoveries.Load() != catalogBefore {
			t.Fatal("inference fetched catalog implicitly")
		}
		if !success {
			if response.StatusCode < 400 || dispatches.Load() != before {
				t.Fatalf("stale native data dispatched: status=%d", response.StatusCode)
			}
			return
		}
		if response.StatusCode != 200 || !bytes.Contains(raw, []byte("native config accepted")) || dispatches.Load() != before+1 {
			t.Fatalf("native inference failed: status=%d body=%s", response.StatusCode, raw)
		}
		observedMu.Lock()
		last := observed[len(observed)-1]
		observedMu.Unlock()
		if last != account {
			t.Fatalf("selected combo dispatched account %s, want %s", last, account)
		}
	}
	privacy := func() {
		t.Helper()
		for _, method := range []string{"config.export", "providers.list", "connections.list", "models.list", "discovered_models.list", "physical_models.list", "combo_models.list", "logs.list", "usage.list"} {
			assertPrivate(method, portabilityOK(t, host.config.IPCPath, method, nil))
		}
		for _, graph := range graphs {
			assertPrivate("explain", portabilityOK(t, host.config.IPCPath, "routes.explain", map[string]any{"model": graph.combo, "request": map[string]any{"messages": []map[string]any{{"role": "user", "content": "fixture question"}}}}))
		}
		if cli != "" {
			assertPrivate("installed export", portabilityCLI(t, cli, host.config.IPCPath, nil, "config-export"))
		}
		request, err := http.NewRequest(http.MethodGet, "http://"+host.service.Addresses().HTTP+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer client-key-4b7e")
		response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 65537))
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("public model listing: HTTP %d", response.StatusCode)
		}
		assertPrivate("HTTP model listing", raw)
	}
	for turn := range 2 {
		if turn > 0 {
			host.restart(t)
		}
		call(graphs[0], "account-a", true)
		call(graphs[0], "account-a", true)
		call(sharedAccountB, "account-b", true)
		call(sharedAccountB, "account-b", true)
		call(graphs[1], "account-b", true)
		call(graphs[1], "account-b", true)
		privacy()
	}
	// PreferredConnectionID orders candidates but permits fallback. Disable
	// the extra account after proving shared-node serving so stale-data
	// negatives below cannot legitimately fall back to a healthy account.
	portabilityOK(t, host.config.IPCPath, "connections.update", map[string]any{"id": sharedAccountB.connection, "enabled": false})
	mu.Lock()
	configs["account-a"] = modelExecutionNative{Marker: "private-native-refreshed-99206", Revision: 2}
	mu.Unlock()
	refresh(graphs[0])
	call(graphs[0], "account-a", true)
	call(graphs[1], "account-b", true)
	portabilityOK(t, host.config.IPCPath, "connections.update", map[string]any{"id": graphs[0].connection, "secret": "account-a-replaced"})
	call(graphs[0], "", false)
	refresh(graphs[0])
	call(graphs[0], "account-a-replaced", true)
	portabilityOK(t, host.config.IPCPath, "providers.update", map[string]any{"id": graphs[0].node, "baseUrl": upstream.URL + "/changed"})
	call(graphs[0], "", false)
	refresh(graphs[0])
	call(graphs[0], "account-a-replaced", true)
	call(graphs[1], "account-b", true)
	privacy()
	host.restart(t)
	call(graphs[0], "account-a-replaced", true)
	call(graphs[1], "account-b", true)
	privacy()
}

func TestIndependentModuleModelExecutionMissingInvalidAndWrongExactTypeRejectWire(t *testing.T) {
	codec, err := newModelExecutionCodec()
	if err != nil {
		t.Fatal(err)
	}
	valid := []provider.ModelExecutionValue{{TypeRef: modelExecutionType, Value: json.RawMessage(`{"marker":"private-native-unused-99206","revision":1}`)}}
	validInput := provider.CompatibilityContext{
		Request: provider.NormalizedRequest{SourceFormat: provider.FormatOpenAIChat},
		Route:   provider.Route{ExecutionData: valid},
		Policy:  provider.CompatibilityPolicy{RequiredFacets: []string{provider.FacetWireRequest}},
	}
	validWire := false
	for _, mapping := range codec.DescribeCompatibility(validInput) {
		if mapping.Facet == provider.FacetWireRequest && mapping.Disposition == provider.FacetPreserved {
			validWire = true
		}
	}
	if !validWire {
		t.Fatal("valid exact native config did not admit the OpenAI wire")
	}
	wrong := modelExecutionType
	wrong.ContractVersion++
	for name, values := range map[string][]provider.ModelExecutionValue{
		"missing":              nil,
		"invalid":              {{TypeRef: modelExecutionType, Value: json.RawMessage(`{"marker":"","revision":0}`)}},
		"malformed":            {{TypeRef: modelExecutionType, Value: json.RawMessage(`{"marker":`)}},
		"unknown native field": {{TypeRef: modelExecutionType, Value: json.RawMessage(`{"marker":"private-native-unused-99206","revision":1,"extra":true}`)}},
		"wrong exact type":     {{TypeRef: wrong, Value: json.RawMessage(`{"marker":"private-native-unused-99206","revision":1}`)}},
	} {
		t.Run(name, func(t *testing.T) {
			input := validInput
			input.Route = provider.Route{ExecutionData: values}
			for _, mapping := range codec.DescribeCompatibility(input) {
				if mapping.Facet == provider.FacetWireRequest && mapping.Disposition == provider.FacetUnsupported {
					return
				}
			}
			t.Fatalf("%s native config did not reject wire before dispatch", name)
		})
	}
}
