package externalprovider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
	"github.com/fm39hz/gobroom/providers/opencodefree"
)

func TestPublicModuleOwnsFingerprintClientWithoutInternalImports(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistryWithModules(opencodefree.Module{})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := runtime.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	_, value, err := catalog.Bind(provider.Ref{Kind: provider.NetworkTransportKind, ID: "fingerprint-http", ContractVersion: 1}, json.RawMessage(`{"mode":"direct"}`))
	if err != nil {
		t.Fatal(err)
	}
	plan, ok := value.(provider.NetworkPlan)
	if !ok || plan.Build == nil || plan.BorrowBase {
		t.Fatal("public module did not supply an owned network plan")
	}
	owned, err := plan.Build(http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	defer owned.CloseIdleConnections()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "public-module") }))
	defer server.Close()
	response, err := (&http.Client{Transport: owned}).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != "public-module" {
		t.Fatalf("response=%q err=%v", data, err)
	}
}
