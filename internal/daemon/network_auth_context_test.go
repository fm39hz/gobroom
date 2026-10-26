package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/fm39hz/gobroom/internal/netpolicy"
	"golang.org/x/oauth2"
)

func TestAuthNetworkContextUsesSelectedProxyForTokenExchange(t *testing.T) {
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Host != "oauth-endpoint.invalid" || r.URL.Path != "/token" || r.Method != http.MethodPost {
			t.Errorf("unexpected OAuth network request %s %s", r.Method, r.URL)
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "fixture-code" {
			t.Error("token request lost OAuth fields")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"selected-network-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer proxy.Close()
	plan, err := netpolicy.ProxyPlan(netpolicy.Policy{Mode: netpolicy.ModeProxy, ProxyURL: proxy.URL})
	if err != nil {
		t.Fatal(err)
	}
	d := New(Config{})
	d.networks = netpolicy.NewManager()
	defer d.networks.Close()
	if err := d.networks.Replace(map[string]netpolicy.Assignment{"connection": {Key: "proxy", Plan: plan, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx, err := d.authNetworkContext(t.Context(), "connection")
	if err != nil {
		t.Fatal(err)
	}
	config := oauth2.Config{ClientID: "fixture-client", Endpoint: oauth2.Endpoint{TokenURL: "http://oauth-endpoint.invalid/token", AuthStyle: oauth2.AuthStyleInParams}}
	token, err := config.Exchange(ctx, "fixture-code")
	if err != nil || token.AccessToken != "selected-network-token" || calls.Load() != 1 {
		t.Fatalf("OAuth did not use selected client: token=%v err=%v calls=%d", token != nil, err, calls.Load())
	}
}

func TestAuthNetworkContextCannotRebindRetiredStep(t *testing.T) {
	d := New(Config{})
	d.networks = netpolicy.NewManager()
	defer d.networks.Close()
	if err := d.networks.Replace(map[string]netpolicy.Assignment{"connection": {Key: "first", Plan: netpolicy.Plan{BorrowBase: true}, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx, err := d.authNetworkContext(context.Background(), "connection")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.networks.Replace(map[string]netpolicy.Assignment{"connection": {Key: "second", Plan: netpolicy.Plan{BorrowBase: true}, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.authNetworkContext(ctx, "connection"); !errors.Is(err, netpolicy.ErrStale) {
		t.Fatalf("retired OAuth context rebound: %v", err)
	}
	if err := d.credentialContextError(ctx); !errors.Is(err, netpolicy.ErrStale) {
		t.Fatalf("stale network was not a credential commit fence: %v", err)
	}
}
