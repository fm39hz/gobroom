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
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fm39hz/gobroom/pkg/daemon"
	"github.com/fm39hz/gobroom/pkg/provider"
)

type modelExecutionPrimitivesModule struct{}

func (modelExecutionPrimitivesModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "example.native-primitives", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}
func (modelExecutionPrimitivesModule) Register(runtime *provider.RuntimeRegistry) error {
	return registerModelExecutionPrimitives(runtime)
}

type modelExecutionMissingContractModule struct{}

func (modelExecutionMissingContractModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "example.native-wire-without-data-contract", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}
func (modelExecutionMissingContractModule) Register(runtime *provider.RuntimeRegistry) error {
	return registerModelExecutionWire(runtime)
}

func TestIndependentModuleModelExecutionManifestScopeChangedAtSameRef(t *testing.T) {
	var dispatches atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tenant := "a"
		if strings.HasPrefix(r.URL.Path, "/b/") {
			tenant = "b"
		}
		config := modelExecutionNative{Marker: "private-manifest-" + tenant, Revision: 1}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/models") {
			value, _ := json.Marshal(config)
			_ = json.NewEncoder(w).Encode(modelExecutionCatalog{Data: []modelExecutionCatalogItem{{ID: "native-chat", NativeConfig: value}}})
			return
		}
		dispatches.Add(1)
		var wire modelExecutionWire
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || wire.NativeConfig != config {
			w.WriteHeader(400)
			return
		}
		_, _ = io.WriteString(w, `{"id":"manifest-proof","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"native config accepted"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()
	host := newPortabilityHost(t, modelExecutionPrimitivesModule{})
	if err := host.service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	host.config.ProviderManifestDir = filepath.Join(filepath.Dir(host.config.DBPath), "manifests")
	if err := os.MkdirAll(host.config.ProviderManifestDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeManifest := func(tenant string) {
		definition := modelExecutionDefinition()
		for operation, binding := range definition.Operations {
			path := "/" + tenant + "/models"
			if operation == provider.OperationChat {
				path = "/" + tenant + "/chat/completions"
			}
			binding.EndpointOptions = provider.EndpointOptions{Path: path}
			definition.Operations[operation] = binding
		}
		data, err := json.Marshal(definition)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(host.config.ProviderManifestDir, "native.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeManifest("a")
	host.restart(t)
	var node, connection struct{ ID string }
	if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "providers.create", map[string]any{"name": "manifest", "prefix": "manifest", "baseUrl": upstream.URL, "protocol": "openai_chat", "definitionID": modelExecutionID}), &node); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{"providerNodeID": node.ID, "name": "manifest", "credentialType": "api_key", "secret": "manifest-account"}), &connection); err != nil {
		t.Fatal(err)
	}
	refresh := func() {
		portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": connection.ID})
	}
	refresh()
	var routes []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "discovered_models.list", map[string]any{"providerNodeID": node.ID}), &routes); err != nil || len(routes) != 1 {
		t.Fatalf("discovered graph: %v %#v", err, routes)
	}
	portabilityOK(t, host.config.IPCPath, "physical_models.upsert", map[string]any{"name": "manifest-physical", "identity": map[string]any{"canonicalName": "native-chat"}, "sources": []map[string]any{{"routeId": routes[0].ID, "fidelity": "exact"}}, "enabled": true})
	portabilityOK(t, host.config.IPCPath, "combo_models.upsert", map[string]any{"name": "manifest-role", "members": []map[string]any{{"kind": "physical", "id": "manifest-physical"}}, "discoverable": true, "enabled": true})
	call := func(success bool) {
		before := dispatches.Load()
		status, body := sg1Post(t, host, "/v1/chat/completions", modelExecutionChatInput{Model: "manifest-role", Messages: []modelExecutionMessage{{Role: "user", Content: "fixture question"}}}, "")
		if success {
			if status != 200 || !bytes.Contains(body, []byte("native config accepted")) {
				t.Fatalf("valid manifest scope: HTTP%d %s", status, body)
			}
		} else if status < 400 || dispatches.Load() != before {
			t.Fatalf("same-ref manifest change dispatched stale model data: HTTP%d calls=%d", status, dispatches.Load()-before)
		}
	}
	call(true)
	host.restart(t)
	call(true)
	if err := host.service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeManifest("b")
	host.restart(t)
	call(false)
	refresh()
	call(true)
	host.restart(t)
	call(true)
	// Removing only the data contract while keeping executable wire primitives
	// cannot silently trust persisted provider-native values after restart.
	if err := host.service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := dispatches.Load()
	missing := daemon.NewWithProviderModules(host.config, modelExecutionMissingContractModule{})
	if err := missing.Start(context.Background()); err == nil {
		_ = missing.Stop(context.Background())
		t.Fatal("persisted native values started without their exact registered contract")
	} else if strings.Contains(err.Error(), "private-manifest-") {
		t.Fatal("startup validation disclosed private model data")
	}
	if dispatches.Load() != before {
		t.Fatal("missing data contract dispatched inference")
	}
	host.restart(t)
	call(true)
}
