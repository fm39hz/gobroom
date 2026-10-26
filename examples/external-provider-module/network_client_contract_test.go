package externalprovider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type publicNetworkTransport struct{ *http.Transport }

func (t publicNetworkTransport) RebindProxy(proxy func(*http.Request) (*url.URL, error)) (provider.ManagedRoundTripper, error) {
	clone := t.Transport.Clone()
	clone.Proxy = proxy
	return clone, nil
}

var _ provider.ProxyConfigurer = publicNetworkTransport{}

func TestPublicNetworkClientGetterPreservesStandaloneClient(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "configured TLS client")
	}))
	defer server.Close()
	base := server.Client()
	base.Timeout = time.Second
	selected, err := provider.ResolveHTTPClient(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	response, err := selected.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "configured TLS client" || selected.Timeout != time.Second {
		t.Fatalf("standalone client changed: body=%q err=%v timeout=%v", body, err, selected.Timeout)
	}
	if _, err := provider.ResolveHTTPClient(context.Background(), base); err != nil {
		t.Fatal(err)
	}
}
