package provider

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

func TestNetworkTransportCatalogueBindsExactProxyPlan(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}

	ref := netpolicy.HTTPProxyTransportRef
	if ref != (extensions.Ref{Kind: netpolicy.NetworkTransportKind, ID: "http-proxy", ContractVersion: 1}) {
		t.Fatalf("proxy ref = %#v", ref)
	}
	descriptor, ok := snapshot.Descriptor(ref)
	if !ok || descriptor.OptionsSchemaRef == nil || descriptor.OptionsSchemaRef.Kind != extensions.SchemaKind {
		t.Fatalf("proxy descriptor/options schema = %#v, present=%t", descriptor, ok)
	}
	optionsRef := *descriptor.OptionsSchemaRef
	if _, ok := snapshot.Schema(optionsRef); !ok {
		t.Fatalf("proxy options schema %q is missing", optionsRef.Key())
	}
	if err := snapshot.ValidateOptions(ref, json.RawMessage(`{"mode":"direct","unexpected":true}`)); err == nil {
		t.Fatal("proxy options schema accepted an unknown field")
	}

	_, implementation, err := snapshot.Bind(ref, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, ok := implementation.(netpolicy.Plan)
	if !ok || !plan.BorrowBase || plan.Build != nil {
		t.Fatalf("empty proxy options plan = %#v", implementation)
	}

	_, implementation, err = snapshot.Bind(ref, json.RawMessage(`{"mode":"direct"}`))
	if err != nil {
		t.Fatal(err)
	}
	plan, ok = implementation.(netpolicy.Plan)
	if !ok || plan.BorrowBase || plan.Build == nil {
		t.Fatalf("direct proxy options plan = %#v", implementation)
	}
	owned, err := plan.Build(http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	owned.CloseIdleConnections()
}

func TestNetworkTransportFactoryUsesTypedValidatedPolicyAndRedactsOptions(t *testing.T) {
	runtime, err := NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	ref := netpolicy.HTTPProxyTransportRef

	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"mode":"proxy"}`),
		json.RawMessage(`{"mode":"proxy","proxyUrl":"bad-secret-value"}`),
		json.RawMessage(`{"mode":"unsupported","proxyUrl":"bad-secret-value"}`),
	} {
		_, _, err := snapshot.Bind(ref, raw)
		if err == nil {
			t.Fatalf("factory accepted invalid options %s", raw)
		}
		if containsTestSecret(err.Error(), "bad-secret-value") {
			t.Fatalf("factory error reflected raw option value: %v", err)
		}
	}

	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"mode":"proxy","proxyUrl":"http://user:password@127.0.0.1:0"}`),
		json.RawMessage(`{"mode":"direct","noProxy":"127.0.0.1"}`),
	} {
		if _, _, err := snapshot.Bind(ref, raw); err == nil {
			t.Fatalf("factory accepted contradictory/invalid policy %s", raw)
		}
	}
}

func containsTestSecret(value, secret string) bool {
	for i := 0; i+len(secret) <= len(value); i++ {
		if value[i:i+len(secret)] == secret {
			return true
		}
	}
	return false
}
