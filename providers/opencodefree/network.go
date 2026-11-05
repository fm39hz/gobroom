package opencodefree

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
	"github.com/fm39hz/gobroom/providers/transporttls"
	"golang.org/x/net/http/httpproxy"
)

var networkRef = provider.Ref{Kind: provider.NetworkTransportKind, ID: "fingerprint-http", ContractVersion: 1}
var networkOptionsRef = provider.Ref{Kind: "schema", ID: "fingerprint-http.options", ContractVersion: 1}

type networkOptions struct {
	Mode     string `json:"mode"`
	ProxyURL string `json:"proxyUrl,omitempty"`
	NoProxy  string `json:"noProxy,omitempty"`
}

const networkSchema = `{"type":"object","properties":{"mode":{"enum":["inherit","direct","proxy"]},"proxyUrl":{"type":"string","maxLength":8192},"noProxy":{"type":"string","maxLength":32768}},"required":["mode"],"additionalProperties":false}`

func registerNetwork(runtime *provider.RuntimeRegistry) error {
	if err := runtime.RegisterSchemaDocument(networkOptionsRef, json.RawMessage(networkSchema)); err != nil {
		return err
	}
	return runtime.RegisterExtension(provider.ExtensionDescriptor{Ref: networkRef, ImplementationVersion: "1", DisplayName: "Fingerprint HTTP", Description: "Owned v1 TLS profile, pooled HTTP with explicit proxy selection.", OptionsSchemaRef: &networkOptionsRef, ResourceBounds: provider.ResourceBounds{MaxInputBytes: 1 << 16}}, func(raw json.RawMessage) (any, error) {
		var options networkOptions
		if err := json.Unmarshal(raw, &options); err != nil {
			return nil, errors.New("invalid fingerprint network profile")
		}
		if options.Mode == "proxy" {
			u, err := url.Parse(options.ProxyURL)
			if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				return nil, errors.New("fingerprint proxy requires an HTTP(S) endpoint")
			}
		}
		if options.Mode != "proxy" && options.ProxyURL != "" {
			return nil, errors.New("proxy URL requires proxy mode")
		}
		return provider.NetworkPlan{Build: func(base http.RoundTripper) (provider.ManagedRoundTripper, error) {
			transport, err := provider.CloneNetworkHTTPTransport(base)
			if err != nil {
				return nil, err
			}
			// The fingerprint client supplies its own standard dialer. Only the
			// known stock transport can replace that default; custom dialers keep
			// failing closed rather than silently losing their routing policy.
			if base == nil || base == http.DefaultTransport {
				transport.DialContext = nil
				// Clone initializes the stock HTTP/2 ALPN list. This profile has
				// the same h2/http1 ALPN in its ClientHello, not in crypto/tls.
				if transport.TLSClientConfig != nil {
					transport.TLSClientConfig.NextProtos = nil
				}
			}
			switch options.Mode {
			case "direct":
				transport.Proxy = nil
			case "proxy":
				selector := (&httpproxy.Config{HTTPProxy: options.ProxyURL, HTTPSProxy: options.ProxyURL, NoProxy: options.NoProxy}).ProxyFunc()
				transport.Proxy = func(r *http.Request) (*url.URL, error) { return selector(r.URL) }
			case "inherit":
			default:
				return nil, errors.New("invalid fingerprint network mode")
			}
			return transporttls.NewRoundTripper(transporttls.ProfileOptions{Profile: transporttls.ProfileOpenCodeV1, Timeout: 2 * time.Minute, MaxConnections: 16, MaxIdleConnections: 8, MaxProxyPools: 4, BaseTransport: transport})
		}}, nil
	})
}
