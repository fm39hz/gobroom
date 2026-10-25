package externalprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/daemon"
	"github.com/fm39hz/gobroom/pkg/provider"
)

type modelContextProbeFaultState struct {
	mode             string
	entered, release chan struct{}
	closed           atomic.Int32
}
type modelContextProbeFaultModule struct {
	operation bool
	state     *modelContextProbeFaultState
}

func (modelContextProbeFaultModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "example.probe-fault", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}
func (module modelContextProbeFaultModule) Register(runtime *provider.RuntimeRegistry) error {
	var base provider.RequestCodec
	definitionID := modelExecutionID
	operation := provider.OperationChat
	if module.operation {
		if err := (modelContextOperationModule{}).Register(runtime); err != nil {
			return err
		}
		base = modelContextInspectCodec{}
		definitionID = modelContextOperationModuleID
		operation = provider.Operation(modelContextInspect)
	} else {
		if err := (modelExecutionModule{}).Register(runtime); err != nil {
			return err
		}
		codec, err := newModelExecutionCodec()
		if err != nil {
			return err
		}
		base = codec
	}
	if err := runtime.RegisterRequestCodec(modelContextProbeFaultCodec{base: base, state: module.state}); err != nil {
		return err
	}
	definition, ok := runtime.Primitives.Definition(provider.ProviderDefinitionRef(definitionID, 1))
	if !ok {
		return errors.New("fixture definition unavailable")
	}
	definition.ID = "example.probe-fault-definition"
	binding := definition.Operations[operation]
	binding.RequestCodec = provider.PrimitiveRef{Kind: provider.PrimitiveRequestCodec, ID: "example.probe-fault-codec", ContractVersion: 1}
	definition.Operations[operation] = binding
	return runtime.Primitives.RegisterDefinition(definition)
}

type modelContextProbeFaultCodec struct {
	base  provider.RequestCodec
	state *modelContextProbeFaultState
}

func (modelContextProbeFaultCodec) ID() string { return "example.probe-fault-codec" }
func (codec modelContextProbeFaultCodec) DescribeCompatibility(input provider.CompatibilityContext) []provider.FacetMapping {
	return codec.base.DescribeCompatibility(input)
}

type modelContextProbeFaultBody struct {
	io.Reader
	closed *atomic.Int32
}

func (body modelContextProbeFaultBody) Close() error { body.closed.Add(1); return nil }
func (codec modelContextProbeFaultCodec) Prepare(ctx context.Context, request provider.NormalizedRequest, route provider.Route, credential provider.Credential) (provider.UpstreamRequest, error) {
	config, err := modelExecutionConfig(route)
	if err != nil {
		return provider.UpstreamRequest{}, err
	}
	prepared, err := codec.base.Prepare(ctx, request, route, credential)
	if err != nil {
		return prepared, err
	}
	if codec.state.mode == "privacy" {
		prepared.Body = modelContextProbeFaultBody{Reader: bytes.NewReader(nil), closed: &codec.state.closed}
		return prepared, errors.New("codec rejected native context: " + config.Marker)
	}
	close(codec.state.entered)
	select {
	case <-codec.state.release:
		return prepared, nil
	case <-ctx.Done():
		return prepared, ctx.Err()
	}
}

func TestIndependentModuleModelContextProbeDispatchScopeAndPreparationPrivacy(t *testing.T) {
	for _, operation := range []bool{false, true} {
		kind := "chat"
		if operation {
			kind = "operation"
		}
		for _, mode := range []string{"privacy", "scope"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				state := &modelContextProbeFaultState{mode: mode, entered: make(chan struct{}), release: make(chan struct{})}
				const marker = "private-probe-preparation-fault-marker"
				var calls atomic.Int32
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/models") {
						value, _ := json.Marshal(modelExecutionNative{Marker: marker, Revision: 1})
						_ = json.NewEncoder(w).Encode(modelExecutionCatalog{Data: []modelExecutionCatalogItem{{ID: "native-chat", NativeConfig: value}}})
						return
					}
					calls.Add(1)
					_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"text":"inspected"}`)
				}))
				defer upstream.Close()
				host := newPortabilityHost(t, modelContextProbeFaultModule{operation: operation, state: state})
				var node, connection struct{ ID string }
				if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "providers.create", map[string]any{"name": "fault probe", "prefix": "fault", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": "example.probe-fault-definition"}), &node); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(portabilityOK(t, host.config.IPCPath, "connections.create", map[string]any{"providerNodeID": node.ID, "name": "fault account", "credentialType": "api_key", "secret": "fault-key"}), &connection); err != nil {
					t.Fatal(err)
				}
				portabilityOK(t, host.config.IPCPath, "providers.refresh_models", map[string]any{"nodeID": node.ID, "connectionID": connection.ID, "entitlementsOnly": true})
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				method := "connections.test_inference"
				params := map[string]any{"connectionID": connection.ID, "modelID": "native-chat"}
				if operation {
					method = "connections.test_operation"
					params["operationID"] = modelContextInspect
					params["payload"] = json.RawMessage(`{"question":"inspect fixture"}`)
				}
				type result struct {
					response daemon.IPCResponse
					err      error
				}
				done := make(chan result, 1)
				go func() {
					response, err := daemon.CallIPC(ctx, host.config.IPCPath, daemon.IPCRequest{Method: method, Params: params})
					done <- result{response, err}
				}()
				if mode == "scope" {
					select {
					case <-state.entered:
					case <-ctx.Done():
						t.Fatal("codec did not enter preparation barrier")
					}
					portabilityOK(t, host.config.IPCPath, "providers.update", map[string]any{"id": node.ID, "baseUrl": upstream.URL + "/changed"})
					close(state.release)
				}
				select {
				case observed := <-done:
					if observed.response.OK || observed.response.Error == "" {
						t.Fatal("invalid probe unexpectedly succeeded or had only a transport failure")
					}
					if strings.Contains(observed.response.Error, marker) {
						t.Fatal("private native codec error crossed the probe control boundary")
					}
					if calls.Load() != 0 {
						t.Fatal("probe dispatched after its captured endpoint scope changed")
					}
					if mode == "privacy" && state.closed.Load() != 1 {
						t.Fatal("failed preparation did not close its body exactly once")
					}
				case <-ctx.Done():
					t.Fatal("probe fault exceeded bounded wait")
				}
			})
		}
	}
}
