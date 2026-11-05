package transporttls

import (
	"crypto/x509"
	"errors"
	"net/http"
	"time"

	"github.com/bogdanfinn/tls-client/profiles"
	utls "github.com/bogdanfinn/utls"
)

type Profile string

const ProfileOpenCodeV1 Profile = "opencode-v1"

const maxTransportLimit = 64

var errInvalidOptions = errors.New("invalid TLS transport options")

// ProfileOptions bounds both per-host connections and the number of independent
// proxy-selection pools retained by one transport.
type ProfileOptions struct {
	Profile            Profile
	Timeout            time.Duration
	MaxConnections     int
	MaxIdleConnections int
	MaxProxyPools      int
	RootCAs            *x509.CertPool
	BaseTransport      http.RoundTripper
}

func (o ProfileOptions) validate() error {
	if o.Profile != ProfileOpenCodeV1 || o.Timeout < time.Millisecond || o.Timeout > 10*time.Minute {
		return errInvalidOptions
	}
	if o.MaxConnections < 1 || o.MaxConnections > maxTransportLimit ||
		o.MaxIdleConnections < 1 || o.MaxIdleConnections > o.MaxConnections ||
		o.MaxProxyPools < 1 || o.MaxProxyPools > maxTransportLimit {
		return errInvalidOptions
	}
	return nil
}

func openCodeProfile() profiles.ClientProfile {
	chrome := profiles.Chrome_133
	id := chrome.GetClientHelloId()
	id.Client = "Chrome"
	id.Version = "133-opencode-v1"
	id.Seed = nil
	id.SpecFactory = func() (utls.ClientHelloSpec, error) {
		spec, err := chrome.GetClientHelloSpec()
		if err != nil {
			return utls.ClientHelloSpec{}, err
		}
		spec.CipherSuites = append([]uint16(nil), opencodeCipherSuites...)
		return spec, nil
	}
	return profiles.NewClientProfile(
		id,
		chrome.GetSettings(),
		chrome.GetSettingsOrder(),
		chrome.GetPseudoHeaderOrder(),
		chrome.GetConnectionFlow(),
		chrome.GetPriorities(),
		chrome.GetHeaderPriority(),
		chrome.GetStreamID(),
		chrome.GetAllowHTTP(),
		chrome.GetHttp3Settings(),
		chrome.GetHttp3SettingsOrder(),
		chrome.GetHttp3PriorityParam(),
		chrome.GetHttp3PseudoHeaderOrder(),
		chrome.GetHttp3SendGreaseFrames(),
	)
}

var opencodeCipherSuites = []uint16{
	0x1301, // TLS_AES_128_GCM_SHA256
	0x1302, // TLS_AES_256_GCM_SHA384
	0x1303, // TLS_CHACHA20_POLY1305_SHA256
	0xc02b, // ECDHE-ECDSA-AES128-GCM-SHA256
	0xc02f, // ECDHE-RSA-AES128-GCM-SHA256
	0xc02c, // ECDHE-ECDSA-AES256-GCM-SHA384
	0xc030, // ECDHE-RSA-AES256-GCM-SHA384
	0xcca9, // ECDHE-ECDSA-CHACHA20-POLY1305
	0xcca8, // ECDHE-RSA-CHACHA20-POLY1305
	0xc009, // ECDHE-ECDSA-AES128-SHA
	0xc013, // ECDHE-RSA-AES128-SHA
	0xc00a, // ECDHE-ECDSA-AES256-SHA
	0xc014, // ECDHE-RSA-AES256-SHA
	0x009c, // AES128-GCM-SHA256
	0x009d, // AES256-GCM-SHA384
	0x002f, // AES128-SHA
	0x0035, // AES256-SHA
}
