package transporttls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func testOptions() ProfileOptions {
	return ProfileOptions{
		Profile:            ProfileOpenCodeV1,
		Timeout:            5 * time.Second,
		MaxConnections:     2,
		MaxIdleConnections: 1,
		MaxProxyPools:      2,
	}
}

func TestFingerprintClientHelloProfile(t *testing.T) {
	gotHello := make(chan *tls.ClientHelloInfo, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		gotHello <- hello
		return nil, nil
	}}
	server.StartTLS()
	defer server.Close()
	options := testOptions()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	var inheritedProxyCalls atomic.Int32
	options.BaseTransport = &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots},
		Proxy: func(*http.Request) (*url.URL, error) {
			inheritedProxyCalls.Add(1)
			return nil, nil
		},
	}

	transport, err := NewRoundTripper(options)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatal("profile handshake failed:", err)
	}
	response.Body.Close()
	if inheritedProxyCalls.Load() != 1 {
		t.Fatalf("inherited proxy selector called %d times, want one", inheritedProxyCalls.Load())
	}

	select {
	case hello := <-gotHello:
		want := []uint16{
			tls.TLS_AES_128_GCM_SHA256,
			tls.TLS_AES_256_GCM_SHA384,
			tls.TLS_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
			tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
			tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
			tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_RSA_WITH_AES_128_CBC_SHA,
			tls.TLS_RSA_WITH_AES_256_CBC_SHA,
		}
		if !reflect.DeepEqual(hello.CipherSuites, want) {
			t.Fatalf("ClientHello cipher suites = %v, want ordered list %v", hello.CipherSuites, want)
		}
		if !reflect.DeepEqual(hello.SupportedProtos, []string{"h2", "http/1.1"}) {
			t.Fatalf("ClientHello ALPN = %v, want [h2 http/1.1]", hello.SupportedProtos)
		}
	case <-time.After(time.Second):
		t.Fatal("TLS server did not observe ClientHello")
	}

	untrusted, err := NewRoundTripper(testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer untrusted.CloseIdleConnections()
	if response, err := untrusted.RoundTrip(mustRequest(t, server.URL)); err == nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		t.Fatal("transport accepted a certificate outside the configured trust roots")
	}
}

func TestFingerprintProxyPolicy(t *testing.T) {
	var proxyHits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		if r.Method != http.MethodConnect {
			t.Errorf("proxy method = %q, want CONNECT", r.Method)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyURL.User = url.UserPassword("private-user", "private-password")

	base, err := NewRoundTripper(testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer base.CloseIdleConnections()
	selector := func(*http.Request) (*url.URL, error) { return proxyURL, nil }
	bound, err := base.(provider.ProxyConfigurer).RebindProxy(selector)
	if err != nil {
		t.Fatal("proxy rebind failed:", err)
	}
	defer bound.CloseIdleConnections()
	secondBinding, err := base.(provider.ProxyConfigurer).RebindProxy(selector)
	if err != nil {
		t.Fatal("second proxy rebind failed:", err)
	}
	defer secondBinding.CloseIdleConnections()
	if reflect.ValueOf(base).Pointer() == reflect.ValueOf(bound).Pointer() {
		t.Fatal("proxy binding shares transport ownership with base")
	}
	if reflect.ValueOf(bound).Pointer() == reflect.ValueOf(secondBinding).Pointer() {
		t.Fatal("separate proxy bindings share transport ownership")
	}

	request, _ := http.NewRequest(http.MethodGet, "https://upstream.invalid/", nil)
	_, err = bound.RoundTrip(request)
	if err == nil {
		t.Fatal("failed CONNECT unexpectedly succeeded")
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("proxy received %d requests, want one CONNECT", proxyHits.Load())
	}
	if len(base.(*managedTransport).pools) != 0 || len(secondBinding.(*managedTransport).pools) != 0 || len(bound.(*managedTransport).pools) != 1 {
		t.Fatal("proxy selection pools are not independently owned")
	}
	for _, secret := range []string{"private-user", "private-password", proxyURL.String()} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("transport error exposed proxy configuration: %v", err)
		}
	}
}

func TestFingerprintSuccessfulHTTPConnectRoundTrip(t *testing.T) {
	upstreamAuth := make(chan string, 1)
	upstreamProxyAuth := make(chan string, 1)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamAuth <- r.Header.Get("Authorization")
		upstreamProxyAuth <- r.Header.Get("Proxy-Authorization")
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "connected through proxy")
	}))
	upstream.StartTLS()
	defer upstream.Close()

	proxyAuth := make(chan string, 1)
	proxyErr := make(chan error, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			proxyErr <- errors.New("proxy received a non-CONNECT request")
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		proxyAuth <- r.Header.Get("Proxy-Authorization")
		upstreamConn, err := net.DialTimeout("tcp", r.Host, time.Second)
		if err != nil {
			proxyErr <- errors.New("proxy could not connect to local TLS server")
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		clientConn, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			upstreamConn.Close()
			proxyErr <- errors.New("proxy could not establish CONNECT tunnel")
			return
		}
		defer clientConn.Close()
		defer upstreamConn.Close()
		if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			proxyErr <- errors.New("proxy could not acknowledge CONNECT")
			return
		}
		if err := buffered.Flush(); err != nil {
			proxyErr <- errors.New("proxy could not flush CONNECT response")
			return
		}
		go func() { _, _ = io.Copy(upstreamConn, buffered.Reader); _ = upstreamConn.Close() }()
		_, _ = io.Copy(clientConn, upstreamConn)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyURL.User = url.UserPassword("proxy-user", "proxy-password")

	options := testOptions()
	options.RootCAs = x509.NewCertPool()
	options.RootCAs.AddCert(upstream.Certificate())
	base, err := NewRoundTripper(options)
	if err != nil {
		t.Fatal(err)
	}
	defer base.CloseIdleConnections()
	bound, err := base.(provider.ProxyConfigurer).RebindProxy(func(*http.Request) (*url.URL, error) {
		return proxyURL, nil
	})
	if err != nil {
		t.Fatal("proxy rebind failed:", err)
	}
	defer bound.CloseIdleConnections()

	request := mustRequest(t, upstream.URL)
	request.Close = true
	request.Header.Set("Authorization", "Bearer upstream-secret")
	response, err := bound.RoundTrip(request)
	if err != nil {
		t.Fatal("proxied TLS request failed:", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || string(body) != "connected through proxy" || response.StatusCode != http.StatusOK {
		t.Fatalf("proxied response status=%d body=%q err=%v", response.StatusCode, body, err)
	}

	wantProxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("proxy-user:proxy-password"))
	select {
	case got := <-proxyAuth:
		if got != wantProxyAuth {
			t.Fatalf("CONNECT proxy authorization = %q, want configured Basic auth", got)
		}
	case err := <-proxyErr:
		t.Fatal("CONNECT proxy failed:", err)
	case <-time.After(time.Second):
		t.Fatal("proxy did not observe CONNECT authentication")
	}
	select {
	case got := <-upstreamAuth:
		if got != "Bearer upstream-secret" {
			t.Fatalf("upstream authorization = %q, want request authorization", got)
		}
	case <-time.After(time.Second):
		t.Fatal("TLS upstream did not receive request")
	}
	select {
	case got := <-upstreamProxyAuth:
		if got != "" {
			t.Fatalf("upstream received proxy authorization %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("TLS upstream proxy-auth check was not observed")
	}
}

func TestFingerprintOptionsRequireBoundedPool(t *testing.T) {
	options := testOptions()
	options.MaxProxyPools = 0
	if _, err := NewRoundTripper(options); err == nil {
		t.Fatal("transport accepted an unbounded connection pool")
	}
}

func TestFingerprintBoundsActiveStreamingRequests(t *testing.T) {
	var requests atomic.Int32
	finishFirst := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/one" {
			w.Header().Set("Content-Length", "5")
			_, _ = io.WriteString(w, "first")
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			<-finishFirst
			return
		}
		_, _ = io.WriteString(w, "second")
	}))
	defer server.Close()
	defer close(finishFirst)

	options := testOptions()
	options.MaxConnections = 1
	options.MaxIdleConnections = 1
	options.MaxProxyPools = 1
	transport, err := NewRoundTripper(options)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()

	firstResult := make(chan *http.Response, 1)
	firstErr := make(chan error, 1)
	firstRequest := mustRequest(t, server.URL+"/one")
	go func() {
		response, err := transport.RoundTrip(firstRequest)
		if err != nil {
			firstErr <- err
			return
		}
		firstResult <- response
	}()
	var first *http.Response
	select {
	case first = <-firstResult:
	case err := <-firstErr:
		t.Fatal("first request failed:", err)
	case <-time.After(time.Second):
		t.Fatal("first response headers were not received")
	}
	transport.CloseIdleConnections()
	firstByte := []byte{0}
	if _, err := io.ReadFull(first.Body, firstByte); err != nil || string(firstByte) != "f" {
		t.Fatalf("active response after idle close = %q, err=%v", firstByte, err)
	}

	secondResult := make(chan *http.Response, 1)
	secondErr := make(chan error, 1)
	secondRequest := mustRequest(t, server.URL+"/two")
	go func() {
		response, err := transport.RoundTrip(secondRequest)
		if err != nil {
			secondErr <- err
			return
		}
		secondResult <- response
	}()
	time.Sleep(50 * time.Millisecond)
	if requests.Load() != 1 {
		t.Fatalf("second request reached the server while first stream was owned: %d", requests.Load())
	}
	first.Body.Close()
	select {
	case response := <-secondResult:
		response.Body.Close()
	case err := <-secondErr:
		t.Fatal("second request failed after first body close:", err)
	case <-time.After(time.Second):
		t.Fatal("second request did not proceed after first body close")
	}
}

func TestFingerprintCancelAndPoolOwnership(t *testing.T) {
	started := make(chan struct{})
	continued := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(continued)
	}))
	defer server.Close()

	managed, err := NewRoundTripper(testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer managed.CloseIdleConnections()
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	result := make(chan error, 1)
	go func() {
		response, err := managed.RoundTrip(request)
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not reach server")
	}
	managed.CloseIdleConnections()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("CloseIdleConnections unexpectedly completed the active request")
		}
	case <-time.After(100 * time.Millisecond):
		cancel()
		select {
		case <-continued:
		case <-time.After(time.Second):
			t.Fatal("request context cancellation did not reach server")
		}
		if err := <-result; err == nil {
			t.Fatal("canceled request returned success")
		}
		return
	}
	cancel()
}

func TestFingerprintResponseStreaming(t *testing.T) {
	firstChunk := make(chan struct{})
	continueStream := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("X-Repeat", "one")
		w.Header().Add("X-Repeat", "two")
		w.WriteHeader(http.StatusAccepted)
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("test server does not support flushing")
			return
		}
		_, _ = io.WriteString(w, "first")
		flusher.Flush()
		close(firstChunk)
		<-continueStream
		_, _ = io.WriteString(w, "second")
	}))
	defer server.Close()

	transport, err := NewRoundTripper(testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	response, err := transport.RoundTrip(mustRequest(t, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusAccepted)
	}
	if got := response.Header.Values("X-Repeat"); !reflect.DeepEqual(got, []string{"one", "two"}) {
		t.Fatalf("repeated header values = %v", got)
	}
	select {
	case <-firstChunk:
	case <-time.After(time.Second):
		t.Fatal("response was not streamed")
	}
	chunk := make([]byte, 5)
	if _, err := io.ReadFull(response.Body, chunk); err != nil || string(chunk) != "first" {
		t.Fatalf("first response chunk = %q, err=%v", chunk, err)
	}
	close(continueStream)
	if rest, err := io.ReadAll(response.Body); err != nil || string(rest) != "second" {
		t.Fatalf("remaining response body = %q, err=%v", rest, err)
	}
}

func TestFingerprintRedirectPrivacy(t *testing.T) {
	var destinationAuth string
	var destinationCookie string
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationAuth = r.Header.Get("Authorization")
		destinationCookie = r.Header.Get("Cookie")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer redirect.Close()

	transport, err := NewRoundTripper(testOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	request := mustRequest(t, redirect.URL)
	request.Header.Set("Authorization", "Bearer private-test-value")
	request.Header.Set("Cookie", "session=private-test-value")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal("redirect request failed:", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want followed destination response", response.StatusCode)
	}
	if destinationAuth != "" {
		t.Fatalf("redirect destination received authorization header %q", destinationAuth)
	}
	if destinationCookie != "" {
		t.Fatalf("redirect destination received cookie header %q", destinationCookie)
	}
}

func mustRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	return request
}
