package netpolicy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func managerTestContext(t *testing.T, m *Manager, id string) context.Context {
	t.Helper()
	ctx, err := m.Context(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := ctx.Value(bindingContextKey{}).(*binding); !ok || b == nil {
		t.Fatal("manager did not install private binding")
	}
	return ctx
}

func managerTestClient(t *testing.T, ctx context.Context, base *http.Client) *http.Client {
	t.Helper()
	c, err := HTTPClient(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func managerTestGet(t *testing.T, c *http.Client, ctx context.Context, target string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func managerTestRejectRequest(t *testing.T, c *http.Client, ctx context.Context) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://logicalissuer.invalid/resource", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("revoked or cancelled request reached a transport")
	}
}

func TestManagerRealProxyIsolationDirectAndNoProxy(t *testing.T) {
	var hitsA, hitsB, hitsOrigin atomic.Int64
	proxy := func(label string, hits *atomic.Int64) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if !r.URL.IsAbs() || r.URL.Host != "logicalissuer.invalid" {
				t.Errorf("proxy got non-logical absolute target: %s", r.URL)
			}
			fmt.Fprint(w, label)
		}))
	}
	a := proxy("proxy-a", &hitsA)
	defer a.Close()
	b := proxy("proxy-b", &hitsB)
	defer b.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsOrigin.Add(1)
		fmt.Fprint(w, "origin")
	}))
	defer origin.Close()
	originAddress := strings.TrimPrefix(origin.URL, "http://")
	transport := &http.Transport{Proxy: http.ProxyURL(managerTestURL(t, a.URL)), DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == "logicalissuer.invalid:80" {
			address = originAddress
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer transport.CloseIdleConnections()
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{
		"a":       {Key: testPolicyKey(Policy{Mode: ModeProxy, ProxyURL: a.URL}), Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: a.URL}), Enabled: true},
		"b":       {Key: testPolicyKey(Policy{Mode: ModeProxy, ProxyURL: b.URL}), Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: b.URL}), Enabled: true},
		"direct":  {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true},
		"bypass":  {Key: testPolicyKey(Policy{Mode: ModeProxy, ProxyURL: b.URL, NoProxy: "logicalissuer.invalid"}), Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: b.URL, NoProxy: "logicalissuer.invalid"}), Enabled: true},
		"inherit": {Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	base := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	for _, tc := range []struct{ id, want string }{{"a", "proxy-a"}, {"b", "proxy-b"}, {"direct", "origin"}, {"bypass", "origin"}, {"inherit", "proxy-a"}} {
		ctx := managerTestContext(t, m, tc.id)
		if got := managerTestGet(t, managerTestClient(t, ctx, base), ctx, "http://logicalissuer.invalid/resource"); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.id, got, tc.want)
		}
	}
	if hitsA.Load() != 2 || hitsB.Load() != 1 || hitsOrigin.Load() != 2 {
		t.Fatalf("routing counts: a=%d b=%d origin=%d", hitsA.Load(), hitsB.Load(), hitsOrigin.Load())
	}
	if selected, err := transport.Proxy(&http.Request{URL: managerTestURL(t, "http://logicalissuer.invalid")}); err != nil || selected.String() != a.URL {
		t.Fatal("manager mutated caller proxy selector")
	}
}

func managerTestURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestManagerPreservesTLSClientFieldsAndUnchangedPool(t *testing.T) {
	var peersMu sync.Mutex
	var peers []string
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peersMu.Lock()
		peers = append(peers, r.RemoteAddr)
		peersMu.Unlock()
		fmt.Fprint(w, "tls")
	}))
	defer origin.Close()
	transport := origin.Client().Transport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	transport.TLSClientConfig.MinVersion = tls.VersionTLS12
	transport.TLSClientConfig.ServerName = "example.com"
	transport.MaxIdleConnsPerHost = 7
	var dials atomic.Int64
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(origin.URL, "https://"))
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var redirects atomic.Int64
	base := &http.Client{Transport: transport, Timeout: 2 * time.Second, Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		redirects.Add(1)
		return http.ErrUseLastResponse
	}}
	m := NewManager()
	defer m.Close()
	assignments := map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}
	if err := m.Replace(assignments); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	client := managerTestClient(t, ctx, base)
	if client == base || client.Timeout != base.Timeout || client.Jar != jar || client.CheckRedirect == nil {
		t.Fatal("client was not snapshotted with timeout, jar, and redirect policy")
	}
	if err := client.CheckRedirect(nil, nil); err != http.ErrUseLastResponse || redirects.Load() != 1 {
		t.Fatal("redirect callback lost")
	}
	if got := managerTestGet(t, client, ctx, "https://logicalissuer.invalid/first"); got != "tls" {
		t.Fatal(got)
	}
	revision := ContextRevision(ctx)
	if revision == "" {
		t.Fatal("missing binding revision")
	}
	if err := m.Replace(assignments); err != nil {
		t.Fatal(err)
	}
	next := managerTestContext(t, m, "one")
	if ContextRevision(next) != revision || ValidateContext(ctx) != nil {
		t.Fatal("unchanged replacement retired binding")
	}
	// A different client pointer with the same base transport must reuse the pool.
	other := &http.Client{Transport: transport, Timeout: time.Second}
	if got := managerTestGet(t, managerTestClient(t, next, other), next, "https://logicalissuer.invalid/second"); got != "tls" {
		t.Fatal(got)
	}
	peersMu.Lock()
	defer peersMu.Unlock()
	if len(peers) != 2 || peers[0] != peers[1] || dials.Load() != 1 {
		t.Fatalf("unchanged binding lost pool: peers=%v dials=%d", peers, dials.Load())
	}
	if base.Transport != transport || transport.MaxIdleConnsPerHost != 7 || transport.TLSClientConfig.MinVersion != tls.VersionTLS12 || transport.TLSClientConfig.ServerName != "example.com" {
		t.Fatal("caller transport changed")
	}
}

// This optional transport witness records ownership operations at the extension
// boundary, including the compiled selector passed by the manager.
type managerTestConfigurer struct {
	mu         sync.Mutex
	selectors  []func(*http.Request) (*url.URL, error)
	owned      []*managerTestOwned
	baseCalls  atomic.Int64
	baseCloses atomic.Int64
	err        error
}

func (c *managerTestConfigurer) RoundTrip(r *http.Request) (*http.Response, error) {
	c.baseCalls.Add(1)
	return managerTestResponse(r), nil
}

func (c *managerTestConfigurer) CloseIdleConnections() { c.baseCloses.Add(1) }

func (c *managerTestConfigurer) RebindProxy(selector func(*http.Request) (*url.URL, error)) (ManagedRoundTripper, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	owned := &managerTestOwned{}
	c.selectors = append(c.selectors, selector)
	c.owned = append(c.owned, owned)
	return owned, nil
}

type managerTestOwned struct {
	calls  atomic.Int64
	closes atomic.Int64
}

func (c *managerTestOwned) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls.Add(1)
	return managerTestResponse(r), nil
}

func (c *managerTestOwned) CloseIdleConnections() { c.closes.Add(1) }

func managerTestResponse(r *http.Request) *http.Response {
	if r.Body != nil {
		r.Body.Close()
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("witness")), Request: r}
}

func TestManagerCustomConfigurerCacheSnapshotsAndOwnedCleanup(t *testing.T) {
	m := NewManager()
	defer m.Close()
	p := Policy{Mode: ModeProxy, ProxyURL: "http://username:password@proxy.invalid:8080", NoProxy: "bypass.invalid"}
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(p), Plan: testPolicyPlan(p), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	if revision := ContextRevision(ctx); revision == "" || strings.Contains(revision, "username") || strings.Contains(revision, "password") || strings.Contains(revision, "proxy.invalid") {
		t.Fatal("binding revision missing or disclosed proxy configuration")
	}
	baseRT := &managerTestConfigurer{}
	for i := 0; i < 100; i++ {
		base := &http.Client{Transport: baseRT, Timeout: time.Duration(i+1) * time.Millisecond}
		client := managerTestClient(t, ctx, base)
		if client == base || client.Timeout != base.Timeout || base.Transport != baseRT {
			t.Fatal("client snapshot mutated or lost caller fields")
		}
		base.Timeout = time.Hour
		if client.Timeout != time.Duration(i+1)*time.Millisecond {
			t.Fatal("resolved client retained mutable caller client")
		}
	}
	if len(baseRT.owned) != 1 {
		t.Fatalf("cache keyed by client instead of RoundTripper: %d pools", len(baseRT.owned))
	}
	selector := baseRT.selectors[0]
	if selector == nil {
		t.Fatal("proxy mode supplied no selector")
	}
	for _, tc := range []struct {
		target string
		proxy  bool
	}{{"http://logicalissuer.invalid", true}, {"http://bypass.invalid", false}} {
		u, err := selector(&http.Request{URL: managerTestURL(t, tc.target)})
		if err != nil || (u != nil) != tc.proxy {
			t.Fatalf("compiled selector mismatch: proxy=%v err=%v", u != nil, err)
		}
	}
	oldClient := managerTestClient(t, ctx, &http.Client{Transport: baseRT})
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if baseRT.owned[0].closes.Load() != 1 || baseRT.baseCloses.Load() != 0 {
		t.Fatal("replacement did not close only owned idle pool")
	}
	managerTestRejectRequest(t, oldClient, ctx)
	if baseRT.owned[0].calls.Load() != 0 {
		t.Fatal("stale client reached retired transport")
	}
	next := managerTestContext(t, m, "one")
	managerTestClient(t, next, &http.Client{Transport: baseRT})
	if selector := baseRT.selectors[1]; selector != nil {
		u, err := selector(&http.Request{URL: managerTestURL(t, "http://logicalissuer.invalid")})
		if err != nil || u != nil {
			t.Fatal("direct override retained proxy")
		}
	}
	m.Close()
	m.Close()
	if baseRT.owned[0].closes.Load() != 1 || baseRT.owned[1].closes.Load() != 1 || baseRT.baseCloses.Load() != 0 {
		t.Fatal("Close ownership or idempotence violated")
	}
}

func TestManagerCacheBudgetRetainsExistingEntries(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	var bases []*managerTestConfigurer
	for i := 0; i < 64; i++ {
		base := &managerTestConfigurer{}
		bases = append(bases, base)
		managerTestClient(t, ctx, &http.Client{Transport: base})
	}
	extra := &managerTestConfigurer{}
	if _, err := HTTPClient(ctx, &http.Client{Transport: extra}); err == nil {
		t.Fatal("65th distinct base admitted")
	}
	if len(extra.owned) != 0 {
		t.Fatal("overflow allocated an uncacheable owned pool")
	}
	for _, base := range bases {
		managerTestClient(t, ctx, &http.Client{Transport: base})
		if len(base.owned) != 1 || base.owned[0].closes.Load() != 0 {
			t.Fatal("budget failure evicted or duplicated existing pool")
		}
	}
	m.Close()
	for _, base := range bases {
		if base.owned[0].closes.Load() != 1 {
			t.Fatal("cached pool leaked")
		}
	}
}

type managerTestUnsupported struct {
	calls  atomic.Int64
	closes atomic.Int64
}

func (r *managerTestUnsupported) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls.Add(1)
	return managerTestResponse(req), nil
}
func (r *managerTestUnsupported) CloseIdleConnections() { r.closes.Add(1) }

type managerTestNonComparable []int

func (r managerTestNonComparable) RoundTrip(req *http.Request) (*http.Response, error) {
	return managerTestResponse(req), nil
}
func (r managerTestNonComparable) RebindProxy(func(*http.Request) (*url.URL, error)) (ManagedRoundTripper, error) {
	return &managerTestOwned{}, nil
}

// The static struct type is comparable, but this value is not a safe map key.
type managerTestDynamicKey struct{ payload any }

func (r managerTestDynamicKey) RoundTrip(req *http.Request) (*http.Response, error) {
	return managerTestResponse(req), nil
}
func (r managerTestDynamicKey) RebindProxy(func(*http.Request) (*url.URL, error)) (ManagedRoundTripper, error) {
	return &managerTestOwned{}, nil
}

func TestManagerUnsupportedAndNonComparableOverridesFailWithoutPanic(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{
		"direct":  {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true},
		"proxy":   {Key: testPolicyKey(Policy{Mode: ModeProxy, ProxyURL: "http://proxy.invalid:8080"}), Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: "http://proxy.invalid:8080"}), Enabled: true},
		"inherit": {Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"direct", "proxy"} {
		ctx := managerTestContext(t, m, id)
		for _, rt := range []http.RoundTripper{&managerTestUnsupported{}, managerTestNonComparable{1}, managerTestDynamicKey{payload: []int{1}}} {
			if _, err := HTTPClient(ctx, &http.Client{Transport: rt}); !errors.Is(err, ErrUnsupportedTransport) {
				t.Fatalf("%s: unsupported override %T returned %v", id, rt, err)
			}
		}
	}
	ctx := managerTestContext(t, m, "inherit")
	caller := &managerTestUnsupported{}
	client := managerTestClient(t, ctx, &http.Client{Transport: caller})
	managerTestGet(t, client, ctx, "http://logicalissuer.invalid")
	managerTestGet(t, managerTestClient(t, ctx, &http.Client{Transport: managerTestNonComparable{1}}), ctx, "http://logicalissuer.invalid")
	managerTestGet(t, managerTestClient(t, ctx, &http.Client{Transport: managerTestDynamicKey{payload: []int{1}}}), ctx, "http://logicalissuer.invalid")
	m.Close()
	managerTestRejectRequest(t, client, ctx)
	if caller.calls.Load() != 1 || caller.closes.Load() != 0 {
		t.Fatal("inherit called retired transport or closed caller pool")
	}
}

func TestManagerBindingsRevokeOnChangeDisableRemoveAndClose(t *testing.T) {
	for _, change := range []string{"change", "disable", "remove", "close"} {
		t.Run(change, func(t *testing.T) {
			m := NewManager()
			defer m.Close()
			initial := Assignment{Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true}
			if err := m.Replace(map[string]Assignment{"one": initial}); err != nil {
				t.Fatal(err)
			}
			ctx := managerTestContext(t, m, "one")
			base := &managerTestUnsupported{}
			client := managerTestClient(t, ctx, &http.Client{Transport: base})
			oldRevision := ContextRevision(ctx)
			if oldRevision == "" || ValidateContext(ctx) != nil {
				t.Fatal("current binding invalid")
			}
			next := map[string]Assignment{}
			switch change {
			case "change":
				next["one"] = Assignment{Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}
			case "disable":
				initial.Enabled = false
				next["one"] = initial
			case "close":
				m.Close()
			}
			if change != "close" {
				if err := m.Replace(next); err != nil {
					t.Fatal(err)
				}
			}
			wantError := ErrStale
			if change == "close" {
				wantError = ErrUnavailable
			}
			if err := ValidateContext(ctx); !errors.Is(err, wantError) {
				t.Fatalf("retired context error: got %v want %v", err, wantError)
			}
			if _, err := HTTPClient(ctx, &http.Client{Transport: base}); err == nil {
				t.Fatal("stale context resolved client")
			}
			// Revocation also applies to a client resolved before replacement.
			managerTestRejectRequest(t, client, context.Background())
			if base.calls.Load() != 0 || base.closes.Load() != 0 {
				t.Fatal("retired inherit binding dispatched or closed caller transport")
			}
			if change == "change" {
				current := managerTestContext(t, m, "one")
				if ContextRevision(current) == oldRevision {
					t.Fatal("changed policy retained revision")
				}
			} else if _, err := m.Context(context.Background(), "one"); err == nil {
				t.Fatal("unavailable identity admitted")
			}
			if change != "close" {
				if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true}}); err != nil {
					t.Fatal(err)
				}
				if ValidateContext(ctx) == nil {
					t.Fatal("restoring same policy resurrected old binding")
				}
				managerTestRejectRequest(t, client, context.Background())
			}
		})
	}
}

func TestManagerEmptyMissingDisabledAndClosedFailSafe(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"disabled-secret-id": {Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: false}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "missing-secret-id", "disabled-secret-id"} {
		ctx, err := m.Context(context.Background(), id)
		if !errors.Is(err, ErrUnavailable) || ctx != nil {
			t.Fatalf("unavailable identity %q: ctx=%v err=%v", id, ctx, err)
		}
		if strings.Contains(err.Error(), "secret-id") {
			t.Fatal("identity leaked in error")
		}
	}
	if ctx, err := m.Context(nil, "missing"); err == nil || ctx != nil {
		t.Fatal("nil context did not fail closed")
	}
	m.Close()
	m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("closed manager replacement: %v", err)
	}
	if err := m.Replace(map[string]Assignment{"": {Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("closed manager validated update before rejecting lifetime: %v", err)
	}
	if ctx, err := m.Context(context.Background(), "one"); !errors.Is(err, ErrUnavailable) || ctx != nil {
		t.Fatal("closed manager admitted context")
	}
}

func TestManagerInvalidReplacementAtomicAndInputsCopied(t *testing.T) {
	m := NewManager()
	defer m.Close()
	input := map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}
	if err := m.Replace(input); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	base := &managerTestConfigurer{}
	client := managerTestClient(t, ctx, &http.Client{Transport: base})
	input["one"] = Assignment{Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: false}
	delete(input, "one")
	if ValidateContext(ctx) != nil {
		t.Fatal("manager retained mutable input map")
	}
	invalid := []map[string]Assignment{
		{"one": {Key: "disabled", Plan: Plan{BorrowBase: true}, Enabled: false}, "bad": {Key: "bad-policy", Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: "http://user:private-password@proxy.invalid:bad"}), Enabled: true}},
		{"": {Enabled: true}},
		{"bad-disabled": {Key: "bad-disabled", Plan: testPolicyPlan(Policy{Mode: Mode("unknown")}), Enabled: false}},
	}
	tooMany := make(map[string]Assignment, 65537)
	for i := 0; i < 65537; i++ {
		tooMany[fmt.Sprint(i)] = Assignment{Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}
	}
	invalid = append(invalid, tooMany)
	for _, update := range invalid {
		err := m.Replace(update)
		if err == nil {
			t.Fatal("invalid update published")
		}
		if strings.Contains(err.Error(), "private-password") || strings.Contains(err.Error(), "user:") {
			t.Fatal("replacement error leaked proxy credentials")
		}
		if ValidateContext(ctx) != nil || base.owned[0].closes.Load() != 0 {
			t.Fatal("invalid update retired current view/pool")
		}
		if got := managerTestGet(t, client, ctx, "http://logicalissuer.invalid"); got != "witness" {
			t.Fatal(got)
		}
	}
	limit := make(map[string]Assignment, 65536)
	for i := 0; i < 65536; i++ {
		limit[fmt.Sprint(i)] = Assignment{Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}
	}
	if err := m.Replace(limit); err != nil {
		t.Fatal("exact assignment limit rejected:", err)
	}
}

func TestManagerCancellationReachesRealRequest(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-time.After(3 * time.Second):
		}
	}))
	defer server.Close()
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeProxy, ProxyURL: server.URL}), Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: server.URL}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(managerTestContext(t, m, "one"))
	defer cancel()
	client := managerTestClient(t, ctx, &http.Client{Timeout: 2 * time.Second})
	done := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://logicalissuer.invalid", nil)
		if err != nil {
			done <- err
			return
		}
		resp, err := client.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not reach real proxy")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v want caller cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("request ignored cancellation")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("proxy did not observe cancellation")
	}
	managerTestRejectRequest(t, client, ctx)
}

func TestManagerRetirementAllowsActiveResponseToFinish(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "first-")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			fmt.Fprint(w, "last")
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer unblock()
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	client := managerTestClient(t, ctx, &http.Client{Timeout: 2 * time.Second})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := m.Replace(nil); err != nil {
		t.Fatal(err)
	}
	m.Close()
	unblock()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "first-last" {
		t.Fatalf("retirement interrupted active response: %q %v", body, err)
	}
	managerTestRejectRequest(t, client, ctx)
}

func TestManagerConcurrentLookupReplaceClose(t *testing.T) {
	m := NewManager()
	defer m.Close()
	assignments := map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}
	if err := m.Replace(assignments); err != nil {
		t.Fatal(err)
	}
	base := &managerTestConfigurer{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 100; i++ {
				ctx, err := m.Context(context.Background(), "one")
				if err != nil {
					continue
				}
				_ = ValidateContext(ctx)
				_ = ContextRevision(ctx)
				client, err := HTTPClient(ctx, &http.Client{Transport: base})
				if err != nil {
					continue
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://logicalissuer.invalid", nil)
				if err != nil {
					t.Error(err)
					return
				}
				resp, _ := client.Do(req)
				if resp != nil {
					resp.Body.Close()
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 100; i++ {
			_ = m.Replace(assignments)
			_ = m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true}})
			if i == 50 {
				m.Close()
			}
		}
	}()
	close(start)
	wg.Wait()
	m.Close()
	base.mu.Lock()
	defer base.mu.Unlock()
	for _, owned := range base.owned {
		if owned.closes.Load() != 1 {
			t.Fatal("concurrent retirement leaked or double-closed owned pool")
		}
	}
	if base.baseCloses.Load() != 0 {
		t.Fatal("concurrent retirement closed caller transport")
	}
}

func TestManagerDefaultBaseStableAcrossShortLivedClients(t *testing.T) {
	var mu sync.Mutex
	peers := make(map[string]bool)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		peers[r.RemoteAddr] = true
		mu.Unlock()
		fmt.Fprint(w, "default")
	}))
	defer server.Close()
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	for i := 0; i < 65; i++ {
		var base *http.Client
		if i != 0 {
			base = &http.Client{Timeout: 2 * time.Second}
		}
		client := managerTestClient(t, ctx, base)
		bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
		got := managerTestGet(t, client, bounded, server.URL)
		cancel()
		if got != "default" {
			t.Fatal(got)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(peers) != 1 {
		t.Fatalf("default base did not retain one pool: %d connections", len(peers))
	}
}

func TestManagerSameBaseIsOwnedSeparatelyByEachBinding(t *testing.T) {
	m := NewManager()
	defer m.Close()
	assignment := Assignment{Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}
	if err := m.Replace(map[string]Assignment{"a": assignment, "b": assignment}); err != nil {
		t.Fatal(err)
	}
	base := &managerTestConfigurer{}
	a := managerTestContext(t, m, "a")
	b := managerTestContext(t, m, "b")
	clientA := managerTestClient(t, a, &http.Client{Transport: base})
	clientB := managerTestClient(t, b, &http.Client{Transport: base})
	if len(base.owned) != 2 {
		t.Fatal("different identities shared owned pool")
	}
	if err := m.Replace(map[string]Assignment{"b": assignment}); err != nil {
		t.Fatal(err)
	}
	managerTestRejectRequest(t, clientA, a)
	if got := managerTestGet(t, clientB, b, "http://logicalissuer.invalid"); got != "witness" {
		t.Fatal(got)
	}
	if base.owned[0].closes.Load() != 1 || base.owned[1].closes.Load() != 0 {
		t.Fatal("removal retired unrelated binding pool")
	}
}

func TestManagerConfigurerFailureCannotFallThroughToCallerTransport(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeProxy, ProxyURL: "http://user:private-password@proxy.invalid:8080"}), Plan: testPolicyPlan(Policy{Mode: ModeProxy, ProxyURL: "http://user:private-password@proxy.invalid:8080"}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	base := &managerTestConfigurer{err: errors.New("failed http://user:private-password@proxy.invalid:8080")}
	client, err := HTTPClient(ctx, &http.Client{Transport: base})
	if err == nil || client != nil {
		t.Fatal("failed custom override resolved a fallback client")
	}
	if strings.Contains(err.Error(), "private-password") || strings.Contains(err.Error(), "user:") {
		t.Fatal("custom transport error exposed credentials")
	}
	if base.baseCalls.Load() != 0 || base.baseCloses.Load() != 0 {
		t.Fatal("custom override failure used or closed caller transport")
	}
}

func TestManagerCancelledBindingRejectsBeforeDispatch(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	parent := managerTestContext(t, m, "one")
	base := &managerTestUnsupported{}
	client := managerTestClient(t, parent, &http.Client{Transport: base})
	ctx, cancel := context.WithCancel(parent)
	cancel()
	if err := ValidateContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("validation ignored caller cancellation: %v", err)
	}
	managerTestRejectRequest(t, client, ctx)
	if base.calls.Load() != 0 {
		t.Fatal("cancelled request dispatched")
	}
}

type managerTestBadConfigurer struct {
	result string
	closes atomic.Int64
}

func (c *managerTestBadConfigurer) RoundTrip(r *http.Request) (*http.Response, error) {
	return managerTestResponse(r), nil
}
func (c *managerTestBadConfigurer) CloseIdleConnections() { c.closes.Add(1) }
func (c *managerTestBadConfigurer) RebindProxy(func(*http.Request) (*url.URL, error)) (ManagedRoundTripper, error) {
	switch c.result {
	case "self":
		return c, nil
	case "typed-nil":
		return (*managerTestOwned)(nil), nil
	default:
		return nil, nil
	}
}

func TestManagerRejectsNilAndCallerOwnedCustomResults(t *testing.T) {
	for _, result := range []string{"nil", "typed-nil", "self"} {
		t.Run(result, func(t *testing.T) {
			m := NewManager()
			defer m.Close()
			if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			ctx := managerTestContext(t, m, "one")
			base := &managerTestBadConfigurer{result: result}
			if client, err := HTTPClient(ctx, &http.Client{Transport: base}); !errors.Is(err, ErrUnsupportedTransport) || client != nil {
				t.Fatal("invalid owned transport accepted")
			}
			m.Close()
			if base.closes.Load() != 0 {
				t.Fatal("invalid custom result closed caller transport")
			}
		})
	}
}

func TestManagerTypedNilBaseFailsSafely(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{
		"direct":  {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true},
		"inherit": {Key: testPolicyKey(Policy{Mode: ModeInherit}), Plan: testPolicyPlan(Policy{Mode: ModeInherit}), Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"direct", "inherit"} {
		ctx := managerTestContext(t, m, id)
		for _, rt := range []http.RoundTripper{(*http.Transport)(nil), (*managerTestConfigurer)(nil)} {
			if client, err := HTTPClient(ctx, &http.Client{Transport: rt}); !errors.Is(err, ErrUnsupportedTransport) || client != nil {
				t.Fatalf("%s: typed nil %T accepted", id, rt)
			}
		}
	}
}

func TestManagerDeadlineErrorsRetainCallerIdentity(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	parent := managerTestContext(t, m, "one")
	base := &managerTestUnsupported{}
	client := managerTestClient(t, parent, &http.Client{Transport: base})
	ctx, cancel := context.WithDeadline(parent, time.Now().Add(-time.Second))
	defer cancel()
	if err := ValidateContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("validation lost caller deadline: %v", err)
	}
	if _, err := m.Context(ctx, "one"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("binding selection lost caller deadline: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://logicalissuer.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) || base.calls.Load() != 0 {
		t.Fatalf("dispatch lost caller deadline or reached base: %v", err)
	}
}

type managerTestCountingBody struct {
	reader *strings.Reader
	reads  atomic.Int64
	closes atomic.Int64
}

func (b *managerTestCountingBody) Read(p []byte) (int, error) {
	b.reads.Add(1)
	return b.reader.Read(p)
}
func (b *managerTestCountingBody) Close() error { b.closes.Add(1); return nil }

func TestManagerGuardClosesOnlyRejectedRequestBody(t *testing.T) {
	for _, mode := range []Mode{ModeInherit, ModeDirect} {
		for _, rejection := range []string{"stale", "cancelled", "deadline", "closed"} {
			t.Run(string(mode)+"/"+rejection, func(t *testing.T) {
				m := NewManager()
				defer m.Close()
				if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: mode}), Plan: testPolicyPlan(Policy{Mode: mode}), Enabled: true}}); err != nil {
					t.Fatal(err)
				}
				ctx := managerTestContext(t, m, "one")
				base := &managerTestConfigurer{}
				client := managerTestClient(t, ctx, &http.Client{Transport: base})
				body := &managerTestCountingBody{reader: strings.NewReader("payload")}
				wantError := ErrStale
				switch rejection {
				case "stale":
					if err := m.Replace(nil); err != nil {
						t.Fatal(err)
					}
				case "closed":
					m.Close()
					wantError = ErrUnavailable
				case "cancelled":
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
					wantError = context.Canceled
				case "deadline":
					var cancel context.CancelFunc
					ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
					defer cancel()
					wantError = context.DeadlineExceeded
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://logicalissuer.invalid", body)
				if err != nil {
					t.Fatal(err)
				}
				// Invoke the selected client's transport directly so net/http cannot
				// hide a missing Close in the manager's RoundTripper contract.
				resp, err := client.Transport.RoundTrip(req)
				if resp != nil {
					resp.Body.Close()
				}
				if !errors.Is(err, wantError) {
					t.Fatalf("guard error: got %v want %v", err, wantError)
				}
				if body.closes.Load() != 1 || body.reads.Load() != 0 {
					t.Fatalf("rejected body: closes=%d reads=%d", body.closes.Load(), body.reads.Load())
				}
				if base.baseCalls.Load() != 0 {
					t.Fatal("guard dispatched rejected inherited request")
				}
				for _, owned := range base.owned {
					if owned.calls.Load() != 0 {
						t.Fatal("guard dispatched rejected owned request")
					}
				}
			})
		}
	}
}

func TestManagerGuardLeavesAdmittedBodyClosureToTransport(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{}), Plan: testPolicyPlan(Policy{}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	base := &managerTestConfigurer{}
	client := managerTestClient(t, ctx, &http.Client{Transport: base})
	body := &managerTestCountingBody{reader: strings.NewReader("payload")}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://logicalissuer.invalid", body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if body.closes.Load() != 1 || base.baseCalls.Load() != 1 {
		t.Fatal("guard duplicated admitted body closure or skipped upstream")
	}
}

func TestManagerNestedClientResolutionReusesOwnedTransport(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(Policy{Mode: ModeDirect}), Plan: testPolicyPlan(Policy{Mode: ModeDirect}), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx := managerTestContext(t, m, "one")
	base := &managerTestConfigurer{}
	selected := managerTestClient(t, ctx, &http.Client{Transport: base, Timeout: time.Second})
	originalRT := selected.Transport
	for i := 0; i < 100; i++ {
		nested := managerTestClient(t, ctx, selected)
		if nested == selected || nested.Transport != originalRT || nested.Timeout != selected.Timeout {
			t.Fatal("nested resolution did not snapshot client and reuse transport")
		}
		nested.Timeout = 2 * time.Second
		if selected.Timeout != time.Second {
			t.Fatal("nested resolution mutated source client")
		}
		nested.Timeout = time.Second
		if got := managerTestGet(t, nested, ctx, "http://logicalissuer.invalid"); got != "witness" {
			t.Fatal(got)
		}
		selected = nested
	}
	if len(base.owned) != 1 || base.owned[0].calls.Load() != 100 || base.baseCalls.Load() != 0 {
		t.Fatal("nested resolution allocated pools or bypassed selected transport")
	}
	m.Close()
	if base.owned[0].closes.Load() != 1 || base.baseCloses.Load() != 0 {
		t.Fatal("nested resolution changed transport ownership")
	}
}

func TestManagerNestedClientResolutionRetainsRealPool(t *testing.T) {
	for _, mode := range []Mode{ModeInherit, ModeDirect, ModeProxy} {
		t.Run(string(mode), func(t *testing.T) {
			var hits atomic.Int64
			var mu sync.Mutex
			peers := make(map[string]bool)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				mu.Lock()
				peers[r.RemoteAddr] = true
				mu.Unlock()
				if (mode == ModeProxy) != r.URL.IsAbs() {
					t.Error("nested client changed proxy routing")
				}
				fmt.Fprint(w, "nested")
			}))
			defer server.Close()
			transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(server.URL, "http://"))
			}}
			defer transport.CloseIdleConnections()
			policy := Policy{Mode: mode}
			if mode == ModeProxy {
				policy.ProxyURL = server.URL
			}
			m := NewManager()
			defer m.Close()
			if err := m.Replace(map[string]Assignment{"one": {Key: testPolicyKey(policy), Plan: testPolicyPlan(policy), Enabled: true}}); err != nil {
				t.Fatal(err)
			}
			ctx := managerTestContext(t, m, "one")
			client := managerTestClient(t, ctx, &http.Client{Transport: transport, Timeout: 2 * time.Second})
			originalRT := client.Transport
			for i := 0; i < 3; i++ {
				client = managerTestClient(t, ctx, client)
				if client.Transport != originalRT {
					t.Fatal("nested getter changed selected transport")
				}
				if got := managerTestGet(t, client, ctx, "http://logicalissuer.invalid"); got != "nested" {
					t.Fatal(got)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if hits.Load() != 3 || len(peers) != 1 {
				t.Fatalf("nested getter lost real pool: hits=%d peers=%d", hits.Load(), len(peers))
			}
		})
	}
}

func TestManagerClientFromDifferentBindingCannotBorrowPool(t *testing.T) {
	for _, mode := range []Mode{ModeInherit, ModeDirect, ModeProxy} {
		t.Run(string(mode), func(t *testing.T) {
			m := NewManager()
			defer m.Close()
			policy := Policy{Mode: mode}
			if mode == ModeProxy {
				policy.ProxyURL = "http://proxy.invalid:8080"
			}
			assignment := Assignment{Key: testPolicyKey(policy), Plan: testPolicyPlan(policy), Enabled: true}
			if err := m.Replace(map[string]Assignment{"a": assignment, "b": assignment}); err != nil {
				t.Fatal(err)
			}
			a := managerTestContext(t, m, "a")
			b := managerTestContext(t, m, "b")
			base := &managerTestConfigurer{}
			selectedA := managerTestClient(t, a, &http.Client{Transport: base})
			client, err := HTTPClient(b, selectedA)
			if client != nil || (!errors.Is(err, ErrStale) && !errors.Is(err, ErrUnsupportedTransport)) {
				t.Fatalf("different binding reused selected client: %v", err)
			}
			if err := m.Replace(map[string]Assignment{"b": assignment}); err != nil {
				t.Fatal(err)
			}
			client, err = HTTPClient(b, selectedA)
			if client != nil || (!errors.Is(err, ErrStale) && !errors.Is(err, ErrUnsupportedTransport)) {
				t.Fatalf("retired binding pool borrowed: %v", err)
			}
			if base.baseCalls.Load() != 0 {
				t.Fatal("different binding called inherited base")
			}
			for _, owned := range base.owned {
				if owned.calls.Load() != 0 {
					t.Fatal("different binding reached owned pool")
				}
			}
		})
	}
}
