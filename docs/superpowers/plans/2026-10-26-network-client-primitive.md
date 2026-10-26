# Network client primitive implementation plan

> **For workers:** Main coordinates disjoint workers and owns all Go/gofmt/test/vet/build/install/commits. Tests first, stop for main RED, then implementation. No worker compiles. One final read-only review; main verifies fixes. Continue the full connection-network integration after this foundation, not an architecture-completion claim.

**Goal:** Reusable connection-scoped network client selection with owned pools and revocable bindings, consumed by HTTP transport and public module getter.
**Architecture:** Typed netpolicy Manager publishes immutable assignment views; contextual client overlays preserve supplied clients and use stdlib/x/net proxy selection. No provider branch or new HTTP stack.
**Tech Stack:** Existing Go 1.27, x/net v0.61.0; no dependency changes.
**Spec:** `docs/superpowers/specs/2026-10-26-network-client-primitive-design.md`

## Global constraints

- Inherit/direct/proxy are typed modes; proxy grammar and NoProxy stay in maintained libraries.
- No wire/provider assumptions, no new transport per request, no legacy aliases.
- 8192-byte proxy URL, 32768-byte NoProxy; 65536 assignments and 64 base transports per binding.
- Private proxy credentials never enter default views/errors/formatting.
- All fake/local tests; no actual connection config mutation in this checkpoint.

## Review focus

1. Policy replacement cannot send through an obsolete proxy or silently fall back direct.
2. Repeated requests/reloads do not create new pools or close caller-owned pools.
3. Arbitrary base transports cannot cause map-key panic or silently lose TLS/timeout/dial settings.
4. Invalid updates and secret-bearing URL errors do not corrupt/publish or leak private settings.
5. HTTP follow-up and context cancellation retain both network and credential ownership.

## Task 1: Policy and managed client implementation

Worker A owns new `internal/netpolicy/policy.go`, `policy_test.go`:
Mode/Policy/PolicyView, Validate/View/String/GoString, effective mode and
compiled `proxyFunc() (func(*http.Request)(*url.URL,error),error)`.
Worker B owns new `internal/netpolicy/manager.go`, `manager_test.go`:
Assignment, Manager/NewManager/Replace/Context/Close, private binding,
ManagedRoundTripper and ProxyConfigurer, revocation/owned cache.
Main owns new `internal/netpolicy/context.go`:
private bindingContextKey, HTTPClient/ValidateContext/ContextRevision getters;
worker B supplies binding `client(*http.Client)(*http.Client,error)`,
`validate(context.Context) error` and `revision string`.

- [x] Workers write behavior tests only and report READY; main observes missing-contract RED.
- [x] Implement typed policy and manager with atomic validation-before-publication.
- [x] Main integrates contextual HTTP client getter, transport and public aliases; actual missing-consumer RED→GREEN.
- [x] Focused GREEN, full root/module tests/vet, conformance and focused race/count3; verified foundation `a38307e`.

## Task 2: Review and honest handoff into full integration

- [x] Fresh whole-change review and bounded RED/GREEN correction of CONNECT credential and custom protocol-pool ownership. NaN value-type cache-key minor remains explicitly deferred/bounded.
- [x] Install-all and installed HTTP-followup/public-getter regression passed race/count3 (54.696s); real control=serving=529, bundle v9 valid, config unchanged. No assignment configuration claim.
- [x] Exact foundation acceptance documented; per-connection storage/control/OAuth/CLI/TUI integration remains open in M15/roadmap.

Result: [acceptance](../../NETWORK_CLIENT_PRIMITIVE_ACCEPTANCE.md).

Completion of this finite foundation is not completion of the user goal. The
spec's remaining integration list governs the next implementation stage.
