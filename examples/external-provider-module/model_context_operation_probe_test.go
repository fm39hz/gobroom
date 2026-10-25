package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/daemon"
	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestIndependentModuleModelContextOperationProbe(t *testing.T) {
	runModelContextOperationProbe(t, "")
}

func TestInstalledCLIModelContextOperationProbe(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runModelContextOperationProbe(t, cli)
}

const modelContextInspect = "native.inspect"
const modelContextOperationModuleID = "example.model-context-operation"

type modelContextOperationModule struct{}

func (modelContextOperationModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: modelContextOperationModuleID, Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

func (modelContextOperationModule) Register(runtime *provider.RuntimeRegistry) error {
	if err := registerModelExecutionPrimitives(runtime); err != nil {
		return err
	}
	input := provider.Ref{Kind: provider.SchemaKind, ID: modelContextInspect + ".input", ContractVersion: 1}
	result := provider.Ref{Kind: provider.SchemaKind, ID: modelContextInspect + ".result", ContractVersion: 1}
	if err := runtime.RegisterSchemaDocument(input, json.RawMessage(`{"type":"object","properties":{"question":{"type":"string","minLength":1,"maxLength":128}},"required":["question"],"additionalProperties":false}`)); err != nil {
		return err
	}
	if err := runtime.RegisterSchemaDocument(result, json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","minLength":1,"maxLength":4096}},"required":["text"],"additionalProperties":false}`)); err != nil {
		return err
	}
	task := provider.Ref{Kind: "operation", ID: modelContextInspect, ContractVersion: 1}
	if err := runtime.Primitives.Operations.Register(provider.OperationDefinition{
		Ref: task, DisplayName: "Inspect native model", Description: "Inspect one account-scoped native model with a bounded raw payload.",
		InputSchemaRef: input, ResultSchemaRef: &result,
		ResourceBounds: provider.ResourceBounds{MaxInputBytes: 4096, MaxOutputBytes: 4096, MaxBufferedBytes: 4096, DeadlineMillis: 5000},
		ReplaySafety:   provider.ReplayNever,
		InputPayload: func(request provider.OperationRequest) (json.RawMessage, error) {
			return request.OperationPayload, nil
		},
		CompileRequirements: func(provider.OperationRequest) ([]provider.FeatureRequirement, error) { return nil, nil },
		NewResultProjector: func(bounds provider.ResourceBounds) (provider.ResultProjector, error) {
			return &modelContextInspectResult{max: bounds.MaxBufferedBytes}, nil
		},
	}); err != nil {
		return err
	}
	if err := runtime.RegisterRequestCodec(modelContextInspectCodec{}); err != nil {
		return err
	}
	definition := modelExecutionDefinition()
	definition.ID = modelContextOperationModuleID
	definition.DisplayName = "Native model operation probe proof"
	delete(definition.Operations, provider.OperationChat)
	definition.Capabilities = provider.CapabilitySet{}
	definition.Operations[provider.Operation(modelContextInspect)] = provider.OperationBinding{
		TaskRef: &task, Protocol: "openai_chat", ProviderFormat: provider.FormatOpenAIChat,
		Endpoint:        provider.PrimitiveRef{Kind: provider.PrimitiveEndpoint, ID: "http-json", ContractVersion: 1},
		EndpointOptions: provider.EndpointOptions{Path: "/native/inspect"},
		Transport:       provider.PrimitiveRef{Kind: provider.PrimitiveTransport, ID: "http", ContractVersion: 1},
		RequestCodec:    provider.PrimitiveRef{Kind: provider.PrimitiveRequestCodec, ID: modelContextOperationModuleID, ContractVersion: 1},
		ResponseDecoder: provider.PrimitiveRef{Kind: provider.PrimitiveResponseDecoder, ID: "openai-sse", ContractVersion: 1},
		ErrorClassifier: provider.PrimitiveRef{Kind: provider.PrimitiveErrorClassifier, ID: "http-json", ContractVersion: 1},
	}
	return runtime.Primitives.RegisterDefinition(definition)
}

// This task's real result projection consumes canonical text events. Connection
// probes capture bounded response metadata instead; they do not run a serving
// result pipeline or manufacture artifact or usage facts.
type modelContextInspectResult struct {
	max  int64
	text string
}

func (p *modelContextInspectResult) ConsumeEvent(raw json.RawMessage) error {
	var event struct {
		Kind    string `json:"kind"`
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &event); err != nil {
		return err
	}
	if event.Kind == string(provider.EventTextDelta) {
		if int64(len(p.text))+int64(len(event.Content.Text)) > p.max {
			return errors.New("native inspect result exceeds bounds")
		}
		p.text += event.Content.Text
	}
	return nil
}

func (p *modelContextInspectResult) Finalize() (json.RawMessage, error) {
	if p.text == "" {
		return nil, errors.New("native inspect result is missing")
	}
	return json.Marshal(struct {
		Text string `json:"text"`
	}{p.text})
}

type modelContextInspectPayload struct {
	Question string `json:"question"`
}

type modelContextInspectWire struct {
	Model        string                     `json:"model"`
	Payload      modelContextInspectPayload `json:"payload"`
	NativeConfig modelExecutionNative       `json:"native_config"`
}

type modelContextInspectCodec struct{}

func (modelContextInspectCodec) ID() string { return modelContextOperationModuleID }

func (modelContextInspectCodec) DescribeCompatibility(input provider.CompatibilityContext) []provider.FacetMapping {
	disposition := provider.FacetTranslated
	if _, err := modelExecutionConfig(input.Route); err != nil {
		disposition = provider.FacetUnsupported
	}
	var mappings []provider.FacetMapping
	for _, facet := range provider.RequiredRequestFacets(input.Request) {
		mappings = append(mappings, provider.FacetMapping{Facet: facet, Paths: []string{"operationPayload"}, Disposition: disposition})
	}
	return mappings
}

func (modelContextInspectCodec) Prepare(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential) (provider.UpstreamRequest, error) {
	config, err := modelExecutionConfig(route)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	if string(request.Operation) != modelContextInspect || request.OperationContractVersion != 1 || request.Model != route.ExternalModel || request.Stream || len(request.Artifacts) != 0 || len(request.ArtifactFacts) != 0 {
		return provider.UpstreamRequest{}, errors.New("native inspect requires its exact normalized operation")
	}
	var payload modelContextInspectPayload
	decoder := json.NewDecoder(bytes.NewReader(request.OperationPayload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || payload.Question == "" || len(payload.Question) > 128 {
		return provider.UpstreamRequest{}, errors.New("native inspect payload is invalid")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return provider.UpstreamRequest{}, errors.New("native inspect payload is invalid")
	}
	body, err := json.Marshal(modelContextInspectWire{Model: route.ExternalModel, Payload: payload, NativeConfig: config})
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	// The encoded request owns its native config. A hostile codec mutation of
	// its received buffer must not poison the next explicit probe.
	for i := range route.ExecutionData {
		if len(route.ExecutionData[i].Value) > 0 {
			route.ExecutionData[i].Value[0] = '!'
		}
	}
	return provider.PrepareBytesRequest(ctx, http.MethodPost, "/native/inspect", http.Header{"Content-Type": {"application/json"}}, body, credential, provider.CredentialAuthorization(route.CredentialPresentation), false)
}

func runModelContextOperationProbe(t *testing.T, cli string) {
	t.Helper()
	configs := map[string]modelExecutionNative{
		"operation-account-a":        {Marker: "private-operation-native-a-7529", Revision: 1},
		"operation-account-b":        {Marker: "private-operation-native-b-7529", Revision: 2},
		"operation-account-replaced": {Marker: "private-operation-native-replaced-7529", Revision: 3},
	}
	const privateOutput = "private-operation-response-7529"
	const privateError = "private-operation-upstream-error-7529"
	var discoveries, dispatches atomic.Int32
	var reject atomic.Bool
	var expectedAccount atomic.Value
	expectedAccount.Store("")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		want, ok := configs[account]
		if !ok || r.Header.Get("Authorization") != "Bearer "+account {
			t.Error("native operation received wrong account authorization")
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
				return
			}
			_ = json.NewEncoder(w).Encode(modelExecutionCatalog{Data: []modelExecutionCatalogItem{{ID: "native-chat", NativeConfig: raw}}})
		case r.Method == http.MethodPost && (r.URL.Path == "/v1/native/inspect" || r.URL.Path == "/changed/native/inspect"):
			dispatches.Add(1)
			var wire modelContextInspectWire
			decoder := json.NewDecoder(io.LimitReader(r.Body, 4097))
			decoder.DisallowUnknownFields()
			var trailing any
			if err := decoder.Decode(&wire); err != nil || decoder.Decode(&trailing) != io.EOF || account != expectedAccount.Load().(string) || wire.Model != "native-chat" || wire.Payload.Question != "inspect fixture" || wire.NativeConfig != want || r.Header.Get("Content-Type") != "application/json" {
				t.Error("native operation exact model/payload/account config mismatch")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if reject.Load() {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": privateError, "type": "invalid_request_error"}})
				return
			}
			// Ordinary shared JSON response handling remains available. Probe
			// summaries must omit this output and must not record its usage.
			_, _ = io.WriteString(w, `{"id":"inspect-proof","object":"chat.completion","model":"native-chat","choices":[{"index":0,"message":{"role":"assistant","content":"`+privateOutput+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`)
		default:
			t.Errorf("unexpected native operation endpoint: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	host := newPortabilityHost(t, modelContextOperationModule{})
	assertPrivate := func(raw []byte) {
		t.Helper()
		for _, config := range configs {
			if bytes.Contains(raw, []byte(config.Marker)) {
				t.Fatal("native config leaked through probe controls")
			}
		}
		for _, marker := range []string{privateOutput, privateError, "inspect fixture"} {
			if bytes.Contains(raw, []byte(marker)) {
				t.Fatal("private operation input/output/error leaked through probe controls")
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
	node := readID(portabilityOK(t, host.config.IPCPath, "providers.create", map[string]any{"name": "Native operation", "prefix": "native-operation", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": modelContextOperationModuleID}))
	connections := make([]string, 0, 2)
	accounts := map[string]string{}
	refresh := func(connection string) {
		t.Helper()
		before := discoveries.Load()
		var raw []byte
		if cli == "" {
			raw = portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": node, "connectionID": connection, "entitlementsOnly": true})
		} else {
			raw = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "refresh-models", "--node-id", node, "--connection-id", connection, "--entitlements-only")
		}
		assertPrivate(raw)
		if discoveries.Load() != before+1 {
			t.Fatal("explicit refresh did not fetch exactly one catalog")
		}
	}
	for _, account := range []string{"operation-account-a", "operation-account-b"} {
		connection := readID(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{"providerNodeID": node, "name": account, "credentialType": "api_key", "secret": account}))
		connections = append(connections, connection)
		accounts[connection] = account
		refresh(connection)
	}
	// Entitlements-only import must leave the entire public serving graph
	// empty. The explicit probe cannot borrow context from inventory/routes.
	for _, method := range []string{"models.list", "discovered_models.list", "physical_models.list", "combo_models.list"} {
		var rows []json.RawMessage
		if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, method, nil), &rows); err != nil || len(rows) != 0 {
			t.Fatalf("entitlements-only import populated %s", method)
		}
	}
	state := func() map[string]any {
		t.Helper()
		result := map[string]any{}
		for _, method := range []string{"health.list", "quota.list", "usage.list", "models.list", "discovered_models.list", "physical_models.list", "combo_models.list", "config.export"} {
			raw := portabilityOK(t, host.config.IPCPath, method, nil)
			assertPrivate(raw)
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatal(err)
			}
			result[method] = value
		}
		return result
	}
	probe := func(connection string, payload json.RawMessage, success bool, count int32) {
		t.Helper()
		expectedAccount.Store(accounts[connection])
		before, catalogs := dispatches.Load(), discoveries.Load()
		beforeState := state()
		var raw []byte
		var ok bool
		if cli == "" {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			response, callErr := daemon.CallIPC(ctx, host.config.IPCPath, daemon.IPCRequest{Method: "connections.test_operation", Params: map[string]any{"connectionID": connection, "operationID": modelContextInspect, "modelID": "native-chat", "payload": payload}})
			if callErr != nil {
				assertPrivate([]byte(callErr.Error()))
				if response.Error == "" {
					t.Fatalf("operation IPC transport failed: %v", callErr)
				}
			}
			ok = response.OK
			var err error
			raw, err = json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			assertPrivate(raw)
			if response.OK {
				raw, err = json.Marshal(response.Result)
				if err != nil {
					t.Fatal(err)
				}
			}
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, cli, "--ipc", host.config.IPCPath, "--json", "connections", "test-operation", "--connection-id", connection, "--operation", modelContextInspect, "--model-id", "native-chat", "--payload-file", "-")
			cmd.Stdin = bytes.NewReader(payload)
			var err error
			raw, err = cmd.CombinedOutput()
			ok = err == nil
			if ctx.Err() != nil {
				t.Fatal("installed operation probe timed out")
			}
		}
		assertPrivate(raw)
		if ok != success {
			t.Fatalf("operation probe success=%v, want %v: %s", ok, success, raw)
		}
		if success {
			var summary struct {
				ConnectionID      string `json:"connectionId"`
				Operation         string `json:"operation"`
				Task              string `json:"task"`
				ModelID           string `json:"modelId"`
				HTTPStatus        int    `json:"httpStatus"`
				ResponseBytes     int    `json:"responseBytes"`
				ResponseJSON      bool   `json:"responseJSON"`
				ResponseTruncated bool   `json:"responseTruncated"`
			}
			if err := json.Unmarshal(raw, &summary); err != nil || summary.ConnectionID != connection || summary.Operation != modelContextInspect || summary.Task != modelContextInspect || summary.ModelID != "native-chat" || summary.HTTPStatus != 200 || summary.ResponseBytes == 0 || !summary.ResponseJSON || summary.ResponseTruncated {
				t.Fatalf("invalid operation summary: %s", raw)
			}
		}
		if dispatches.Load() != before+count {
			t.Fatalf("operation probe dispatched %d times, want %d", dispatches.Load()-before, count)
		}
		if discoveries.Load() != catalogs {
			t.Fatal("operation probe implicitly fetched model catalog")
		}
		if !reflect.DeepEqual(beforeState, state()) {
			t.Fatal("operation probe mutated accounting/catalog/config state")
		}
		assertPrivate(portabilityOK(t, host.config.IPCPath, "logs.list", nil))
		if err := filepath.WalkDir(host.config.ArtifactStoreDir, func(_ string, entry fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				t.Error("JSON-only probe retained an artifact file")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	payload := json.RawMessage(`{"question":"inspect fixture"}`)
	// Finite schema negatives happen before codec preparation/upstream effects.
	for _, invalid := range []json.RawMessage{json.RawMessage(`{}`), json.RawMessage(`{"question":7}`), json.RawMessage(`{"question":"inspect fixture","extra":true}`)} {
		probe(connections[0], invalid, false, 0)
	}
	for turn := range 2 {
		if turn > 0 {
			host.restart(t)
		}
		for _, connection := range connections {
			probe(connection, payload, true, 1)
			probe(connection, payload, true, 1)
		}
	}
	reject.Store(true)
	probe(connections[1], payload, false, 1)
	reject.Store(false)
	portabilityOK(t, host.config.IPCPath, "connections.update", map[string]any{"id": connections[0], "secret": "operation-account-replaced"})
	accounts[connections[0]] = "operation-account-replaced"
	probe(connections[0], payload, false, 0)
	probe(connections[1], payload, true, 1)
	refresh(connections[0])
	probe(connections[0], payload, true, 1)
	// Endpoint scope changes exercise stale context through the public API;
	// same-ref manifest/schema invalidation retains its existing core proof.
	portabilityOK(t, host.config.IPCPath, "providers.update", map[string]any{"id": node, "baseUrl": upstream.URL + "/changed"})
	probe(connections[0], payload, false, 0)
	probe(connections[1], payload, false, 0)
	refresh(connections[0])
	probe(connections[0], payload, true, 1)
	probe(connections[1], payload, false, 0)
	refresh(connections[1])
	probe(connections[1], payload, true, 1)
}
