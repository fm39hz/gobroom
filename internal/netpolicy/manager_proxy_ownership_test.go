package netpolicy

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagerProxyOverrideDoesNotTransferCONNECTHeaders(t *testing.T) {
	for _, test := range []struct {
		name, wantAuthorization                string
		callback, inherit, selectedCredentials bool
	}{
		{name: "static-headers"},
		{name: "callback-headers", callback: true},
		{name: "selected-url-credentials", callback: true, selectedCredentials: true, wantAuthorization: "Basic bmV3LXVzZXI6bmV3LXBhc3M="},
		{name: "inherit-retains-callback", callback: true, inherit: true, wantAuthorization: "Bearer fallback-proxy-secret"},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := make(chan http.Header, 1)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodConnect {
					t.Errorf("expected CONNECT, got %s", r.Method)
				}
				headers <- r.Header.Clone()
				w.WriteHeader(http.StatusForbidden) // Never dial a real origin.
			}))
			defer proxy.Close()
			proxyURL := managerTestURL(t, proxy.URL)
			fallbackHeaders := http.Header{"Proxy-Authorization": {"Bearer fallback-proxy-secret"}, "X-Proxy-Only": {"fallback-private"}}
			var callbackCalls atomic.Int32
			baseTransport := &http.Transport{Proxy: http.ProxyURL(proxyURL), ProxyConnectHeader: fallbackHeaders}
			if test.callback {
				baseTransport.GetProxyConnectHeader = func(context.Context, *url.URL, string) (http.Header, error) {
					callbackCalls.Add(1)
					return fallbackHeaders.Clone(), nil
				}
			}
			defer baseTransport.CloseIdleConnections()
			policy := Policy{Mode: ModeProxy, ProxyURL: proxy.URL}
			if test.selectedCredentials {
				copy := *proxyURL
				copy.User = url.UserPassword("new-user", "new-pass")
				policy.ProxyURL = copy.String()
			}
			if test.inherit {
				policy = Policy{Mode: ModeInherit}
			}
			manager := NewManager()
			defer manager.Close()
			if err := manager.Replace(map[string]Assignment{"connection": {Key: testPolicyKey(policy), Plan: testPolicyPlan(policy), Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			selectedContext, err := manager.Context(ctx, "connection")
			if err != nil {
				t.Fatal(err)
			}
			client := managerTestClient(t, selectedContext, &http.Client{Transport: baseTransport, Timeout: time.Second})
			req, err := http.NewRequestWithContext(selectedContext, http.MethodGet, "https://logicalissuer.invalid/resource", nil)
			if err != nil {
				t.Fatal(err)
			}
			response, err := client.Do(req)
			if response != nil {
				_ = response.Body.Close()
			}
			if err == nil {
				t.Fatal("rejecting CONNECT fixture unexpectedly established a tunnel")
			}
			select {
			case observed := <-headers:
				if observed.Get("Proxy-Authorization") != test.wantAuthorization {
					t.Fatal("CONNECT authorization did not belong to the selected proxy policy")
				}
				if !test.inherit && (observed.Get("X-Proxy-Only") != "" || callbackCalls.Load() != 0) {
					t.Fatal("fallback proxy headers/callback crossed an explicit network override")
				}
			case <-ctx.Done():
				t.Fatal("selected CONNECT proxy was never reached")
			}
			if baseTransport.ProxyConnectHeader.Get("Proxy-Authorization") != "Bearer fallback-proxy-secret" {
				t.Fatal("network override mutated fallback CONNECT headers")
			}
		})
	}
}

func TestManagerRejectsUnownedTLSProtocolCallbacks(t *testing.T) {
	for _, mode := range []Mode{ModeDirect, ModeProxy} {
		t.Run(string(mode), func(t *testing.T) {
			var callbacks atomic.Int32
			sharedPool := &managerTestOwned{}
			base := &http.Transport{TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{
				"h2": func(string, *tls.Conn) http.RoundTripper {
					callbacks.Add(1)
					return sharedPool
				},
			}}
			defer base.CloseIdleConnections()
			policy := Policy{Mode: mode}
			if mode == ModeProxy {
				policy.ProxyURL = "http://proxy.invalid:8080"
			}
			manager := NewManager()
			defer manager.Close()
			if err := manager.Replace(map[string]Assignment{"connection": {Key: testPolicyKey(policy), Plan: testPolicyPlan(policy), Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			ctx := managerTestContext(t, manager, "connection")
			if _, err := HTTPClient(ctx, &http.Client{Transport: base}); !errors.Is(err, ErrUnsupportedTransport) {
				t.Fatalf("unowned protocol callback accepted: %v", err)
			}
			if callbacks.Load() != 0 || sharedPool.closes.Load() != 0 {
				t.Fatal("manager invoked or took ownership of the caller's protocol pool")
			}
		})
	}
}

func TestManagerKeepsStandardHTTP2AndExplicitDisable(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		name := "standard-http2"
		if disabled {
			name = "explicit-empty-protocol-map"
		}
		t.Run(name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, r.Proto)
			}))
			server.EnableHTTP2 = true
			server.StartTLS()
			defer server.Close()
			base := server.Client()
			transport := base.Transport.(*http.Transport)
			transport.ForceAttemptHTTP2 = true
			if disabled {
				transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
			} else {
				// Warm the supplied transport so its automatically installed h2
				// callback must not be confused with a caller-owned callback.
				response, err := base.Get(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
			manager := NewManager()
			defer manager.Close()
			if err := manager.Replace(map[string]Assignment{"connection": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			ctx := managerTestContext(t, manager, "connection")
			want := "HTTP/2.0"
			if disabled {
				want = "HTTP/1.1"
			}
			if got := managerTestGet(t, managerTestClient(t, ctx, base), ctx, server.URL); got != want {
				t.Fatalf("negotiated protocol=%q want %q", got, want)
			}
		})
	}
}
