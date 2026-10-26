package externalprovider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

const externalNetworkPlanID = "example.http-relay"

var (
	externalNetworkPlanRef   = provider.Ref{Kind: provider.NetworkTransportKind, ID: externalNetworkPlanID, ContractVersion: 1}
	externalNetworkSchemaRef = provider.Ref{Kind: provider.SchemaKind, ID: "example.http-relay.options", ContractVersion: 1}
)

const externalNetworkPlanSchemaShape = `{"type":"object","properties":{"relayUrl":{"type":"string","format":"uri","minLength":1,"maxLength":8192}},"required":["relayUrl"],"additionalProperties":false}`

type externalRelayOptions struct {
	RelayURL string `json:"relayUrl"`
}

type externalRelayRoundTripper struct {
	transport *http.Transport
	relayURL  string
}

func (r *externalRelayRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header = request.Header.Clone()
	copy.Header.Set("X-Relay-Target", request.URL.Host)
	copy.Header.Set("X-Relay-Path", request.URL.RequestURI())
	relayURL, err := url.Parse(r.relayURL)
	if err != nil {
		return nil, err
	}
	copy.URL = relayURL
	copy.Host = relayURL.Host
	return r.transport.RoundTrip(copy)
}

func (r *externalRelayRoundTripper) CloseIdleConnections() { r.transport.CloseIdleConnections() }

type externalRelayModule struct{}

func externalRelayFactory(raw json.RawMessage) (any, error) {
	var options externalRelayOptions
	if err := json.Unmarshal(raw, &options); err != nil {
		return nil, err
	}
	return provider.NetworkPlan{Build: func(base http.RoundTripper) (provider.ManagedRoundTripper, error) {
		transport, err := provider.CloneNetworkHTTPTransport(base)
		if err != nil {
			return nil, err
		}
		return &externalRelayRoundTripper{transport: transport, relayURL: options.RelayURL}, nil
	}}, nil
}

func (externalRelayModule) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "example.http-relay", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

func (externalRelayModule) Register(runtime *provider.RuntimeRegistry) error {
	if err := runtime.RegisterSchemaDocument(externalNetworkSchemaRef, json.RawMessage(externalNetworkPlanSchemaShape)); err != nil {
		return err
	}
	return runtime.RegisterExtension(provider.ExtensionDescriptor{
		Ref: externalNetworkPlanRef, ImplementationVersion: "1",
		DisplayName: "Example HTTP relay", Description: "Rewrites requests through an owned relay client.",
		OptionsSchemaRef: &externalNetworkSchemaRef,
		ResourceBounds:   provider.ResourceBounds{MaxBufferedBytes: 1 << 20, MaxOutputBytes: 1 << 20},
	}, externalRelayFactory)
}

func TestExternalModuleNetworkPlanRewritesRequestsAndClosesOwnedClient(t *testing.T) {
	var relayHits atomic.Int32
	var gotTarget, gotPath string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayHits.Add(1)
		gotTarget = r.Header.Get("X-Relay-Target")
		gotPath = r.Header.Get("X-Relay-Path")
		_, _ = io.WriteString(w, "relayed")
	}))
	defer relay.Close()
	var originHits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		originHits.Add(1)
		_, _ = io.WriteString(w, "origin")
	}))
	defer origin.Close()

	runtime, err := provider.NewRuntimeRegistryWithModules(externalRelayModule{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	_, implementation, err := snapshot.Bind(externalNetworkPlanRef, json.RawMessage(`{"relayUrl":"`+relay.URL+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	plan, ok := implementation.(provider.NetworkPlan)
	if !ok || plan.Build == nil || plan.BorrowBase {
		t.Fatalf("external relay factory returned %#v", implementation)
	}
	base := http.DefaultTransport
	owned, err := plan.Build(base)
	if err != nil {
		t.Fatal(err)
	}
	ownedTransport := owned.(*externalRelayRoundTripper).transport
	baseTransport := base.(*http.Transport)
	if ownedTransport == baseTransport {
		t.Fatal("relay plan borrowed the caller's transport")
	}
	response, err := (&http.Client{Transport: owned}).Get(origin.URL + "/original/path?x=1")
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil || string(body) != "relayed" {
		t.Fatalf("relay response body=%q readErr=%v closeErr=%v", body, readErr, closeErr)
	}
	if relayHits.Load() != 1 || originHits.Load() != 0 || gotTarget != mustURLHost(t, origin.URL) || gotPath != "/original/path?x=1" {
		t.Fatalf("relay routing hits relay=%d origin=%d target=%q path=%q", relayHits.Load(), originHits.Load(), gotTarget, gotPath)
	}
	owned.CloseIdleConnections()
}

func mustURLHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}
