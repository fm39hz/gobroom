package netpolicy

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagedNetworkFailureHidesPrivateProxyEndpoint(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := proxy.URL
	proxy.Close()
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"account": {Key: "closed-proxy", Enabled: true, Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: endpoint})}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "account")
	client := managerTestClient(t, ctx, &http.Client{})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://public-origin.invalid/resource", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Do(request)
	if err == nil {
		t.Fatal("closed proxy unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), strings.TrimPrefix(endpoint, "http://")) {
		t.Fatal("ordinary network failure disclosed private proxy address")
	}
	if err := m.Replace(map[string]Assignment{}); err != nil {
		t.Fatal(err)
	}
	_, err = client.Do(request)
	if !errors.Is(err, ErrStale) && !errors.Is(err, ErrUnavailable) {
		t.Fatal("safe transport failures lost admission identity")
	}
}
