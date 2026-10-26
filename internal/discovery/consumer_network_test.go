package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/operations"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

type selectedNetworkProbeAdapter struct{ operationProbeAdapterFixture }

func (a selectedNetworkProbeAdapter) Execute(ctx context.Context, request kernel.UpstreamRequest) (kernel.UpstreamResponse, error) {
	return (kernel.HTTPTransport{Client: a.client}).Execute(ctx, request)
}

// Missing selection, selection after credential acquisition, and wrapping the
// lease client before selecting its underlying transport must all break this.
func TestDiscoveryConsumersSelectNetworkBeforeCredentialAcquisition(t *testing.T) {
	for _, consumer := range []string{"models", "inference", "operation"} {
		t.Run(consumer, func(t *testing.T) {
			state, node, connection, bindings := newDiscoveryLeaseFixture(t)
			var calls atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Host != "provider.test" {
					t.Errorf("proxy target = %s", r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/credential-check":
					_, _ = io.WriteString(w, `{}`)
				case "/v1/models":
					_, _ = io.WriteString(w, `{"data":[{"id":"selected-model"}]}`)
				case "/v1/chat/completions":
					_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
				case "/v1/audio/transcriptions":
					_, _ = io.WriteString(w, `{"text":"ok"}`)
				default:
					t.Errorf("unexpected proxy path %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer proxy.Close()
			manager := netpolicy.NewManager()
			defer manager.Close()
			plan, err := netpolicy.ProxyPlan(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL})
			if err != nil {
				t.Fatal(err)
			}
			if err := manager.Replace(map[string]netpolicy.Assignment{connection.ID: {Key: "selected", Plan: plan, Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			// The fixture's HTTPS origin is deliberately converted to HTTP so the
			// fake proxy can answer directly without CONNECT or vendor traffic.
			node.BaseURL = "http://provider.test/v1"
			// Store owns the node used by the consumers; update through its public API.
			if _, err := state.UpdateProviderNode(store.UpdateProviderNodeInput{ID: node.ID, Name: node.Name, Prefix: node.Prefix, Protocol: node.Protocol, DefinitionID: node.DefinitionID, BaseURL: node.BaseURL}); err != nil {
				t.Fatal(err)
			}
			registry, err := provider.NewRuntimeRegistry()
			if err != nil {
				t.Fatal(err)
			}
			opRef := extensions.Ref{Kind: "operation", ID: "audio.transcribe", ContractVersion: 1}
			if err := registry.Primitives.Operations.RegisterRawPayload(opRef, "Audio", "Audio probe", json.RawMessage(`{"type":"object","properties":{"audio_url":{"type":"string"}},"required":["audio_url"]}`), operations.ReplayNever); err != nil {
				t.Fatal(err)
			}
			ops, err := registry.OperationSnapshot()
			if err != nil {
				t.Fatal(err)
			}
			var executes atomic.Int32
			adapter := selectedNetworkProbeAdapter{operationProbeAdapterFixture{client: proxy.Client(), executeCount: &executes}}
			bindings[provider.RuntimeBindingKey(node.DefinitionRef(), provider.OperationAudio)] = provider.RuntimeBinding{
				DefinitionID: node.DefinitionID, DefinitionRef: node.DefinitionRef(), Operation: provider.OperationAudio, TaskRef: opRef,
				Protocol: kernel.Protocol(node.Protocol), ProviderFormat: normalize.Format("vendor-audio"), AdapterID: adapter.ID(), Adapter: adapter,
				AuthModes: map[string]provider.BoundAuthMode{"api_key": {FlowID: "static-secret", Flow: provider.StaticSecretAuth{}}},
			}
			issuer := testLeaseIssuer(state, bindings)
			service := Service{Store: state, Bindings: bindings, Operations: ops, Client: proxy.Client(), NetworkContext: manager.Context}
			service.AcquireCredential = func(ctx context.Context, route kernel.Route, scope kernel.CredentialLeaseScope) (*kernel.CredentialLease, error) {
				client, err := netpolicy.HTTPClient(ctx, proxy.Client())
				if err != nil {
					return nil, err
				}
				request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://provider.test/credential-check", nil)
				response, err := client.Do(request)
				if err != nil {
					return nil, err
				}
				_ = response.Body.Close()
				return issuer(ctx, route, scope)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			switch consumer {
			case "models":
				result, err := service.TestConnection(ctx, node.ID, connection.ID)
				if err != nil || result.ModelsFound != 1 {
					t.Fatalf("models=%#v err=%v", result, err)
				}
			case "inference":
				if _, err := service.TestInference(ctx, connection.ID, "selected-model"); err != nil {
					t.Fatal(err)
				}
			case "operation":
				if _, err := service.TestOperation(ctx, OperationProbeInput{ConnectionID: connection.ID, OperationID: string(provider.OperationAudio), ModelID: "selected-model", Payload: json.RawMessage(`{"audio_url":"https://assets.example/audio.wav"}`)}); err != nil {
					t.Fatal(err)
				}
			}
			if calls.Load() != 2 {
				t.Fatalf("selected proxy calls=%d, want credential acquisition and consumer", calls.Load())
			}
		})
	}
}

func TestDiscoveryNetworkAdmissionFailureDoesNotAcquireCredential(t *testing.T) {
	state, node, connection, bindings := newDiscoveryLeaseFixture(t)
	var acquired atomic.Int32
	issuer := testLeaseIssuer(state, bindings)
	service := Service{Store: state, Bindings: bindings, NetworkContext: func(context.Context, string) (context.Context, error) { return nil, netpolicy.ErrUnavailable }}
	service.AcquireCredential = func(ctx context.Context, route kernel.Route, scope kernel.CredentialLeaseScope) (*kernel.CredentialLease, error) {
		acquired.Add(1)
		return issuer(ctx, route, scope)
	}
	_, err := service.TestConnection(t.Context(), node.ID, connection.ID)
	if !errors.Is(err, netpolicy.ErrUnavailable) || acquired.Load() != 0 {
		t.Fatalf("network admission err=%v acquired=%d", err, acquired.Load())
	}
}
