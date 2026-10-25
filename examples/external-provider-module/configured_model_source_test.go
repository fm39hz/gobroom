package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestIndependentModuleConfiguredModelSource(t *testing.T) {
	runConfiguredModelSource(t, "")
}

func TestInstalledCLIConfiguredModelSource(t *testing.T) {
	cli := os.Getenv("GOBROOM_TEST_CLI")
	if cli == "" {
		t.Skip("dedicated installed gate requires GOBROOM_TEST_CLI")
	}
	runConfiguredModelSource(t, cli)
}

// Only the data schema and request codec come from the module. The manifest
// selects the builtin source and describes this catalog's different layout.
func runConfiguredModelSource(t *testing.T, cli string) {
	t.Helper()
	configs := map[string]modelExecutionNative{
		"configured-a": {Marker: "private-configured-a-48127", Revision: 3},
		"configured-b": {Marker: "private-configured-b-48127", Revision: 7},
	}
	var discoveries, dispatches atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		config, ok := configs[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		if !ok {
			t.Error("configured source used unexpected authorization")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			discoveries.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"catalog": map[string]any{"items": []map[string]any{{
				"key": "native-chat", "title": "Configured Native Chat", "native_config": config,
			}}}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			dispatches.Add(1)
			var wire modelExecutionWire
			if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || wire.Model != "native-chat" || wire.NativeConfig != config ||
				(!bytes.Contains(wire.Messages, []byte("fixture question")) && !(wire.MaxTokens == 1 && bytes.Contains(wire.Messages, []byte("Reply with OK.")))) {
				t.Error("configured source did not preserve selected account's native wire data")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"id":"configured-proof","object":"chat.completion","model":"native-chat","choices":[{"index":0,"message":{"role":"assistant","content":"native config accepted"},"finish_reason":"stop"}]}`)
		default:
			t.Errorf("unexpected configured upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	host := newPortabilityHost(t, modelExecutionPrimitivesModule{})
	if err := host.service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	host.config.ProviderManifestDir = filepath.Join(filepath.Dir(host.config.DBPath), "configured-manifests")
	if err := os.MkdirAll(host.config.ProviderManifestDir, 0700); err != nil {
		t.Fatal(err)
	}
	definition := modelExecutionDefinition()
	binding := definition.Operations[provider.OperationModels]
	displayPath := "/title"
	options, err := json.Marshal(provider.HTTPJSONModelSourceOptions{
		ItemsPath: "/catalog/items", IDPath: "/key", DisplayNamePath: &displayPath,
		ExecutionData: []provider.HTTPJSONModelExecutionBinding{{TypeRef: modelExecutionType, ValuePath: "/native_config"}},
		Completeness:  provider.HTTPJSONModelCompleteness{Mode: "single-page"}, MaxModels: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	binding.ModelSourceOptions = options
	definition.Operations[provider.OperationModels] = binding
	manifest, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host.config.ProviderManifestDir, "configured.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	host.restart(t)
	assertPrivate := func(label string, raw []byte) {
		t.Helper()
		for _, config := range configs {
			if bytes.Contains(raw, []byte(config.Marker)) {
				t.Fatalf("private configured data leaked through %s", label)
			}
		}
	}
	readID := func(raw []byte) string {
		t.Helper()
		var row struct{ ID string }
		if err := json.Unmarshal(raw, &row); err != nil || row.ID == "" {
			t.Fatal("configured public create omitted ID")
		}
		return row.ID
	}
	type graph struct{ node, connection, combo string }
	var graphs []graph
	probe := func(g graph) {
		t.Helper()
		before, catalogs := dispatches.Load(), discoveries.Load()
		raw := portabilityOK(t, host.config.IPCPath, "connections.test_inference", map[string]any{"connectionID": g.connection, "modelID": "native-chat"})
		assertPrivate("probe", raw)
		if dispatches.Load() != before+1 || discoveries.Load() != catalogs {
			t.Fatal("configured probe did not consume persisted native data without discovery")
		}
	}
	for _, account := range []string{"configured-a", "configured-b"} {
		g := graph{combo: account}
		g.node = readID(portabilityOK(t, host.config.IPCPath, "providers.create", map[string]any{"name": account, "prefix": account, "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": modelExecutionID}))
		g.connection = readID(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{"providerNodeID": g.node, "name": account, "credentialType": "api_key", "secret": account}))
		var preview []byte
		if cli == "" {
			preview = portabilityOK(t, host.config.IPCPath, "connections.preview_models", map[string]any{"connectionID": g.connection})
		} else {
			preview = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "preview-models", "--connection-id", g.connection)
		}
		assertPrivate("preview", preview)
		if !bytes.Contains(preview, []byte("native-chat")) || !bytes.Contains(preview, []byte("Configured Native Chat")) {
			t.Fatal("configured preview lost mapped ID or display name")
		}
		var imported []byte
		if cli == "" {
			imported = portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": g.node, "connectionID": g.connection, "entitlementsOnly": true})
		} else {
			imported = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "refresh-models", "--node-id", g.node, "--connection-id", g.connection, "--entitlements-only")
		}
		assertPrivate("entitlements refresh", imported)
		var routes []struct {
			ID         string `json:"id"`
			ExternalID string `json:"externalId"`
		}
		if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "discovered_models.list", map[string]any{"providerNodeID": g.node}), &routes); err != nil || len(routes) != 0 {
			t.Fatal("entitlements-only refresh populated discovered inventory")
		}
		probe(g)
		if cli == "" {
			imported = portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": g.node, "connectionID": g.connection})
		} else {
			imported = portabilityCLI(t, cli, host.config.IPCPath, nil, "connections", "refresh-models", "--node-id", g.node, "--connection-id", g.connection)
		}
		assertPrivate("normal refresh", imported)
		if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "discovered_models.list", map[string]any{"providerNodeID": g.node}), &routes); err != nil || len(routes) != 1 || routes[0].ID == "" || routes[0].ExternalID != "native-chat" {
			t.Fatal("configured normal refresh omitted mapped discovered route")
		}
		physical := account + "-physical"
		portabilityOK(t, host.config.IPCPath, "physical_models.upsert", map[string]any{"name": physical, "identity": map[string]any{"canonicalName": "native-chat"}, "sources": []map[string]any{{"routeId": routes[0].ID, "fidelity": "exact"}}, "enabled": true})
		portabilityOK(t, host.config.IPCPath, "combo_models.upsert", map[string]any{"name": g.combo, "members": []map[string]any{{"kind": "physical", "id": physical}}, "enabled": true, "discoverable": true})
		graphs = append(graphs, g)
	}
	for turn := range 2 {
		if turn > 0 {
			host.restart(t)
		}
		for _, g := range graphs {
			before, catalogs := dispatches.Load(), discoveries.Load()
			status, raw := sg1Post(t, host, "/v1/chat/completions", modelExecutionChatInput{Model: g.combo, Messages: []modelExecutionMessage{{Role: "user", Content: "fixture question"}}}, "")
			assertPrivate("inference", raw)
			if status != http.StatusOK || !bytes.Contains(raw, []byte("native config accepted")) || dispatches.Load() != before+1 || discoveries.Load() != catalogs {
				t.Fatalf("configured serving failed: HTTP %d", status)
			}
			probe(g)
		}
		for _, method := range []string{"config.export", "connections.list", "discovered_models.list", "models.list", "logs.list", "usage.list"} {
			assertPrivate(method, portabilityOK(t, host.config.IPCPath, method, nil))
		}
	}
}

// Exercise the host's configured decoder on a fake Qoder-shaped whole-row
// catalog. This does not fetch or sign requests to any live provider.
func TestIndependentModuleConfiguredModelSourceHostFullSourceDecode(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rowType := provider.Ref{Kind: provider.ModelExecutionKind, ID: "example.configured.whole-row", ContractVersion: 1}
	rowSchema := provider.Ref{Kind: provider.SchemaKind, ID: "example.configured.whole-row.value", ContractVersion: 1}
	if err := runtime.RegisterSchemaDocument(rowSchema, json.RawMessage(`{"type":"object","properties":{"key":{"type":"string"},"display_name":{"type":"string"},"enable":{"type":"boolean"},"config":{"type":"object"}},"required":["key","display_name","enable","config"],"additionalProperties":false}`)); err != nil {
		t.Fatal(err)
	}
	if err := runtime.RegisterExtension(provider.ExtensionDescriptor{
		Ref: rowType, ImplementationVersion: "1", DisplayName: "Whole catalog row",
		Description:    "Private whole-row configured decoding fixture.",
		InputSchemaRef: &rowSchema, ResourceBounds: provider.ResourceBounds{MaxInputBytes: 65536},
	}, nil); err != nil {
		t.Fatal(err)
	}
	catalog, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	displayPath := "/display_name"
	options, err := json.Marshal(provider.HTTPJSONModelSourceOptions{
		ItemsPath: "/chat", IDPath: "/key", DisplayNamePath: &displayPath,
		ExecutionData: []provider.HTTPJSONModelExecutionBinding{{TypeRef: rowType, ValuePath: ""}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, bound, err := catalog.Bind(provider.Ref{Kind: string(provider.PrimitiveModelSource), ID: "http-json-models", ContractVersion: 1}, options)
	if err != nil {
		t.Fatal(err)
	}
	decoder, ok := bound.(interface {
		DecodeSnapshot([]byte) (provider.ModelCatalogSnapshot, error)
	})
	if !ok {
		t.Fatal("configured source does not expose host snapshot decoding")
	}
	row := []byte(`{"key":"hidden","display_name":"Hidden","enable":false,"config":{"private":"private-whole-row-48127","quota":9007199254740993,"scale":1.2300e+42}}`)
	snapshot, err := decoder.DecodeSnapshot(append(append([]byte(`{"chat":[`), row...), []byte(`]}`)...))
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Complete || len(snapshot.Models) != 1 {
		t.Fatal("whole-row decoding filtered disabled entry or claimed completeness")
	}
	model := snapshot.Models[0]
	if model.ID != "hidden" || model.DisplayName != "Hidden" || len(model.Metadata) != 0 || len(model.ExecutionData) != 1 || model.ExecutionData[0].TypeRef != rowType {
		t.Fatal("whole-row decoding lost mapped identity or private data envelope")
	}
	decode := func(raw []byte) any {
		t.Helper()
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var value any
		if err := d.Decode(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if !reflect.DeepEqual(decode(row), decode(model.ExecutionData[0].Value)) {
		t.Fatal("whole-row extraction changed native fields or numeric tokens")
	}
}
