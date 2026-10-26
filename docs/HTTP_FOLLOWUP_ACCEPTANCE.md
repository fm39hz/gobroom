# Provider-owned guarded HTTP follow-ups

Scope: [design](superpowers/specs/2026-10-25-guarded-http-followups-design.md)
and [plan](superpowers/plans/2026-10-25-guarded-http-followups.md).

Verified source `1966b5b` on 2026-10-26: fresh full root/independent-module
tests, both vet runs and literal conformance passed. Focused race/count3 passed
for kernel (1.665s), provider options (2.229s) and the independent module
(23.138s). After `make install-all`, the installed CLI gate passed race/count3
in 56.952s. Real daemon status was `ok`, control=serving=528, persistence faults
zero; bundle v9 validated and the before/after config/credential fingerprint
matched. No live vendor inference was called.

The preceding full run was interrupted and its temporary logs disappeared;
these results come from the fresh run, not an assumption about that process.
The final independent read-only review found no concrete defects. Source-backed
session-header and typed-default binding corrections then received actual
RED→GREEN tests and the fresh complete verification above.

## What changed

An opted-in HTTP transport returns an opaque `HTTPFollowups` capability with
the accepted response. A decoder implements the provider's Pending/Ready/Failed
and result-download semantics. The kernel does not implement a polling DSL,
provider state machine, scheduler worker or provider-name dispatch branch.

```text
selected connection lease + configured HTTP client
  -> initial request -> accepted response + bounded read capability
  -> module decoder -> approved GET/HEAD -> poll/result response
  -> existing semantic events -> client renderer
```

The capability retains the originating client transport/proxy/TLS/timeout,
selected headers, exact approved origins, live lease and caller lifetime.
No ambient cookie jar or automatic redirects/retries are inherited. Selected
headers are opt-in, including on the same origin. Explicit additional origins
do not authorize HTTPS downgrade. New mutations use a separately admitted
operation; these follow-ups are GET/HEAD only.

Explicit session-cookie forwarding is configurable like Authorization; a
cookie jar remains disabled and unapproved origins still receive no request.
This separates protocol headers from ambient client authority. Known source
executors use cookie credentials; forbidding Cookie at this layer would impose
an unnecessary provider-specific limitation. Zero/default policy fields omit
unset JSON values and bind through the same typed schema/factory.

Limits default to 64 requests and 1 MiB per response; configured ceilings are
1,024 reads and 8 MiB per response, 32 additional origins and 32 header names.
Copies and subsequent responses share the request budget. Body Close cleans
one read's derived context; request cancellation or lease release/expiry/live
revocation removes authority from every retained copy. A fresh submit/replay
gets a new capability, never updates old authority.

Lease invalidation fences subsequent dispatches; it does not itself interrupt
an HTTP read already dispatched. Owner/caller cancellation controls active
reads. Client fields are snapshotted while a custom RoundTripper remains a
shared, caller-owned concurrency-safe object; arbitrary transport internals
are not deep-cloned, preserving normal connection-pool ownership.

Typed `OperationBinding.TransportOptions` now reaches existing transport
schema/factory binding. The public fixture does not hide policy in a Go closure.
Registration/getter copies prevent option mutation; options without a transport
are rejected. Opaque transport options stay in the installed manifest instead
of being embedded into a secret-free configuration bundle.

The implementation uses existing stdlib HTTP/context/body limits and the pinned
`x/net/http/httpguts` validator. No dependency or custom HTTP/DNS parser is added.
Nil follow-up policy creates no capability. An authority context is supplied
per Execute, not a new process-wide networking singleton.

## Evidence anchors

- `internal/kernel/http_followups_test.go`: actual HTTP transport, explicit
  origin approval/downgrade rejection, selected/overridden headers, ambient Jar
  exclusion, real proxy/redirect handling, live dispatch fences, release/expiry,
  shared concurrent/default budget, bounded reads/body ownership, both parent
  contexts/deadlines/client timeout, failure cleanup and private formatting.
- `internal/provider/transport_options_test.go`: typed manifest options reach
  the factory, registered schema rejection, owned copies, missing recipient and
  opaque-option portability exclusion.
- `examples/external-provider-module/http_followup_test.go`: independent module
  uses existing OpenAI codec/event decoder/rendering with a distinct provider
  wire envelope. Public provider/connection/custom/Physical/Combo configuration
  reaches the real HTTP endpoint and survives restart. Fake same-origin and
  approved cross-origin polling and a separate result GET traverse the supplied
  proxy. Unapproved/failed/malformed polling never repeats an accepted submit
  or calls the configured fallback; real client cancellation reaches the poll.
  Installed cases exercise export/validate/apply using the real CLI.

The ambient Jar test also reproduced a pre-existing nil-header panic in the
initial HTTP transport. The fix clones/initializes request headers before
`http.Client.Do`; it does not weaken the fixture or mutate a shared header map.

## Repeatable acceptance

```sh
make install-all
GOBROOM_TEST_CLI=/absolute/path/to/gobroom make test-installed-http-followups
```

The installed gate runs independent/installed cases three times with race
detection. Full root/module tests, both vet runs and literal conformance remain
separate regression gates. All providers/accounts/HTTP servers used here are
temporary fixtures; no live paid inference or real credential edits are needed.

## Remaining product and architecture scope

This is a BFL/Fal-shaped extension proof, not a shipped/live image adapter or
universal async provider parity. Its configured proxy is the transport's
injected client. Persisted connection transport/proxy-pool/NoProxy/relay
configuration is **not yet connected to runtime dispatch**. That missing
integration has to be implemented and exercised via ordinary management,
including discovery/quota/probes, before claiming full networking closure.

CLI/TUI workflow polish, live provider breadth, long-running job persistence,
alternate storage and whole-product saturation/soak remain separate acceptance
axes. A finite follow-up capability does not close all M15 or the user goal.
