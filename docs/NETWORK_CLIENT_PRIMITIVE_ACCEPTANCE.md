# Managed network client foundation

Scope: [design](superpowers/specs/2026-10-26-network-client-primitive-design.md)
and [plan](superpowers/plans/2026-10-26-network-client-primitive.md).
This document records the historical runtime foundation checkpoint. Stored
versioned profiles/assignments and daemon consumers were subsequently integrated
at `5f46f7e`, review-corrected at `0225222` and installed alongside the actionable
TUI checkpoint. See [current acceptance](PROVIDER_E2E_ACCEPTANCE.md). Old
transport/proxy row types are not a compatibility path; no legacy DB tables
were dropped during this acceptance run.

Verified checkpoint `a38307e` on 2026-10-26: fresh complete root/independent
tests, both vet runs and literal conformance passed after the two Important
review fixes. Focused race/count3 passed netpolicy (4.109s), kernel consumer
(1.156s) and public module/follow-up regression (23.311s). Following install-all,
the standalone/installed regression passed race/count3 in 54.696s. Real daemon
status was ok, control=serving=529, persistence faults zero, bundle v9 valid and
the fresh before/after config/credential fingerprints matched. No live inference
or actual network configuration was changed.

## Boundary

`internal/netpolicy` compiles typed inherit/direct/proxy policies and publishes
immutable connection assignments. A private context pins a runtime binding.
The HTTP client getter preserves a supplied client's timeout, TLS, dial, jar
and redirect behavior, changing only the selected network path. Inherit wraps
without owning the caller's transport; overrides reuse owned clones keyed by
the base RoundTripper, not by short-lived client pointers.

Unchanged replacement retains pools and context identity. Changed, disabled,
removed or closed bindings reject subsequent dispatch checks. An already
admitted request is in-flight and may finish; configuration locks never span
network I/O. Idle cleanup touches only owned pools. Each binding bounds its
cache to 64 base transports, and assignment sets are bounded to 65,536 entries.
Missing identities fail closed rather than silently choosing a direct path.

`HTTPTransport.Execute` resolves the selected client before creating its HTTP
follow-up capability. This preserves the same network and credential authority
for submit and subsequent reads, including when a decoder supplies Background.
`provider.ResolveHTTPClient` exposes the getter to independent modules.
`ProxyConfigurer`/`ManagedRoundTripper` permit custom reusable transports with
explicit ownership; unsupported overrides, typed nils and non-comparable cache keys
fail explicitly rather than dropping TLS settings or panicking.

Explicit overrides clear fallback ProxyConnectHeader/GetProxyConnectHeader;
those credentials belong to the old proxy. Selected proxy URL credentials
remain net/http-owned. Inherit retains fallback CONNECT behavior. Custom TLS
protocol callbacks whose captured pools survive Clone require an explicit
owned rebinding factory; standard HTTP/2 and intentional empty-map disable
remain supported. Recording CONNECT and real negotiated HTTP/2 tests reproduced
the two review findings before correction and verify these ownership boundaries.

Policies use existing Go net/http proxy implementations and x/net httpproxy.
NoProxy matching, loopback bypass and supported proxy URL protocols are library
semantics, not a second custom parser. Official module metadata on 2026-10-26
reported x/net v0.61.0, matching go.mod. No dependency was added or upgraded.

## Evidence anchors

- `internal/netpolicy/policy_test.go`: exact policy modes/bounds, typed JSON
  field binding, proxy URL validation, NoProxy selection, independent returned
  URLs and views/formatting/errors that remove proxy username and password.
- `internal/netpolicy/manager_test.go`: actual two-proxy routing, direct and
  NoProxy bypass, trusted TLS configuration and real TCP pool reuse; custom
  transport ownership, budgets, unchanged/replaced/disabled/removed bindings,
  invalid update atomicity, concurrent lookup/reload/Close, typed nils, rejected
  request body closure, cancellation and nested getter composition.
- `internal/kernel/network_client_test.go`: actual submit and follow-up through
  the selected proxy; all non-fixture dial addresses forbidden. The test first
  failed on an unselected dial, then passed after consumer wiring. Retained
  follow-ups cannot dispatch after the network binding changes.
- `examples/external-provider-module/network_client_contract_test.go`: public
  optional transport method identities compile without internal imports, and
  the public getter preserves a standalone client's trusted TLS configuration.

The first TLS fixture needed the certificate's actual DNS name as ServerName;
certificate verification was not disabled to make it pass. The primitive and
public contract also had observed missing-contract RED before implementation.

## Scope of installation/regression evidence

The stock daemon does not yet supply these connection assignments. Therefore
the existing installed CLI HTTP-followup gate is a standalone/no-assignment
regression gate, not proof that a user can configure per-connection networking.
Internal context fixtures cannot substitute for that public integration.

`make test-installed-network-client-foundation` runs the public standalone
getter and installed HTTP-followup regressions with race/count3. It deliberately
does not claim to configure connection networking through CLI.

## Remaining integration

Typed profiles and private proxy credentials, repository/snapshot revisions,
public controls and config bundle semantics must be wired to the manager.
Inference, discovery, quota, probes and every actual OAuth code/device/refresh
step must receive and validate the selected context, including daemon-owned
steps with different parents. Local admission changes must not damage upstream
health/quota evidence. Ordinary CLI/TUI and installed public fake-endpoint
workflows must prove those paths. A versioned module-owned relay plan must not
be disguised as a forward proxy or require a provider branch in this manager.

M15 and the overall architecture goal remain open for that work.

Deferred review minor: a comparable value-type custom transport containing NaN
is not equal to itself, so cache lookup can miss repeatedly until the 64-entry
budget rejects it. Normal pointer transports are unaffected; the map remains
bounded. Non-reflexive cache-key rejection is tracked for the next integration
cleanup and is not claimed fixed here.

Subsequent integration cleanup: `554d778` rejects non-reflexive keys before
pool allocation, with observed RED, race/count20 and full regression/vet.
Inherited transports needing no cache remain supported. The minor is resolved.

Primary library references:
[httpproxy](https://pkg.go.dev/golang.org/x/net/http/httpproxy),
[net/http Transport](https://pkg.go.dev/net/http#Transport).
