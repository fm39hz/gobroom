# Connection network client primitive

## Intent and end state

The architecture goal remains per-connection networking through ordinary
management, inference, discovery, quota, probes and OAuth setup/refresh. Current
connection transport/proxy rows are inert. The preceding HTTP follow-up proof
preserves an injected client, not the user's stored connection configuration.

This first checkpoint implements the reusable runtime ownership boundary those
callers need. It is not the completed connection-network integration and cannot
close M15. Storage/control/frontend work follows against this contract.

## Source and library decisions

Adjacent proxyFetch/connectionProxy sources distinguish forward proxy, bypass,
inheritance and remote HTTP relay. CLIProxyAPI's proxyutil similarly distinguishes
inherit/direct/proxy. Its default-transport cloning and SOCKS dial callback do
not preserve GoBroom's supplied client/TLS/context requirements, so importing
that helper would not eliminate the required ownership implementation.

Use existing Go 1.27 net/http transports and x/net v0.61.0 httpproxy instead.
net/http already supports HTTP, HTTPS, SOCKS5 and SOCKS5h proxy URLs. No hand-built
CONNECT/TLS/SOCKS dialer, NO_PROXY matcher or new dependency. Library NoProxy
semantics include loopback/localhost bypass and best-effort pattern parsing;
tests must use logical non-loopback origins when asserting proxy dispatch.

Alternatives rejected: a new client/transport per request loses pools; a global
mutable client crosses connection boundaries; context values placed only on
daemon Start do not reach independent IPC or daemon-owned authorization steps.
The user delegated these design decisions. No real connection data is changed
by this foundation checkpoint.

## Types and policy

Create `internal/netpolicy` with typed `ModeInherit`, `ModeDirect`, `ModeProxy`.
`Policy{Mode, ProxyURL, NoProxy}` uses JSON mode/proxyUrl/noProxy. Empty mode
means inherit only when other fields are empty. Inherit preserves the supplied
client's network behavior, including its environment policy; direct clears its
proxy selector; proxy overrides that selector with httpproxy's compiled policy.
ProxyURL is required only for proxy mode; NoProxy is forbidden in other modes.

Proxy URLs permit http/https/socks5/socks5h and optional userinfo. Reject missing
host, invalid port, URL path other than an optional root slash, query/fragment,
or unsupported scheme. Bound URL to 8192 bytes and NoProxy to 32768 bytes.
Validation errors and String/GoString never disclose URL credentials.
`Policy.View() PolicyView` returns mode/proxyEndpoint/noProxy/hasProxyCredentials;
the endpoint removes all userinfo, not merely the password. Raw JSON is private
configuration data for eventual persistence, not a default public view.

## Ownership contract

`Assignment{Policy Policy, Enabled bool}` is the resolved runtime selection.
`Manager.Replace(map[string]Assignment) error` validates/copies all inputs before
atomic publication. It reuses unchanged connection bindings, rejects empty IDs
and more than 65536 entries, and does not dial. The future storage adapter must
include every known connection, even inherited ones, so adding a proxy cannot
leave old unguarded contexts active. Missing/disabled identities fail closed.

`Manager.Context(ctx, connectionID) (context.Context,error)` pins that connection
binding in a private context value. `HTTPClient(ctx, fallback) (*http.Client,error)`
and `ValidateContext(ctx) error` are shared consumer ports; absent context means
the caller remains standalone and its fallback/default client is unchanged.
`ContextRevision(ctx) string` is an opaque runtime admission identity for later
route/setup use, never a raw proxy URL or persisted configuration fingerprint.
It is stable when a binding is reused and changes after replacement, including
A→B→A. Restart does not retain context authority. Empty/nil contexts cannot panic.

Preserve client timeout, jar and redirect fields; this layer changes networking
only. Existing credential/redirect/cookie authority guards remain at their own
boundaries. Snapshot the client, do not mutate it. Cache cloned transports by
the supplied base RoundTripper within each connection binding, not client
pointer (default clients may be short-lived). Default base transport is the
stable http.DefaultTransport. No transport is cloned for inherit mode.

For *http.Transport, Clone then replace Proxy; retain TLS, dial hooks and pool
settings. This is not a sandbox for arbitrary caller-owned dial hooks.
Overrides discard ProxyConnectHeader/GetProxyConnectHeader, whose credentials
belong to the fallback proxy; selected URL userinfo is handled by net/http.
Inherit retains them. Custom TLSNextProto callbacks copied by Clone are
unsupported without an explicit owned rebinding factory; automatic stdlib
HTTP/2 and empty/nil callback maps retain their normal behavior.
Each binding admits at most 64 distinct comparable base transports; dynamic or
non-comparable transports fail explicitly instead of growing an unbounded map.
An optional `ProxyConfigurer` supports custom reusable transports without
provider branches: `RebindProxy(func(*http.Request)(*url.URL,error))
(ManagedRoundTripper,error)`. `ManagedRoundTripper` embeds RoundTripper and
CloseIdleConnections. Unsupported custom transports fail closed for overrides;
inherit can wrap any RoundTripper without owning or closing it.
The custom factory must return a newly GoBroom-owned pool, not the base object
or a resource shared across bindings. Reject obvious self-alias/nil returns.

Every selected client's RoundTrip validates caller cancellation, manager
lifetime and pinned binding against the current atomic view. Replacement,
disable/removal or Close invalidates old contexts and closes only GoBroom-owned
idle pools. Existing active responses finish under their caller/owner context;
there is no hidden retry, direct fallback, polling worker or forced stream kill.
Replacing with invalid policy leaves the current view and pools intact. Close
is idempotent. Unchanged config reload must not grow cache or reset pools.
Dispatch linearizes at the guard validation: an admitted call is already
in-flight and may finish across replacement, even if actual bytes are written
later. Never hold a configuration lock through network I/O. Calls validating
against the new view reject old bindings; replacement alone does not cancel
active requests. ErrUnavailable covers missing/disabled/closed selection,
ErrStale a retained replaced binding, ErrUnsupportedTransport an unsupported
override. Cancellation preserves errors.Is identity. Nil context is an error
for HTTPClient/ValidateContext/Context; ContextRevision(nil) is empty, while
HTTPClient with a nil fallback uses http.DefaultClient.

## First consumers and proof

Wire HTTPTransport.Execute through HTTPClient before constructing a follow-up
capability, so both initial and subsequent reads retain the selected client.
Expose a getter `provider.ResolveHTTPClient(ctx, fallback)` and optional custom
transport contracts, not a public setter for host connection authority. New
OAuth wiring will use the selected client via oauth2.HTTPClient at every actual
driver call, not only at Start. No HTTP/network code enters model codecs.

Tests cover literal mode validation/NoProxy selection, credential-safe views,
actual two-proxy isolation, direct bypass, caller TLS/dial settings, unchanged
pool reuse, atomic replacement, old/disabled/removed bindings, bounded cache,
concurrent lookup/reload/Close, cleanup and supplied context cancellation.
Include an optional custom transport witness and unsupported transport failure.

## Remaining integration after this checkpoint

- Typed private profiles/connection assignments replace inert legacy fields;
  no silent relay, environment fallback or disabled-profile fallthrough.
- This Policy models library-supported proxy selection, not every egress
  protocol. The subsequent profile design must admit a versioned, typed
  module-owned HTTP-relay strategy without adding provider/relay branches to
  this manager or mislabeling relay endpoints as forward proxies. Its resource
  plan must share the same binding revocation and owned-pool lifecycle.
- Repository/snapshot carries opaque network revisions; all connection IDs
  receive resolved bindings with cold-path configuration compilation.
- Public controls and secret-free config bundle/reference semantics validate
  before mutation; ordinary CLI/TUI management uses the same daemon service.
- Inference, discovery, quota, probes, OAuth code/device/refresh and generic
  authorization actions pin/validate the same network binding, including
  daemon-owned steps whose parent contexts are different IPC requests.
  Local stale/unavailable network admission must remain neutral to upstream
  health/quota; do not classify a local policy change as a vendor failure.
- Public fake-endpoint and installed CLI end-to-end tests, followed by a fresh
  requirement-level M15 audit; no live provider parity inferred from unit tests.

References: [httpproxy](https://pkg.go.dev/golang.org/x/net/http/httpproxy),
[net/http Transport](https://pkg.go.dev/net/http#Transport), local adjacent
CLIProxyAPI/sdk/proxyutil/proxy.go and 9router network helpers cited in the audit.
