# Requirement-level architecture closure audit

Governing scope: [solution success criteria](SOLUTION_ARCHITECTURE.md#success-criterion),
its [change simulations](SOLUTION_ARCHITECTURE.md#architectural-change-simulations),
and [extension closure](EXTENSION_CONTRACTS.md#closure-criterion). New module,
fixture and manifest code is allowed; new model categories, provider kernel
branches, provider columns or duplicate control lifecycles are not.

This audit distinguishes a source-supported extension point from an executed
semantic composition. A green registry alone does not prove runtime closure.
Live vendor parity and polished product UX remain separate axes.

| Required change family | Current authoritative evidence | Disposition |
|---|---|---|
| New API-key provider and model catalog | Public configured-source/native-data fixtures exercise manifest discovery, ordinary setup/import, account-scoped execution, graph and restart; see [configured source](CONFIGURED_MODEL_SOURCE_ACCEPTANCE.md) | Named boundary verified |
| New OAuth/device/action lifecycle | Independent code/device/opaque-state modules, resource/HTTPS callback paths, activation recovery, resume and replacement race; finite checklist below | Finite C4/SG2 clauses met; live providers separate |
| New client/provider dialect | Independent typed client-failure dialect, audio JSON/multipart ingress, stock semantic normalization/renderers and SG1 tools/budget/scoped-history; [F1](CLIENT_FAILURE_ACCEPTANCE.md), [SG1](SG1_COMPOSITION_ACCEPTANCE.md) | Named semantic boundaries verified |
| New capability/evaluator | Public evaluator/constraint schema and declared transform module; actual absent/unknown/unsupported/insufficient-evidence route exclusion and restart in `capability_extension_test.go`; [installed acceptance](PUBLIC_POLICY_EXTENSION_ACCEPTANCE.md) | Named public workflow verified |
| New quota/error envelope | Typed configurable classifiers and custom external quota sources use exact consumer leases and operation-qualified observations; owner/revision/accepted-effect fences have root and public fixtures | Named contracts/evidence, not every vendor envelope |
| New fallback/ranking strategy | Audit found missing SDK strategy types despite internal registration. Public aliases and independent tests cover configured options, Physical/Combo policy, real selection, rejection/fallback and accepted-effect veto; [installed acceptance](PUBLIC_POLICY_EXTENSION_ACCEPTANCE.md) also reproduced/fixed CLI exact-ref binding | Named SDK/public workflow verified |
| New request/response transform | External configured content/audio/response transform lifecycle fixtures, protected facets, safe-fail-open and committed-output SG5 checklists | Finite SG5 boundary verified |
| New operation/artifact/job family | Public audio/binary, typed jobs/create/status/cancel, scoped handles, prepared bytes, SG6 replay/drain and [guarded follow-up HTTP](HTTP_FOLLOWUP_ACCEPTANCE.md) | Named boundaries verified; per-connection networking below remains open |

## Finite C4/SG2 disposition

The requirement-level source audit maps these normative clauses to actual
root/public fixtures, rather than an unlimited "broader fault composition" list:

- Generic action/schema/revision/single-flight, expiry without frontend, typed
  denial, cancellation-before-driver and late commit/shutdown drain:
  `internal/daemon/authorization_setup_test.go`, `authorization_await_test.go`.
- Code PKCE/nonces/exact callback input and replay; device await/polling/slow-down:
  `internal/provider/authorization_code_test.go`, `device_authorization_test.go`
  and external code/device/opaque-state fixtures.
- Fixed/allocated callback readiness, grants/reservation identity, cleanup,
  changed-owner/cancel/resource faults and explicit HTTPS origin:
  root callback/preparation/resources tests, external `authorization_resources`
  and `authorization_https` fixtures.
- Cross-frontend reattach without another Begin, restart-ephemeral pending
  sessions with durable credentials, CAS/activation recovery and callback versus
  public credential replacement: external resume/activation/callback race cases.
- Ordinary serving after setup/restart, not only registration: external
  generic setup/code/callback/resources/HTTPS modules plus installed CLI gates.

These clauses have named execution records in [M15 evidence](M15_CONFORMANCE.md)
and their acceptance maps. The finite gate is met; full live OAuth deployment,
arbitrary proxy trust, every TUI presentation and unbounded fault combinations
are not silently included in that statement.

## Concrete remaining composition: guarded provider follow-up I/O

The adjacent BFL adapter submits with `x-key`, receives `polling_url`, then GETs
that returned URL with the same header until a terminal state. Its image-handler
context uses process-global fetch. This is a real provider behavior, not an
invented future feature.

This previously missing boundary is now implemented and verified at `1966b5b`.
`UpstreamResponse.Followups` supplies the selected attempt's opaque HTTP read
capability; module-owned state transitions use it without new clients or kernel
provider branches. The [acceptance map](HTTP_FOLLOWUP_ACCEPTANCE.md) covers
same/approved/unapproved origins, selected credentials including session headers,
ambient-cookie exclusion, configured proxy retention, lease/context/body/budget
ownership, accepted-effect no-resubmit and installed CLI/restart. It does not
claim a shipped/live BFL or Fal integration.

## Concrete remaining integration: connection networking

`ConnectionTransport` and `ProxyPool` are persisted but have no runtime read/
selection path. Retaining a module-injected HTTP client is not equivalent to
applying the user's connection settings. Resolve typed network policy through
the repository/snapshot and shared execution client boundary, with ordinary
management and lifecycle ownership, then prove inference, discovery, quota,
probes and OAuth setup/refresh use the selected connection's network path.
Reuse the existing net/http and x/net proxy primitives; do not hand-maintain
NoProxy parsing or add a second provider-specific dispatch stack.

The [managed client foundation](NETWORK_CLIENT_PRIMITIVE_ACCEPTANCE.md) at
`a38307e` now supplies typed proxy selection, owned pools, context getters and
revocable runtime bindings, with actual proxy/TLS/CONNECT/HTTP2 evidence. It is
not yet supplied from those persisted rows. The independent public getter and
installed no-assignment gate prove compatibility/regression boundaries only;
they do not close this cross-consumer integration requirement.

Unspecified relay fields must not silently become supported or be preserved as
an inert compatibility promise. Decide their typed semantics from actual source
requirements before enabling them. M15/runtime architecture closure remains
open for this integration and its evidence, not an unbounded polling fault matrix.
