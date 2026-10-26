package provider

import (
	"context"
	"net/http"

	"github.com/fm39hz/gobroom/internal/netpolicy"
)

type ManagedRoundTripper = netpolicy.ManagedRoundTripper
type ProxyConfigurer = netpolicy.ProxyConfigurer
type NetworkPlan = netpolicy.Plan

const NetworkTransportKind = netpolicy.NetworkTransportKind

var HTTPProxyTransportRef = netpolicy.HTTPProxyTransportRef

func CloneNetworkHTTPTransport(base http.RoundTripper) (*http.Transport, error) {
	return netpolicy.CloneHTTPTransport(base)
}

// ResolveHTTPClient preserves a module's protocol settings while applying the
// host connection's network selection. It does not grant connection authority.
func ResolveHTTPClient(ctx context.Context, fallback *http.Client) (*http.Client, error) {
	return netpolicy.HTTPClient(ctx, fallback)
}
