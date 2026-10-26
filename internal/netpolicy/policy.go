package netpolicy

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/http/httpproxy"
)

const (
	maxProxyURLBytes = 8192
	maxNoProxyBytes  = 32768
)

// Mode selects how a connection chooses its network route.
type Mode string

const (
	ModeInherit Mode = "inherit"
	ModeDirect  Mode = "direct"
	ModeProxy   Mode = "proxy"
)

// Policy contains the private routing configuration for one connection.
type Policy struct {
	Mode     Mode   `json:"mode"`
	ProxyURL string `json:"proxyUrl,omitempty"`
	NoProxy  string `json:"noProxy,omitempty"`
}

// PolicyView is the credential-safe representation of a Policy.
type PolicyView struct {
	Mode                Mode   `json:"mode"`
	ProxyEndpoint       string `json:"proxyEndpoint"`
	NoProxy             string `json:"noProxy"`
	HasProxyCredentials bool   `json:"hasProxyCredentials"`
}

// Validate reports whether the policy has a supported mode and configuration.
// Its errors intentionally avoid including the configured proxy URL.
func (p Policy) Validate() error {
	if len(p.ProxyURL) > maxProxyURLBytes {
		return errors.New("proxy URL exceeds the maximum length")
	}
	if len(p.NoProxy) > maxNoProxyBytes {
		return errors.New("NoProxy exceeds the maximum length")
	}

	switch p.effectiveMode() {
	case ModeInherit:
		if p.ProxyURL != "" || p.NoProxy != "" {
			return errors.New("inherit mode cannot include proxy settings")
		}
	case ModeDirect:
		if p.ProxyURL != "" || p.NoProxy != "" {
			return errors.New("direct mode cannot include proxy settings")
		}
	case ModeProxy:
		if p.ProxyURL == "" {
			return errors.New("proxy mode requires a proxy URL")
		}
		if _, err := parseProxyURL(p.ProxyURL); err != nil {
			return err
		}
	default:
		return errors.New("unsupported network policy mode")
	}
	return nil
}

// View returns a representation suitable for public inspection. Invalid URLs
// are omitted rather than copied into the view, and userinfo is always removed.
func (p Policy) View() PolicyView {
	view := PolicyView{
		Mode:    p.effectiveMode(),
		NoProxy: p.NoProxy,
	}
	parsedURL, err := url.Parse(p.ProxyURL)
	if err != nil || parsedURL == nil {
		return view
	}
	view.HasProxyCredentials = parsedURL.User != nil
	proxyURL, err := parseProxyURL(p.ProxyURL)
	if err != nil {
		return view
	}
	proxyURL.User = nil
	view.ProxyEndpoint = proxyURL.String()
	return view
}

// String returns a credential-safe summary of the policy.
func (p Policy) String() string {
	view := p.View()
	return fmt.Sprintf("Policy{mode:%q proxyEndpoint:%q noProxy:%q hasProxyCredentials:%t}",
		view.Mode, view.ProxyEndpoint, view.NoProxy, view.HasProxyCredentials)
}

// GoString returns the same credential-safe summary used by String.
func (p Policy) GoString() string { return p.String() }

func (p Policy) effectiveMode() Mode {
	if p.Mode == "" {
		return ModeInherit
	}
	return p.Mode
}

// proxyFunc compiles proxy mode with the maintained x/net policy parser.
// Inherit leaves the caller's proxy selector untouched; direct always bypasses.
func (p Policy) proxyFunc() (func(*http.Request) (*url.URL, error), error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	switch p.effectiveMode() {
	case ModeInherit:
		return nil, nil
	case ModeDirect:
		return func(*http.Request) (*url.URL, error) { return nil, nil }, nil
	case ModeProxy:
		selector := (&httpproxy.Config{
			HTTPProxy:  p.ProxyURL,
			HTTPSProxy: p.ProxyURL,
			NoProxy:    p.NoProxy,
		}).ProxyFunc()
		return func(request *http.Request) (*url.URL, error) {
			if request == nil || request.URL == nil {
				return nil, errors.New("proxy selection requires a request URL")
			}
			proxyURL, err := selector(request.URL)
			if err != nil || proxyURL == nil {
				return proxyURL, err
			}
			copy := *proxyURL
			if proxyURL.User != nil {
				userCopy := *proxyURL.User
				copy.User = &userCopy
			}
			return &copy, nil
		}, nil
	default:
		return nil, errors.New("unsupported network policy mode")
	}
}

func parseProxyURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return nil, errors.New("invalid proxy URL")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("unsupported proxy URL scheme")
	}
	if u.Opaque != "" || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("proxy URL must include a host")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, errors.New("proxy URL path must be empty or root")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return nil, errors.New("proxy URL cannot include a query or fragment")
	}
	if !httpguts.ValidHostHeader(u.Host) {
		return nil, errors.New("proxy URL contains an invalid host or port")
	}
	if port := u.Port(); port != "" {
		portNumber, err := strconv.Atoi(port)
		if err != nil || portNumber < 1 || portNumber > 65535 {
			return nil, errors.New("proxy URL contains an invalid port")
		}
	}
	return u, nil
}
