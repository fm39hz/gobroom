package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Exercise the real HTTPTransport and lease guard; replace only network I/O
// when counting rejected dispatches or observing request context/body lifetime.
func followupTestClient(fn leaseHTTPRoundTrip) *http.Client {
	return &http.Client{Transport: fn}
}

func followupTestResponse(r *http.Request, text string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text)), Request: r}
}

func followupTestSubmit(t *testing.T, ctx context.Context, lease *CredentialLease, scope CredentialLeaseScope, client *http.Client, initial UpstreamRequest, policy HTTPFollowupPolicy) *HTTPFollowups {
	t.Helper()
	response, err := lease.GuardTransport(scope, HTTPTransport{Client: client, Followups: &policy}).Execute(ctx, initial)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if response.Body != nil {
		_ = response.Body.Close()
	}
	if response.Followups == nil {
		t.Fatal("guarded opted-in submit returned no followup capability")
	}
	return response.Followups
}

func followupTestRead(t *testing.T, f *HTTPFollowups, request UpstreamRequest) UpstreamResponse {
	t.Helper()
	response, err := f.Execute(context.Background(), request)
	if err != nil {
		t.Fatalf("followup %s: %v", request.URL, err)
	}
	if response.Body == nil {
		t.Fatal("followup returned no body")
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		_ = response.Body.Close()
		t.Fatalf("read followup: %v", err)
	}
	_ = response.Body.Close()
	return response
}

func TestHTTPFollowupsOptInAndAuthority(t *testing.T) {
	var sends atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		sends.Add(1)
		return followupTestResponse(r, "accepted"), nil
	})
	response, err := (HTTPTransport{Client: client}).Execute(context.Background(), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"})
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.Followups != nil || sends.Load() != 1 {
		t.Fatal("nil policy changed the ordinary single-dispatch path")
	}
	body := &leaseTestBody{Reader: strings.NewReader("submit")}
	_, err = (HTTPTransport{Client: client, Followups: &HTTPFollowupPolicy{}}).Execute(context.Background(), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Body: body})
	if err == nil || sends.Load() != 1 || !body.closed.Load() {
		t.Fatalf("missing authority: err=%v sends=%d bodyClosed=%v", err, sends.Load(), body.closed.Load())
	}
	if _, err := newHTTPFollowups(context.Background(), client, UpstreamRequest{URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{}); err == nil {
		t.Fatal("constructor minted authority from an unguarded context")
	}
}

func TestHTTPFollowupsInvalidPolicyFailsBeforeSubmitAndClosesBody(t *testing.T) {
	origins := make([]string, 33)
	headers := make([]string, 33)
	for i := range origins {
		origins[i] = fmt.Sprintf("https://host%d.invalid", i)
		headers[i] = fmt.Sprintf("X-Selected-%d", i)
	}
	cases := map[string]HTTPFollowupPolicy{
		"negative requests":     {MaxRequests: -1},
		"too many requests":     {MaxRequests: 1025},
		"negative bytes":        {MaxResponseBytes: -1},
		"too many bytes":        {MaxResponseBytes: 8*1024*1024 + 1},
		"too many origins":      {AllowedOrigins: origins},
		"too many headers":      {ForwardHeaders: headers},
		"relative origin":       {AllowedOrigins: []string{"//other.invalid"}},
		"non HTTP origin":       {AllowedOrigins: []string{"file:///tmp/result"}},
		"origin userinfo":       {AllowedOrigins: []string{"https://user:secret@other.invalid"}},
		"origin path":           {AllowedOrigins: []string{"https://other.invalid/jobs"}},
		"origin query":          {AllowedOrigins: []string{"https://other.invalid?secret=value"}},
		"origin fragment":       {AllowedOrigins: []string{"https://other.invalid#fragment"}},
		"origin missing host":   {AllowedOrigins: []string{"https:///jobs"}},
		"origin bad port":       {AllowedOrigins: []string{"https://other.invalid:99999"}},
		"origin empty port":     {AllowedOrigins: []string{"https://other.invalid:"}},
		"origin malformed IPv6": {AllowedOrigins: []string{"https://[::1"}},
		"empty header":          {ForwardHeaders: []string{""}},
		"invalid header":        {ForwardHeaders: []string{"X-Bad\r\nInjected"}},
		"duplicate header":      {ForwardHeaders: []string{"Authorization", "authorization"}},
	}
	for _, name := range []string{"Set-Cookie", "Host", "Connection", "Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate", "Keep-Alive", "Transfer-Encoding", "Content-Length", "Trailer", "Upgrade", "Te"} {
		cases["routing or hop header "+name] = HTTPFollowupPolicy{ForwardHeaders: []string{name}}
	}
	for name, policy := range cases {
		t.Run(name, func(t *testing.T) {
			lease, scope, _ := newLeaseFixture(t, nil, nil)
			defer lease.Release()
			var sends atomic.Int32
			client := followupTestClient(func(r *http.Request) (*http.Response, error) {
				sends.Add(1)
				return followupTestResponse(r, "accepted"), nil
			})
			body := &leaseTestBody{Reader: strings.NewReader("business operation")}
			_, err := lease.GuardTransport(scope, HTTPTransport{Client: client, Followups: &policy}).Execute(context.Background(), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Body: body})
			if err == nil || sends.Load() != 0 || !body.closed.Load() {
				t.Fatalf("invalid policy: err=%v sends=%d bodyClosed=%v", err, sends.Load(), body.closed.Load())
			}
		})
	}
}

func TestHTTPFollowupsExplicitSessionHeadersRemainOriginBound(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var sends atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		sends.Add(1)
		cookie, mediaType := "session=selected", "application/json"
		if r.URL.Path == "/override" {
			cookie, mediaType = "session=override", "text/plain"
		}
		if r.Method == http.MethodGet && (r.Header.Get("Cookie") != cookie || r.Header.Get("Content-Type") != mediaType) {
			t.Errorf("explicit provider session headers lost: %v", r.Header)
		}
		return followupTestResponse(r, "ok"), nil
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client,
		UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Headers: http.Header{"Cookie": {"session=selected"}, "Content-Type": {"application/json"}}},
		HTTPFollowupPolicy{ForwardHeaders: []string{"Cookie", "Content-Type"}})
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/override", Headers: http.Header{"Cookie": {"session=override"}, "Content-Type": {"text/plain"}}})
	if _, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://unapproved.invalid/poll"}); err == nil || sends.Load() != 3 {
		t.Fatal("explicit session headers expanded origin authority")
	}
}

func TestHTTPFollowupsExactOriginsAndReadMethods(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var sends atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		sends.Add(1)
		return followupTestResponse(r, "result"), nil
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://ISSUER.invalid:443/submit"}, HTTPFollowupPolicy{AllowedOrigins: []string{"https://results.invalid:8443", "https://[::1]:443"}})
	for _, target := range []string{"https://issuer.invalid/poll?job=one", "https://ISSUER.invalid:443/result", "https://results.invalid:8443/result", "https://[::1]/result"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			followupTestRead(t, f, UpstreamRequest{Method: method, URL: target})
		}
	}
	before := sends.Load()
	for _, target := range []string{
		"https://issuer.invalid:444/poll", "https://issuer.invalid.evil/poll", "https://sub.issuer.invalid/poll",
		"https://results.invalid/poll", "http://issuer.invalid/poll", "https://outside.invalid/poll",
		"https://user:secret@issuer.invalid/poll", "https://issuer.invalid/poll#fragment", "/poll", "file:///tmp/result",
		"https://issuer.invalid:/poll", "https://issuer.invalid:99999/poll", "https:///poll",
		"https://::1:443/poll", "https://[127.0.0.1]/poll",
	} {
		body := &leaseTestBody{Reader: strings.NewReader("must close")}
		_, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: target, Headers: http.Header{"Authorization": {"caller-secret"}}, Body: body})
		if err == nil || sends.Load() != before || !body.closed.Load() {
			t.Fatalf("unapproved target %q: err=%v sends=%d bodyClosed=%v", target, err, sends.Load(), body.closed.Load())
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodConnect, http.MethodOptions} {
		body := &leaseTestBody{Reader: strings.NewReader("mutation")}
		_, err := f.Execute(context.Background(), UpstreamRequest{Method: method, URL: "https://issuer.invalid/poll", Body: body})
		if err == nil || sends.Load() != before || !body.closed.Load() {
			t.Fatalf("method %s: err=%v sends=%d bodyClosed=%v", method, err, sends.Load(), body.closed.Load())
		}
	}
}

func TestHTTPFollowupsExplicitOriginCannotAuthorizeHTTPSDowngrade(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var insecure atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == "http" {
			insecure.Add(1)
		}
		return followupTestResponse(r, "accepted"), nil
	})
	policy := HTTPFollowupPolicy{AllowedOrigins: []string{"http://results.invalid"}, ForwardHeaders: []string{"Authorization"}}
	response, err := lease.GuardTransport(scope, HTTPTransport{Client: client, Followups: &policy}).Execute(context.Background(), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Headers: http.Header{"Authorization": {"secret"}}})
	// Rejecting downgrade configuration before submit is also fail-closed.
	if err == nil {
		_ = response.Body.Close()
		if response.Followups == nil {
			t.Fatal("enabled capability missing")
		}
		if got, err := response.Followups.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "http://results.invalid/result"}); err == nil {
			_ = got.Body.Close()
			t.Fatal("explicit origin allowed HTTPS credential downgrade")
		}
	}
	if insecure.Load() != 0 {
		t.Fatal("downgrade reached transport")
	}
}

func TestHTTPFollowupsSnapshotsSelectedHeadersPolicyAndClient(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var seen []http.Header
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost {
			seen = append(seen, r.Header.Clone())
			// A transport may change its owned request, never the caller's map.
			r.Header.Set("X-Caller", "transport-mutated")
		}
		return followupTestResponse(r, "ok"), nil
	})
	initialHeaders := http.Header{"Authorization": {"initial-secret"}, "X-Selected": {"original"}, "Cookie": {"private-cookie"}, "X-Private": {"private-header"}}
	policy := HTTPFollowupPolicy{AllowedOrigins: []string{"https://results.invalid"}, ForwardHeaders: []string{"Authorization", "X-Selected"}, MaxRequests: 3, MaxResponseBytes: 32}
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Headers: initialHeaders}, policy)
	initialHeaders.Set("Authorization", "mutated-secret")
	initialHeaders.Set("X-Selected", "mutated")
	policy.AllowedOrigins[0] = "https://evil.invalid"
	policy.ForwardHeaders[0] = "Cookie"
	client.Transport = leaseHTTPRoundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("mutated client used") })
	client.Timeout = time.Nanosecond
	caller := http.Header{"authorization": {"fresh-signature"}, "X-Caller": {"caller"}}
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://results.invalid/result", Headers: caller})
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	if len(seen) != 2 || seen[0].Get("Authorization") != "fresh-signature" || seen[1].Get("Authorization") != "initial-secret" || seen[0].Get("X-Selected") != "original" {
		t.Fatalf("selected/overridden headers = %#v", seen)
	}
	for _, headers := range seen {
		if headers.Get("Cookie") != "" || headers.Get("X-Private") != "" {
			t.Fatalf("unselected submit credentials leaked: %#v", headers)
		}
	}
	if caller.Get("X-Caller") != "caller" || caller["authorization"][0] != "fresh-signature" {
		t.Fatal("followup aliased or changed caller headers")
	}
	if _, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://evil.invalid/poll"}); err == nil {
		t.Fatal("caller mutation expanded approved origins")
	}
}

func TestHTTPFollowupsNoHeadersInheritedByDefault(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && (r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "") {
			t.Error("default policy inherited submit credentials")
		}
		return followupTestResponse(r, "ok"), nil
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Headers: http.Header{"Authorization": {"secret"}, "Cookie": {"private"}}}, HTTPFollowupPolicy{})
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
}

func TestHTTPFollowupsRetainConfiguredProxyAndRefuseRedirects(t *testing.T) {
	var methodsMu sync.Mutex
	var methods []string
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		_, _ = io.WriteString(w, "must not follow")
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methodsMu.Lock()
		methods = append(methods, r.Method+" "+r.URL.Host+r.URL.Path)
		methodsMu.Unlock()
		if r.URL.Path == "/poll" {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "accepted")
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	network := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer network.CloseIdleConnections()
	var redirectHook atomic.Int32
	client := &http.Client{Transport: network, CheckRedirect: func(*http.Request, []*http.Request) error { redirectHook.Add(1); return nil }}
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "http://provider.invalid/submit"}, HTTPFollowupPolicy{})
	response := followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "http://provider.invalid/poll"})
	methodsMu.Lock()
	got := strings.Join(methods, ",")
	methodsMu.Unlock()
	if response.Status != http.StatusFound || got != "POST provider.invalid/submit,GET provider.invalid/poll" || redirected.Load() != 0 || redirectHook.Load() != 0 {
		t.Fatalf("proxy/redirect behavior: status=%d requests=%s redirected=%d hook=%d", response.Status, got, redirected.Load(), redirectHook.Load())
	}
}

func TestHTTPFollowupsFenceEveryDispatch(t *testing.T) {
	for _, failure := range []string{"revoked", "owner replaced", "released", "scope mismatch"} {
		t.Run(failure, func(t *testing.T) {
			var invalid atomic.Bool
			lease, scope, _ := newLeaseFixture(t, func(context.Context) error {
				if invalid.Load() {
					return errors.New(failure)
				}
				return nil
			}, nil)
			defer lease.Release()
			var sends atomic.Int32
			client := followupTestClient(func(r *http.Request) (*http.Response, error) {
				sends.Add(1)
				return followupTestResponse(r, "ok"), nil
			})
			f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
			followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
			if failure == "released" {
				lease.Release()
			} else if failure == "scope mismatch" {
				wrong := scope
				wrong.ConnectionID = "different-owner"
				ctx := context.WithValue(context.Background(), credentialHTTPAuthorityKey{}, credentialHTTPAuthority{lease: lease, scope: wrong})
				candidate, err := newHTTPFollowups(ctx, client, UpstreamRequest{URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
				if err != nil {
					return // Constructor may fence invalid authority eagerly.
				}
				f = candidate
			} else {
				invalid.Store(true)
			}
			body := &leaseTestBody{Reader: strings.NewReader("must close")}
			_, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll", Body: body})
			if err == nil || sends.Load() != 2 || !body.closed.Load() {
				t.Fatalf("lost authority: err=%v sends=%d bodyClosed=%v", err, sends.Load(), body.closed.Load())
			}
		})
	}
}

func TestHTTPFollowupsExpiryPreventsLaterDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, credential := leaseFixture()
		lease, err := NewCredentialLease(scope, credential, time.Now().Add(time.Second), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()
		var sends atomic.Int32
		client := followupTestClient(func(r *http.Request) (*http.Response, error) {
			sends.Add(1)
			return followupTestResponse(r, "ok"), nil
		})
		f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
		time.Sleep(2 * time.Second)
		if _, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"}); err == nil || sends.Load() != 1 {
			t.Fatalf("expired capability dispatched: err=%v sends=%d", err, sends.Load())
		}
	})
}

func TestHTTPFollowupsConcurrentBudgetSharedWithReturnedCapability(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var gets atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		return followupTestResponse(r, "ok"), nil
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{MaxRequests: 7})
	first := followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	if first.Followups == nil {
		t.Fatal("followup response lost shared capability")
	}
	var successes atomic.Int32
	var group sync.WaitGroup
	copied := *f
	for i := 0; i < 32; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			capability := f
			if i%2 == 0 {
				capability = first.Followups
			}
			if i%3 == 0 {
				capability = &copied
			}
			response, err := capability.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
			if err == nil {
				successes.Add(1)
				_ = response.Body.Close()
			}
		}(i)
	}
	group.Wait()
	if gets.Load() != 7 || successes.Load() != 6 {
		t.Fatalf("shared budget: network GETs=%d successful concurrent calls=%d", gets.Load(), successes.Load())
	}
	body := &leaseTestBody{Reader: strings.NewReader("budget rejected")}
	if _, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll", Body: body}); err == nil || !body.closed.Load() {
		t.Fatalf("budget rejection did not close request body: err=%v closed=%v", err, body.closed.Load())
	}
}

func TestHTTPFollowupsDefaultRequestBudgetIs64(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var gets atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		return followupTestResponse(r, "ok"), nil
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
	for i := 0; i < 64; i++ {
		followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	}
	if _, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"}); err == nil || gets.Load() != 64 {
		t.Fatalf("default budget: err=%v GETs=%d", err, gets.Load())
	}
}

func TestHTTPFollowupsResponseReadLimitsAndClosePropagation(t *testing.T) {
	for _, test := range []struct {
		name      string
		limit     int64
		size      int
		wantError bool
	}{
		{"exact custom", 8, 8, false}, {"excess custom", 8, 9, true},
		{"exact default", 0, 1024 * 1024, false}, {"excess default", 0, 1024*1024 + 1, true},
		{"maximum accepted", 8 * 1024 * 1024, 8 * 1024 * 1024, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			lease, scope, _ := newLeaseFixture(t, nil, nil)
			defer lease.Release()
			body := &leaseTestBody{Reader: strings.NewReader(strings.Repeat("x", test.size))}
			client := followupTestClient(func(r *http.Request) (*http.Response, error) {
				response := followupTestResponse(r, "accepted")
				if r.Method == http.MethodGet {
					response.Body = body
				}
				return response, nil
			})
			f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{MaxResponseBytes: test.limit})
			response, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
			if err != nil {
				t.Fatal(err)
			}
			data, readErr := io.ReadAll(response.Body)
			_ = response.Body.Close()
			limit := test.limit
			if limit == 0 {
				limit = 1024 * 1024
			}
			if (readErr != nil) != test.wantError || int64(len(data)) > limit || (!test.wantError && len(data) != test.size) || !body.closed.Load() {
				t.Fatalf("read bound: bytes=%d err=%v closed=%v", len(data), readErr, body.closed.Load())
			}
		})
	}
}

func TestHTTPFollowupsKeepBothContextsUntilBodyClose(t *testing.T) {
	for _, cancelWhich := range []string{"owner", "caller", "body close"} {
		t.Run(cancelWhich, func(t *testing.T) {
			owner, cancelOwner := context.WithCancel(context.Background())
			defer cancelOwner()
			caller, cancelCaller := context.WithCancel(context.Background())
			defer cancelCaller()
			lease, scope, _ := newLeaseFixture(t, nil, nil)
			defer lease.Release()
			var dispatched context.Context
			client := followupTestClient(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					dispatched = r.Context()
				}
				return followupTestResponse(r, "ok"), nil
			})
			f := followupTestSubmit(t, owner, lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
			response, err := f.Execute(caller, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if dispatched == nil || dispatched.Err() != nil {
				t.Fatal("followup context canceled before response body was closed")
			}
			switch cancelWhich {
			case "owner":
				cancelOwner()
			case "caller":
				cancelCaller()
			case "body close":
				_ = response.Body.Close()
			}
			select {
			case <-dispatched.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("response body retained context after cancellation/close")
			}
			if owner.Err() != nil && cancelWhich != "owner" {
				t.Fatal("followup cleanup canceled owner")
			}
			if caller.Err() != nil && cancelWhich != "caller" {
				t.Fatal("followup cleanup canceled caller")
			}
			if cancelWhich == "body close" {
				followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll-again"})
			}
		})
	}
}

func TestHTTPFollowupsCanceledOwnerOrCallerCannotDispatch(t *testing.T) {
	for _, which := range []string{"owner", "caller"} {
		t.Run(which, func(t *testing.T) {
			owner, cancelOwner := context.WithCancel(context.Background())
			defer cancelOwner()
			caller, cancelCaller := context.WithCancel(context.Background())
			defer cancelCaller()
			lease, scope, _ := newLeaseFixture(t, nil, nil)
			defer lease.Release()
			var sends atomic.Int32
			client := followupTestClient(func(r *http.Request) (*http.Response, error) { sends.Add(1); return followupTestResponse(r, "ok"), nil })
			f := followupTestSubmit(t, owner, lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
			if which == "owner" {
				cancelOwner()
			} else {
				cancelCaller()
			}
			body := &leaseTestBody{Reader: strings.NewReader("must close")}
			_, err := f.Execute(caller, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll", Body: body})
			if err == nil || sends.Load() != 1 || !body.closed.Load() {
				t.Fatalf("canceled %s: err=%v sends=%d bodyClosed=%v", which, err, sends.Load(), body.closed.Load())
			}
		})
	}
}

func TestHTTPFollowupsOwnerDeadlineAndClientTimeoutRemainEffective(t *testing.T) {
	for _, which := range []string{"owner deadline", "client timeout"} {
		t.Run(which, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				owner := context.Background()
				if which == "owner deadline" {
					var cancel context.CancelFunc
					owner, cancel = context.WithTimeout(owner, time.Second)
					defer cancel()
				}
				lease, scope, _ := newLeaseFixture(t, nil, nil)
				defer lease.Release()
				client := followupTestClient(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodPost {
						return followupTestResponse(r, "accepted"), nil
					}
					<-r.Context().Done()
					return nil, r.Context().Err()
				})
				if which == "client timeout" {
					client.Timeout = time.Second
				}
				f := followupTestSubmit(t, owner, lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
				client.Timeout = 30 * time.Second
				start := time.Now()
				_, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
				if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
					t.Fatalf("%s escaped: elapsed=%v err=%v", which, time.Since(start), err)
				}
			})
		})
	}
}

func TestHTTPFollowupsFailureClosesBodyAndDoesNotRetry(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var sends atomic.Int32
	var dispatched context.Context
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		sends.Add(1)
		if r.Method == http.MethodPost {
			return followupTestResponse(r, "accepted"), nil
		}
		dispatched = r.Context()
		// Match RoundTripper's ownership contract even on a network failure.
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errors.New("network failed after dispatch")
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{MaxRequests: 1})
	body := &leaseTestBody{Reader: strings.NewReader("read body")}
	_, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll", Body: body})
	if err == nil || !body.closed.Load() || sends.Load() != 2 {
		t.Fatalf("failed dispatch: err=%v closed=%v sends=%d", err, body.closed.Load(), sends.Load())
	}
	select {
	case <-dispatched.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("failed dispatch retained derived context")
	}
	if _, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"}); err == nil || sends.Load() != 2 {
		t.Fatal("network failure reset budget or retried accepted submission")
	}
}

func TestHTTPFollowupsRuntimeCapabilityDoesNotSerialize(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	f := followupTestSubmit(t, context.Background(), lease, scope, followupTestClient(func(r *http.Request) (*http.Response, error) { return followupTestResponse(r, "ok"), nil }), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit", Headers: http.Header{"Authorization": {"secret-marker"}}}, HTTPFollowupPolicy{ForwardHeaders: []string{"Authorization"}})
	data, err := json.Marshal(UpstreamResponse{Followups: f})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		if strings.EqualFold(name, "followups") {
			t.Fatal("runtime capability serialized in upstream response")
		}
	}
	data, err = json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret-marker") || strings.Contains(string(data), "issuer.invalid") || strings.Contains(string(data), "connection-a") {
		t.Fatalf("capability serialized private authority: %s", data)
	}
	for _, value := range []any{f, *f} {
		for _, format := range []string{"%v", "%+v", "%#v"} {
			text := fmt.Sprintf(format, value)
			for _, private := range []string{"secret-marker", "issuer.invalid", "connection-a", "principal-v1", "credential-private"} {
				if strings.Contains(text, private) {
					t.Fatalf("capability formatting disclosed private authority: %s", text)
				}
			}
		}
	}
}

func TestHTTPFollowupsRejectCallerRoutingHeadersBeforeDispatch(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var sends atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) { sends.Add(1); return followupTestResponse(r, "ok"), nil })
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
	cases := []http.Header{
		{"Authorization": {"one"}, "authorization": {"two"}},
		{"X-Bad\r\nInjected": {"value"}},
		{"X-Key": {"bad\r\nvalue"}},
		{"": {"value"}},
	}
	for _, name := range []string{"Set-Cookie", "Host", "Connection", "Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate", "Keep-Alive", "Transfer-Encoding", "Content-Length", "Trailer", "Upgrade", "Te"} {
		cases = append(cases, http.Header{name: {"value"}})
	}
	for _, headers := range cases {
		body := &leaseTestBody{Reader: strings.NewReader("must close")}
		_, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll", Headers: headers, Body: body})
		if err == nil || sends.Load() != 1 || !body.closed.Load() {
			t.Fatalf("invalid caller headers %#v: err=%v sends=%d closed=%v", headers, err, sends.Load(), body.closed.Load())
		}
	}
}

func TestHTTPFollowupsDoNotSendAmbientJarCookiesToAllowedOrigin(t *testing.T) {
	submitCookies := make(chan string, 1)
	resultCookies := make(chan string, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resultCookies <- r.Header.Get("Cookie")
		_, _ = io.WriteString(w, "result")
	}))
	defer target.Close()
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		submitCookies <- r.Header.Get("Cookie")
		_, _ = io.WriteString(w, "accepted")
	}))
	defer issuer.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	issuerURL, _ := url.Parse(issuer.URL)
	targetURL, _ := url.Parse(target.URL)
	jar.SetCookies(issuerURL, []*http.Cookie{{Name: "ambient", Value: "private-session", Path: "/"}})
	jar.SetCookies(targetURL, []*http.Cookie{{Name: "ambient", Value: "private-session", Path: "/"}})
	client := issuer.Client()
	client.Jar = jar
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: issuer.URL + "/submit"}, HTTPFollowupPolicy{AllowedOrigins: []string{target.URL}})
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: target.URL + "/result"})
	submitCookie, resultCookie := <-submitCookies, <-resultCookies
	if submitCookie != "ambient=private-session" || resultCookie != "" || client.Jar != jar {
		t.Fatalf("jar isolation: submit cookie=%q followup cookie=%q original jar retained=%v", submitCookie, resultCookie, client.Jar == jar)
	}
}

func TestHTTPFollowupsFreshAttemptHasIndependentBudgetAndAuthority(t *testing.T) {
	oldLease, scope, _ := newLeaseFixture(t, nil, nil)
	defer oldLease.Release()
	newLease, newScope, _ := newLeaseFixture(t, nil, nil)
	defer newLease.Release()
	var submits, gets atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			submits.Add(1)
		} else {
			gets.Add(1)
		}
		return followupTestResponse(r, "ok"), nil
	})
	initial := UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}
	policy := HTTPFollowupPolicy{MaxRequests: 1}
	old := followupTestSubmit(t, context.Background(), oldLease, scope, client, initial, policy)
	followupTestRead(t, old, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	fresh := followupTestSubmit(t, context.Background(), newLease, newScope, client, initial, policy)
	followupTestRead(t, fresh, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	if _, err := old.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"}); err == nil {
		t.Fatal("new submit reset old capability budget")
	}
	// A second old capability has unspent budget when refresh releases its lease.
	unspent := followupTestSubmit(t, context.Background(), oldLease, scope, client, initial, policy)
	oldLease.Release()
	if _, err := unspent.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"}); err == nil {
		t.Fatal("new attempt replaced old capability authority")
	}
	if submits.Load() != 3 || gets.Load() != 2 {
		t.Fatalf("independent attempts: submits=%d GETs=%d", submits.Load(), gets.Load())
	}
}

func TestHTTPFollowupsPolicyScalarSnapshotAndMaximumConfiguration(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	var gets atomic.Int32
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			gets.Add(1)
		}
		return followupTestResponse(r, "12345678"), nil
	})
	policy := HTTPFollowupPolicy{MaxRequests: 1, MaxResponseBytes: 8}
	response, err := lease.GuardTransport(scope, HTTPTransport{Client: client, Followups: &policy}).Execute(context.Background(), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"})
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.Followups == nil {
		t.Fatal("missing capability")
	}
	policy.MaxRequests = 1024
	policy.MaxResponseBytes = 1
	followupTestRead(t, response.Followups, UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"})
	if _, err := response.Followups.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/poll"}); err == nil || gets.Load() != 1 {
		t.Fatalf("mutated policy changed admitted limits: err=%v GETs=%d", err, gets.Load())
	}
	maximum := HTTPFollowupPolicy{MaxRequests: 1024, MaxResponseBytes: 8 * 1024 * 1024}
	for i := 0; i < 32; i++ {
		maximum.AllowedOrigins = append(maximum.AllowedOrigins, fmt.Sprintf("https://host%d.invalid", i))
		maximum.ForwardHeaders = append(maximum.ForwardHeaders, fmt.Sprintf("X-Selected-%d", i))
	}
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, maximum)
	followupTestRead(t, f, UpstreamRequest{Method: http.MethodGet, URL: "https://host31.invalid/result"})
}

func TestHTTPFollowupsNetworkErrorRedactsPresignedURLAndRetainsCause(t *testing.T) {
	lease, scope, _ := newLeaseFixture(t, nil, nil)
	defer lease.Release()
	client := followupTestClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			return followupTestResponse(r, "accepted"), nil
		}
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, context.Canceled
	})
	f := followupTestSubmit(t, context.Background(), lease, scope, client, UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/submit"}, HTTPFollowupPolicy{})
	_, err := f.Execute(context.Background(), UpstreamRequest{Method: http.MethodGet, URL: "https://issuer.invalid/private-job?signature=presigned-secret-marker"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("lost network cancellation identity: %v", err)
	}
	var underlying *url.Error
	if !errors.As(err, &underlying) {
		t.Fatal("lost underlying URL error identity")
	}
	for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
		text := fmt.Sprintf(format, err)
		if strings.Contains(text, "presigned-secret-marker") || strings.Contains(text, "signature=") || strings.Contains(text, "private-job") || strings.Contains(text, "issuer.invalid") {
			t.Fatalf("network error exposed presigned URL: %s", text)
		}
	}
}
