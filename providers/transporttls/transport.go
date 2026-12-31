package transporttls

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	fhttp "github.com/bogdanfinn/fhttp"
	tlsclient "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	"github.com/fm39hz/gobroom/pkg/provider"
)

var (
	errUnsupportedBase = errors.New("unsupported base HTTP transport configuration")
	errProxySelection  = errors.New("TLS transport proxy selection failed")
	errProxyPoolLimit  = errors.New("TLS transport proxy pool limit reached")
	errRequestFailed   = errors.New("TLS transport request failed")
)

type managedTransport struct {
	options    ProfileOptions
	profile    profiles.ClientProfile
	selector   func(*http.Request) (*url.URL, error)
	serverName string

	mu     sync.Mutex
	pools  map[string]tlsclient.HttpClient
	active chan struct{}
}

func NewRoundTripper(options ProfileOptions) (provider.ManagedRoundTripper, error) {
	if err := options.validate(); err != nil {
		return nil, err
	}
	selector, rootCAs, serverName, err := baseSettings(options.BaseTransport)
	if err != nil {
		return nil, err
	}
	if options.RootCAs == nil {
		options.RootCAs = rootCAs
	} else {
		options.RootCAs = options.RootCAs.Clone()
	}
	options.BaseTransport = nil
	return newManagedTransport(options, openCodeProfile(), selector, serverName), nil
}

func (t *managedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil || request.RequestURI != "" {
		return nil, errRequestFailed
	}
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	select {
	case t.active <- struct{}{}:
	case <-request.Context().Done():
		return nil, request.Context().Err()
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { <-t.active }) }
	selector := t.selector
	proxyURL := (*url.URL)(nil)
	if selector != nil {
		selected, err := selector(request)
		if err != nil {
			if contextErr := request.Context().Err(); contextErr != nil {
				release()
				return nil, contextErr
			}
			release()
			return nil, errProxySelection
		}
		proxyURL = selected
	}
	client, err := t.clientFor(proxyURL)
	if err != nil {
		release()
		return nil, err
	}
	response, err := client.Do(toFingerprintRequest(request))
	if err != nil {
		if contextErr := request.Context().Err(); contextErr != nil {
			release()
			return nil, contextErr
		}
		release()
		return nil, errRequestFailed
	}
	converted := fromFingerprintResponse(response, request)
	converted.Body = &activeBody{
		ReadCloser:         converted.Body,
		release:            release,
		fingerprintTrailer: response.Trailer,
		responseTrailer:    converted.Trailer,
	}
	return converted, nil
}

func (t *managedTransport) RebindProxy(selector func(*http.Request) (*url.URL, error)) (provider.ManagedRoundTripper, error) {
	return newManagedTransport(t.options, t.profile, selector, t.serverName), nil
}

func newManagedTransport(options ProfileOptions, profile profiles.ClientProfile, selector func(*http.Request) (*url.URL, error), serverName string) *managedTransport {
	return &managedTransport{
		options:    options,
		profile:    profile,
		selector:   selector,
		serverName: serverName,
		pools:      make(map[string]tlsclient.HttpClient),
		active:     make(chan struct{}, options.MaxConnections*options.MaxProxyPools),
	}
}

func (t *managedTransport) CloseIdleConnections() {
	t.mu.Lock()
	clients := make([]tlsclient.HttpClient, 0, len(t.pools))
	for _, client := range t.pools {
		clients = append(clients, client)
	}
	t.mu.Unlock()
	for _, client := range clients {
		client.CloseIdleConnections()
	}
}

func (t *managedTransport) clientFor(proxyURL *url.URL) (tlsclient.HttpClient, error) {
	key := "direct"
	proxyValue := ""
	if proxyURL != nil {
		if err := validateProxyURL(proxyURL); err != nil {
			return nil, err
		}
		proxyValue = proxyURL.String()
		digest := sha256.Sum256([]byte(proxyValue))
		key = "proxy:" + hex.EncodeToString(digest[:])
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if client := t.pools[key]; client != nil {
		return client, nil
	}
	if len(t.pools) >= t.options.MaxProxyPools {
		return nil, errProxyPoolLimit
	}
	transportOptions := &tlsclient.TransportOptions{
		RootCAs:             cloneCertPool(t.options.RootCAs),
		MaxIdleConns:        t.options.MaxIdleConnections,
		MaxIdleConnsPerHost: t.options.MaxIdleConnections,
		MaxConnsPerHost:     t.options.MaxConnections,
	}
	clientOptions := []tlsclient.HttpClientOption{
		tlsclient.WithTimeoutMilliseconds(int(t.options.Timeout.Milliseconds())),
		tlsclient.WithClientProfile(t.profile),
		tlsclient.WithTransportOptions(transportOptions),
		tlsclient.WithDisableHttp3(),
		tlsclient.WithNotFollowRedirects(),
	}
	if t.serverName != "" {
		clientOptions = append(clientOptions, tlsclient.WithServerNameOverwrite(t.serverName))
	}
	if proxyValue != "" {
		clientOptions = append(clientOptions, tlsclient.WithProxyUrl(proxyValue))
	}
	client, err := tlsclient.NewHttpClient(nil, clientOptions...)
	if err != nil {
		return nil, errRequestFailed
	}
	t.pools[key] = client
	return client, nil
}

func validateProxyURL(proxyURL *url.URL) error {
	if proxyURL == nil || proxyURL.Host == "" || proxyURL.Fragment != "" || proxyURL.RawQuery != "" ||
		(proxyURL.Path != "" && proxyURL.Path != "/") {
		return errProxySelection
	}
	switch strings.ToLower(proxyURL.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return nil
	default:
		return errProxySelection
	}
}

func baseSettings(base http.RoundTripper) (func(*http.Request) (*url.URL, error), *x509.CertPool, string, error) {
	if base == nil {
		return nil, nil, "", nil
	}
	transport, ok := base.(*http.Transport)
	if !ok || transport == nil {
		return nil, nil, "", errUnsupportedBase
	}
	if len(transport.TLSNextProto) != 0 {
		for _, handler := range transport.TLSNextProto {
			if handler != nil {
				return nil, nil, "", errUnsupportedBase
			}
		}
	}
	if transport.Dial != nil || transport.DialContext != nil || transport.DialTLS != nil || transport.DialTLSContext != nil {
		return nil, nil, "", errUnsupportedBase
	}
	if transport.ProxyConnectHeader != nil || transport.GetProxyConnectHeader != nil {
		return nil, nil, "", errUnsupportedBase
	}
	config := transport.TLSClientConfig
	if config == nil {
		return transport.Proxy, nil, "", nil
	}
	if config.InsecureSkipVerify || config.VerifyPeerCertificate != nil || config.VerifyConnection != nil ||
		config.GetClientCertificate != nil || config.GetCertificate != nil || config.GetConfigForClient != nil ||
		config.EncryptedClientHelloRejectionVerify != nil || config.Time != nil || config.KeyLogWriter != nil ||
		config.ClientSessionCache != nil || len(config.Certificates) != 0 || len(config.CipherSuites) != 0 ||
		len(config.CurvePreferences) != 0 || len(config.NextProtos) != 0 || len(config.EncryptedClientHelloConfigList) != 0 ||
		config.MinVersion != 0 || config.MaxVersion != 0 || config.Renegotiation != 0 || config.SessionTicketsDisabled {
		return nil, nil, "", errUnsupportedBase
	}
	var roots *x509.CertPool
	if config.RootCAs != nil {
		roots = config.RootCAs.Clone()
	}
	return transport.Proxy, roots, config.ServerName, nil
}

func cloneCertPool(pool *x509.CertPool) *x509.CertPool {
	if pool == nil {
		return nil
	}
	return pool.Clone()
}

type activeBody struct {
	io.ReadCloser
	release            func()
	fingerprintTrailer fhttp.Header
	responseTrailer    http.Header
	releaseOnce        sync.Once
}

func (b *activeBody) Read(buffer []byte) (int, error) {
	n, err := b.ReadCloser.Read(buffer)
	if errors.Is(err, io.EOF) {
		for name, values := range b.fingerprintTrailer {
			b.responseTrailer[name] = append([]string(nil), values...)
		}
		b.releaseOnce.Do(b.release)
	}
	return n, err
}

func (b *activeBody) Close() error {
	err := b.ReadCloser.Close()
	b.releaseOnce.Do(b.release)
	return err
}

func toFingerprintRequest(request *http.Request) *fhttp.Request {
	fingerprintRequest := &fhttp.Request{
		Method:           request.Method,
		URL:              request.URL,
		RequestURI:       request.RequestURI,
		Proto:            request.Proto,
		ProtoMajor:       request.ProtoMajor,
		ProtoMinor:       request.ProtoMinor,
		Header:           toFingerprintHeader(redirectSafeHeaders(request)),
		Body:             request.Body,
		GetBody:          nil,
		ContentLength:    request.ContentLength,
		TransferEncoding: append([]string(nil), request.TransferEncoding...),
		Close:            request.Close,
		Host:             request.Host,
		Trailer:          toFingerprintHeader(request.Trailer),
	}
	return fingerprintRequest.WithContext(request.Context())
}

func redirectSafeHeaders(request *http.Request) http.Header {
	header := request.Header.Clone()
	if request.Response == nil || request.Response.Request == nil || request.Response.Request.URL == nil || request.URL == nil {
		return header
	}
	if sameOrigin(request.Response.Request.URL, request.URL) {
		return header
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Cookie2"} {
		header.Del(name)
	}
	return header
}

func sameOrigin(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) &&
		strings.EqualFold(left.Hostname(), right.Hostname()) && effectivePort(left) == effectivePort(right)
}

func effectivePort(target *url.URL) string {
	if port := target.Port(); port != "" {
		return port
	}
	if strings.EqualFold(target.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(target.Scheme, "http") {
		return "80"
	}
	return ""
}

func fromFingerprintResponse(response *fhttp.Response, request *http.Request) *http.Response {
	return &http.Response{
		Status:           response.Status,
		StatusCode:       response.StatusCode,
		Proto:            response.Proto,
		ProtoMajor:       response.ProtoMajor,
		ProtoMinor:       response.ProtoMinor,
		Header:           fromFingerprintHeader(response.Header),
		Body:             response.Body,
		ContentLength:    response.ContentLength,
		TransferEncoding: append([]string(nil), response.TransferEncoding...),
		Close:            response.Close,
		Uncompressed:     response.Uncompressed,
		Trailer:          fromFingerprintHeader(response.Trailer),
		Request:          request,
	}
}

func toFingerprintHeader(header http.Header) fhttp.Header {
	converted := make(fhttp.Header, len(header))
	for name, values := range header {
		converted[name] = append([]string(nil), values...)
	}
	return converted
}

func fromFingerprintHeader(header fhttp.Header) http.Header {
	converted := make(http.Header, len(header))
	for name, values := range header {
		converted[name] = append([]string(nil), values...)
	}
	return converted
}

var _ provider.ManagedRoundTripper = (*managedTransport)(nil)
var _ provider.ProxyConfigurer = (*managedTransport)(nil)
