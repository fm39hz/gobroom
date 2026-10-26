package netpolicy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPolicyValidateAcceptsOnlyEmptyInheritAndValidModes(t *testing.T) {
	tests := []struct {
		name   string
		policy Policy
		valid  bool
	}{
		{name: "zero value inherits", policy: Policy{}, valid: true},
		{name: "explicit inherit", policy: Policy{Mode: ModeInherit}, valid: true},
		{name: "inherit rejects proxy URL", policy: Policy{Mode: ModeInherit, ProxyURL: "http://proxy.example"}},
		{name: "inherit rejects no proxy", policy: Policy{Mode: ModeInherit, NoProxy: "example.test"}},
		{name: "direct", policy: Policy{Mode: ModeDirect}, valid: true},
		{name: "direct rejects no proxy", policy: Policy{Mode: ModeDirect, NoProxy: "example.test"}},
		{name: "proxy with HTTP", policy: Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example:8080"}, valid: true},
		{name: "proxy with HTTPS", policy: Policy{Mode: ModeProxy, ProxyURL: "https://proxy.example:8443"}, valid: true},
		{name: "proxy with SOCKS5", policy: Policy{Mode: ModeProxy, ProxyURL: "socks5://proxy.example:1080"}, valid: true},
		{name: "proxy with SOCKS5h and credentials", policy: Policy{Mode: ModeProxy, ProxyURL: "socks5h://user:secret@proxy.example:1080"}, valid: true},
		{name: "proxy requires URL", policy: Policy{Mode: ModeProxy}},
		{name: "unknown mode", policy: Policy{Mode: Mode("automatic")}},
		{name: "unsupported scheme", policy: Policy{Mode: ModeProxy, ProxyURL: "ftp://proxy.example"}},
		{name: "missing host", policy: Policy{Mode: ModeProxy, ProxyURL: "http:///path"}},
		{name: "bad port", policy: Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example:70000"}},
		{name: "non-root path", policy: Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example/path"}},
		{name: "query", policy: Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example/?token=secret"}},
		{name: "fragment", policy: Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example/#secret"}},
		{name: "URL byte limit", policy: Policy{Mode: ModeProxy, ProxyURL: "http://" + strings.Repeat("a", 8186)}},
		{name: "NoProxy byte limit", policy: Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example", NoProxy: strings.Repeat("a", 32769)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.Validate()
			if gotValid := err == nil; gotValid != tt.valid {
				t.Fatalf("Validate() error = %v, valid = %t; want valid = %t", err, gotValid, tt.valid)
			}
		})
	}
}

func TestPolicyValidateAcceptsExactByteLimits(t *testing.T) {
	proxyURL := "http://" + strings.Repeat("a", 8185)
	if len(proxyURL) != 8192 {
		t.Fatalf("test fixture length = %d, want 8192", len(proxyURL))
	}
	policy := Policy{Mode: ModeProxy, ProxyURL: proxyURL, NoProxy: strings.Repeat("a", 32768)}
	if err := policy.Validate(); err != nil {
		t.Fatalf("Validate() rejected values at documented limits: %v", err)
	}
}

func TestPolicyAndViewUseStableJSONFieldNames(t *testing.T) {
	policyJSON, err := json.Marshal(Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example:8080", NoProxy: "internal.example"})
	if err != nil {
		t.Fatalf("json.Marshal(Policy) error = %v", err)
	}
	var policyFields map[string]json.RawMessage
	if err := json.Unmarshal(policyJSON, &policyFields); err != nil {
		t.Fatalf("json.Unmarshal(Policy) error = %v", err)
	}
	if len(policyFields) != 3 {
		t.Fatalf("Policy JSON fields = %v, want exactly mode, proxyUrl, and noProxy", policyFields)
	}
	for key, want := range map[string]string{
		"mode":     `"proxy"`,
		"proxyUrl": `"http://proxy.example:8080"`,
		"noProxy":  `"internal.example"`,
	} {
		if got := string(policyFields[key]); got != want {
			t.Errorf("Policy JSON field %q = %s, want %s", key, got, want)
		}
	}

	viewJSON, err := json.Marshal(PolicyView{Mode: ModeDirect, ProxyEndpoint: "", NoProxy: "", HasProxyCredentials: false})
	if err != nil {
		t.Fatalf("json.Marshal(PolicyView) error = %v", err)
	}
	var viewFields map[string]json.RawMessage
	if err := json.Unmarshal(viewJSON, &viewFields); err != nil {
		t.Fatalf("json.Unmarshal(PolicyView) error = %v", err)
	}
	if len(viewFields) != 4 {
		t.Fatalf("PolicyView JSON fields = %v, want exactly mode, proxyEndpoint, noProxy, and hasProxyCredentials", viewFields)
	}
	for key, want := range map[string]string{
		"mode":                `"direct"`,
		"proxyEndpoint":       `""`,
		"noProxy":             `""`,
		"hasProxyCredentials": `false`,
	} {
		if got := string(viewFields[key]); got != want {
			t.Errorf("PolicyView JSON field %q = %s, want %s", key, got, want)
		}
	}
}

func TestPolicyViewAndFormattingRedactProxyCredentials(t *testing.T) {
	policy := Policy{
		Mode:     ModeProxy,
		ProxyURL: "https://alice:top-secret@proxy.example:8443/",
		NoProxy:  "internal.example",
	}

	wantView := PolicyView{
		Mode:                ModeProxy,
		ProxyEndpoint:       "https://proxy.example:8443/",
		NoProxy:             "internal.example",
		HasProxyCredentials: true,
	}
	if got := policy.View(); got != wantView {
		t.Fatalf("View() = %#v, want %#v", got, wantView)
	}

	for name, rendered := range map[string]string{
		"String":   policy.String(),
		"GoString": fmt.Sprintf("%#v", policy),
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(rendered, "alice") || strings.Contains(rendered, "top-secret") {
				t.Fatalf("%s() disclosed proxy credentials: %q", name, rendered)
			}
		})
	}
}

func TestPolicyValidateErrorsDoNotDiscloseProxyCredentials(t *testing.T) {
	policy := Policy{Mode: ModeProxy, ProxyURL: "http://alice:top-secret@proxy.example/path"}
	err := policy.Validate()
	if err == nil {
		t.Fatal("Validate() accepted a proxy URL with a non-root path")
	}
	if strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "top-secret") {
		t.Fatalf("Validate() error disclosed proxy credentials: %q", err)
	}
}

func TestPolicyProxyFuncSelectsProxyAndHonorsNoProxy(t *testing.T) {
	proxyFunc, err := (Policy{
		Mode:     ModeProxy,
		ProxyURL: "http://proxy.example:8080",
		NoProxy:  "bypass.example",
	}).proxyFunc()
	if err != nil {
		t.Fatalf("proxyFunc() error = %v", err)
	}

	for _, tt := range []struct {
		name       string
		requestURL string
		wantProxy  string
	}{
		{name: "remote destination", requestURL: "https://origin.example/resource", wantProxy: "http://proxy.example:8080"},
		{name: "NoProxy destination", requestURL: "https://bypass.example/resource"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tt.requestURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := proxyFunc(req)
			if err != nil {
				t.Fatalf("proxyFunc(request) error = %v", err)
			}
			if tt.wantProxy == "" {
				if got != nil {
					t.Fatalf("proxyFunc(request) = %q, want direct", got)
				}
				return
			}
			if got == nil || got.String() != tt.wantProxy {
				t.Fatalf("proxyFunc(request) = %v, want %q", got, tt.wantProxy)
			}
		})
	}
}

func TestPolicyProxyFuncReturnsIndependentProxyURLs(t *testing.T) {
	proxyFunc, err := (Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example:8080"}).proxyFunc()
	if err != nil {
		t.Fatalf("proxyFunc() error = %v", err)
	}
	request, err := http.NewRequest(http.MethodGet, "https://origin.example/", nil)
	if err != nil {
		t.Fatal(err)
	}

	first, err := proxyFunc(request)
	if err != nil {
		t.Fatalf("first proxyFunc(request) error = %v", err)
	}
	first.Host = "attacker.example"
	first.User = url.UserPassword("changed", "changed")
	second, err := proxyFunc(request)
	if err != nil {
		t.Fatalf("second proxyFunc(request) error = %v", err)
	}
	if got, want := second.String(), "http://proxy.example:8080"; got != want {
		t.Fatalf("second proxy URL = %q after caller mutation, want %q", got, want)
	}
}

func TestPolicyProxyFuncRejectsNilRequestOrURL(t *testing.T) {
	proxyFunc, err := (Policy{Mode: ModeProxy, ProxyURL: "http://proxy.example:8080"}).proxyFunc()
	if err != nil {
		t.Fatalf("proxyFunc() error = %v", err)
	}

	for _, tt := range []struct {
		name    string
		request *http.Request
	}{
		{name: "nil request"},
		{name: "nil URL", request: &http.Request{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := proxyFunc(tt.request); err == nil {
				t.Fatal("proxyFunc() accepted a missing request URL")
			}
		})
	}
}

func TestPolicyEffectiveModeTreatsEmptyModeAsInherit(t *testing.T) {
	if got := (Policy{}).effectiveMode(); got != ModeInherit {
		t.Fatalf("zero-value effectiveMode() = %q, want %q", got, ModeInherit)
	}
	if got := (Policy{Mode: ModeDirect}).effectiveMode(); got != ModeDirect {
		t.Fatalf("direct effectiveMode() = %q, want %q", got, ModeDirect)
	}
}
