package kernel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/netpolicy"
)

func TestHTTPTransportAndFollowupsRetainConnectionNetworkBinding(t *testing.T) {
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Host != "network-origin.invalid" || r.Header.Get("X-Key") != "bounded-fixture-key" {
			t.Errorf("proxy lost target/header: %s %v", r.URL, r.Header)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"Ready"}`)
	}))
	defer proxy.Close()
	manager := netpolicy.NewManager()
	defer manager.Close()
	if err := manager.Replace(map[string]netpolicy.Assignment{"connection": {Key: testNetworkPolicyKey(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL}), Plan: testNetworkPolicyPlan(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	owner, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx, err := manager.Context(owner, "connection")
	if err != nil {
		t.Fatal(err)
	}
	direct := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != proxy.Listener.Addr().String() {
			return nil, errors.New("unselected network dial forbidden by fixture")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer direct.CloseIdleConnections()
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	transport := HTTPTransport{Client: &http.Client{Transport: direct, Timeout: time.Second}, Followups: &HTTPFollowupPolicy{ForwardHeaders: []string{"X-Key"}}}
	response, err := lease.GuardTransport(scope, transport).Execute(ctx, UpstreamRequest{Method: http.MethodPost, URL: "http://network-origin.invalid/submit", Headers: http.Header{"X-Key": {"bounded-fixture-key"}}})
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.Followups == nil {
		t.Fatal("selected-network submit lost follow-up capability")
	}
	followupTestRead(t, response.Followups, UpstreamRequest{Method: http.MethodGet, URL: "http://network-origin.invalid/poll"})
	if calls.Load() != 2 {
		t.Fatalf("selected proxy calls=%d want submit and poll", calls.Load())
	}
	if err := manager.Replace(map[string]netpolicy.Assignment{"connection": {Key: testNetworkPolicyKey(netpolicy.Policy{Mode: netpolicy.ModeDirect}), Plan: testNetworkPolicyPlan(netpolicy.Policy{Mode: netpolicy.ModeDirect}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := response.Followups.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "http://network-origin.invalid/poll"}); err == nil || calls.Load() != 2 {
		t.Fatal("retained follow-up dispatched through replaced network binding")
	}
}
