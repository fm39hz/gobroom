# Guarded provider HTTP follow-ups

## Intent and evidence

Source-backed requirement: BFL submits an image job, reads `polling_url`, then
GETs until Pending becomes Ready/Error/Failed. Fal may GET a separate result
URL after completion. Their provider state machines remain module code; the
host owns networking authority. Current public decoders have no supplied
guarded follow-up transport. `GuardHTTPClient` already supplies lease checks and
redirect refusal but does not restrict direct cross-origin requests.

The source audit also found persisted `ConnectionTransport`/`ProxyPool` rows
are not consumed by runtime networking. This is a distinct open integration
requirement, not functionality proved by retaining an injected HTTP client.

## Decision and alternatives

Use an optional, opaque response-scoped HTTP capability created by the existing
HTTP transport. Reuse its exact client, stdlib HTTP/context/body limits and the
existing lease guard. A module decoder consumes it to implement its own polling
state machine. No provider branch, generic polling DSL or background worker.

A module-owned new client loses configured networking and dispatch authority.
A kernel-owned polling engine couples provider status/result semantics to the
kernel. Both conflict with the extension boundary. This design decision is
delegated by the user's standing authorization; no user workflow choice changes.

## Contract

- `HTTPTransport.Followups *HTTPFollowupPolicy` opts in. Nil preserves today's
  single-dispatch path and creates no capability. Policy is typed module/factory
  configuration, not provider names. Existing extension schema/factory binding
  can expose it without a new manifest category.
  Inspection found transport factories receive only `{}` today. Add the
  ordinary `OperationBinding.TransportOptions` JSON binding, matching other
  primitive options: exact schema validation/factory input, owned copies,
  options-without-transport rejection. Opaque options stay in the installed
  manifest, excluded from secret-free bundle embedding. Test-module defaults
  hidden in Go are not a substitute for configurable provider data.
- Policy fields: `AllowedOrigins []string`, `ForwardHeaders []string`,
  `MaxRequests int`, `MaxResponseBytes int64`. Defaults: 64 requests, 1 MiB per
  response; upper bounds: 1024 requests, 8 MiB, 32 origins and 32 header names.
- `UpstreamResponse.Followups *HTTPFollowups` is runtime-only (`json:"-"`).
  Its fields are private; it cannot serialize credentials, client or lease.
  `Execute(context.Context, UpstreamRequest) (UpstreamResponse, error)` permits
  GET/HEAD only. New mutations/cancellation use their own operation authority.
- A private kernel context carries the selected lease/scope during Execute.
  `GuardTransport` supplies the same context for other guarded callers. No
  capability may be minted without that authority. Inference supplies the
  current lease on every Execute/replay, including after credential refresh.
- Capability creation validates policy before the initial POST, snapshots
  selected request headers and client settings, and retains the originating
  context. It never retains all request headers by default.
- Same origin is allowed; additional exact HTTP(S) origins require explicit
  configuration. Compare normalized scheme/host/effective port; reject URL
  userinfo, fragments, malformed authorities and HTTPS-to-HTTP downgrade.
  Reject unapproved requests altogether, even if the module supplies headers.
  Redirects never follow. This is an origin disclosure boundary, not a sandbox
  for trusted statically linked Go code or a general DNS/SSRF firewall.
- Only explicitly selected initial headers are inherited. Caller headers are
  cloned and override those values. Reject invalid/duplicate/hop-by-hop or
  routing/framing header selections. Request-bound signatures must be freshly
  prepared by an appropriate module; copying a POST signature is not supported.
  Overrides may include Authorization/X-Key on approved origins, but all caller
  headers follow the same routing/framing/hop-by-hop restrictions and reject
  case-insensitive duplicates. The follow-up client has no ambient cookie Jar;
  transport/TLS/proxy/timeout settings are retained, initial client untouched.
  Explicit Cookie/session headers and Content-Type are ordinary selected
  provider headers, not ambient cookie authority. Known provider executors use
  session cookies (Grok web and MiMo preview); credential-presentation metadata
  restrictions must not be reused as a protocol restriction on this capability.
  Host/framing/hop-by-hop headers remain forbidden.
- Every GET uses the original client's transport/proxy/TLS/timeout settings and
  validates the live lease immediately before RoundTrip. Revocation, owner
  replacement, release or expiry prevent subsequent dispatches.
- Caller cancellation and original request cancellation/deadline both apply;
  passing Background cannot escape the owner. Body Close ends derived context
  bookkeeping; failures close request bodies. Bound response reads via stdlib
  MaxBytesReader and keep cancellation active until response-body Close.
- Request budget is shared across the capability and further returned
  capabilities, including concurrent calls. No automatic retry, redirect,
  refresh or job resubmission. Post-submit polling failures remain response
  failures, preserving existing accepted-effect/fallback rules.
  Closing a poll body cleans up only that read's context/hooks, not the shared
  capability. Copies share one budget and immutable original lease. Kernel
  release after rendering invalidates retained capabilities. Each new submit
  or replay mints a separate capability; refresh never mutates old authority.

## Proof and remaining obligations

Root tests pin origin/header isolation, configured proxy retention, guards,
release/revocation, cancellation/deadlines, budgets, body cleanup and policy
ownership. An independent module runs real submit/poll/result transitions
through public setup/Physical/Combo/API/restart and installed CLI workflow;
malformed/failed/unapproved polling never repeats the accepted submit.

No new dependency is needed. This is not a shipped BFL/Fal adapter. Per-connection
proxy selection, NoProxy/pools/relay semantics and their ordinary management
workflow remain explicit follow-up work; this plan cannot close full M15.
