# Passive health, limits and adaptive routing contract

Status: target runtime contract. The runtime path now preserves classified
outcomes through the kernel, retains scoped route evidence, honors exact reset
times, applies bounded feedback ranking, captures TTFT/throughput and persists
quota snapshots asynchronously. A daemon start → manifest-classified HTTP
failure → shutdown/reopen fixture proves both body quota and header rate-limit
windows survive restart, restore connection-scoped cause, and gate the route
until reset. Route/model, connection and provider health scopes are persisted
independently; restart restoration retains the original scope rather than
promoting a single-model failure into a connection outage. Generic conflict
precedence is covered; broader provider-envelope coverage remains. Quota polling is opt-in and opportunistic enrichment is
singleflight/cooldowned after real quota/rate-limit evidence.

Health observations are coalesced by breaker identity in a bounded asynchronous
writer. Inference does not wait on SQLite. Each write gets a short bounded
retry; repeated failures move the latest scope snapshot to a size/record-bounded
0600 spool beside the database (or at `--runtime-spool`). The daemon replays
pending entries with backoff across restart. After 12 failed retry cycles a
record is retained as a dead letter; `gobroom persistence status` reports it
and `gobroom persistence retry` requeues it. Queue/spool saturation and spool
filesystem failures are reported to the daemon log. Shutdown drains accepted
observations after the kernel has stopped producing them. If both SQLite and
the spool are unavailable/full, the failed write is logged and cannot be
recovered automatically.

## Principle

GoBroom does not continuously ping providers to decide whether they are
healthy. Real inference attempts are the primary evidence source:

```text
real request attempt
  -> observation
  -> typed outcome classification
  -> scoped breaker and limit updates
  -> performance observation
  -> eligibility and ranking for future requests
```

No network healthcheck runs by default. Explicit user tests remain available,
and provider quota APIs may be queried opportunistically after evidence of a
quota/rate-limit failure. Expiry cleanup and local state decay are allowed
background work because they do not contact providers.

## Separate projections

One attempt can update several projections, but they are not one field:

```text
health/status  can the target be attempted, and why?
limits         which request/token/quota windows apply, and when do they reset?
performance    how has this route/connection behaved for comparable requests?
priority       how should eligible candidates be ordered under the chosen policy?
```

Static user priority is configuration. Adaptive preference is derived runtime
state and never overwrites static configuration.

## Attempt observation

Every upstream attempt produces a structured observation across its lifecycle:

```text
AttemptObservation {
  requestId
  physicalModel
  routeId
  connectionId
  requestClass

  startedAt
  headersAt?
  firstByteAt?
  completedAt?

  phase: prepare | connect | headers | stream | complete
  statusCode?
  providerErrorCode?
  responseHeaders
  errorBodyExcerpt?

  inputTokens?
  outputTokens?
  reasoningTokens?

  clientCancelled
  responseCommitted
}
```

Raw credentials and unbounded bodies never enter this event. Provider parsers
receive only bounded evidence needed to classify outcomes and extract limits.

## Classified outcome

```text
ClassifiedOutcome {
  result: success | partial_success | failed | cancelled
  cause:
    request_invalid | capability_mismatch | model_not_found
    authentication | permission | billing
    quota_exhausted | rate_limited
    provider_capacity | provider_overloaded
    timeout | network | upstream_protocol | stream_failure | unknown
  scope
  retryAction
  deadline?
  limitWindows[]
  confidence
  evidence
}
```

Cause describes what happened. Retry action is a policy result:

```text
same_connection | another_connection | another_route | another_model | never
```

## Failure scope

Outcome scope determines which targets become ineligible or penalized:

```text
request
route
route + connection
route + connection + model
connection
provider node
provider
global
```

| Outcome | Scope |
|---|---|
| Invalid user payload shared by all routes | request; no health penalty |
| Upstream model ID not found | route/model; persistent invalidation |
| Expired or invalid API key | connection |
| Per-account per-model quota exhausted | connection + model |
| Account credit exhausted | connection |
| One regional endpoint unavailable | provider node/route |
| Provider-wide overload | provider |
| Client cancellation | neutral; no health penalty |

The kernel never assumes every HTTP 429 has the same scope or cause.

### Exact operation dimension

`operation` scopes feedback to the selected route/connection and exact
operation ref (including contract version). A transport, decode or stream
failure defaults to this scope; it does not establish that another action is
unavailable. HTTP evidence can select operation, route, connection or provider
scope through the shared classifier options. Authentication rejection remains
connection-scoped by default. Request-only failures do not enter durable health.

Operation identity is attached before scheduler eligibility/ranking, not only
after a candidate is selected. Typed breaker keys, single-flight half-open
admission, generation fences, queue coalescing and durable spool identities all
retain that exact ref. A successful status request cannot clear cancel/create
evidence. An actual successful half-open trial may recover only its own expired
broader gates; publishing success precedes releasing that trial.

The normalized quota snapshot has an optional exact `operationRef`. Zero means
operation-independent evidence, not an inferred default operation. The same
provider/account/model/window can therefore hold separate operation budgets
alongside a true account budget. Classification-scoped limit windows inherit
the current operation; provider quota-source modules may emit an exact ref
explicitly. Shared HTTP classifier configuration accepts `operation` on scope
selectors without provider names in the kernel.

SQLite stores operation health and quota independently of broader runtime
tables. Operation versions and observation freshness are part of the write
contract; reset/delete and restart retain the original dimensions. The ordinary
health view contains `operations` per route, while quota records expose their
exact ref through IPC/CLI/TUI. No polling or active-health bypass is introduced.

Adaptive workload classes and session-affinity keys also include the exact
operation. Fast status calls cannot supply cold create rankings with unrelated
latency samples or pin them to a status route. Comparable class evidence may
still boost a source without modifying the user's durable order. Ranking
freezes each score once and reads only candidate-specific statistics rather
than copying every route's telemetry on the request path.

## Limit windows

Quota, rate limit, concurrency and credit state share a typed window contract:

```text
LimitWindow {
  kind:
    requests | tokens | credits | concurrency
    daily_quota | weekly_quota | billing_balance
  scope {
    providerNodeId?
    connectionId?
    modelRef?
  }
  name: burst | primary | secondary | session | daily | weekly | custom
  limit?
  used?
  remaining?
  resetsAt?
  retryAfter?
  source: response_header | success_body | error_body | quota_api | inferred
  routingEffect: enforce (default) | observe
  confidence
  observedAt
}
```

Several windows can apply simultaneously. A route is blocked when an applicable
`enforce` window is exhausted; `observe` windows are retained and exposed but
never block. A later real attempt with enforced response evidence can still
override an older advisory report for the same window.

## Passive limit collection

Quota window conflict resolution:

```text
newer observation timestamp
  -> wins over older evidence for the same provider/connection/model/window
  -> equal timestamp: response header > success body > error body > quota API > inferred
```

Quota API observations are timestamped when the fetch starts, so a slow
enrichment cannot overwrite a later real inference response. Different scopes
and named windows remain separate entries; a broad provider snapshot never
erases a more specific connection/model window. SQLite applies the same
freshness/authority rule atomically, so out-of-order asynchronous writes cannot
reintroduce an older value.

The generic HTTP/JSON classifier recognizes `Retry-After` (delta or
HTTP-date), common rate-limit headers, and common JSON error-envelope fields
for quota codes, reset timestamps and retry delays. Root metadata is merged
with a nested `error` object field-by-field (nested values win; absent nested
values retain outer evidence); repeated `details` evidence is combined across
both levels. An unrecognized nested shape cannot discard valid outer reset,
code or retry signals. Typed manifest options can
override JSON pointers, add quota code/type/message signals and name a limit
window, map multiple independent quota windows from provider-specific response
headers (`limitHeaders`, including exact status-to-exhausted mappings and
absolute or relative resets), or declare provider-specific quota HTTP status
codes, without changing the kernel or duplicating the classifier. A configured
window reset only drives the global retry deadline when exhaustion is observed
(or when no remaining/status field is configured); an allowed status or
positive remaining value cannot lengthen another window's cooldown. Explicit
quota evidence on configured 4xx statuses overrides generic auth/conflict
classification; ordinary
401/403/404/408/409/429/5xx behavior remains distinct and its coarse class
matches the richer cause. Ordered `scopeSignals` can map normalized
code/type/status/message evidence or provider-specific JSON Pointer field
matchers to a typed breaker scope. Values within a field matcher are
alternatives; multiple field matchers are conjunctive; the first matching rule
wins, then cause-specific and default scopes apply. Unknown signals retain the
conservative route scope. The runtime registry preserves `ClassifyOutcome`;
tests prove evidence reaches route eligibility and expires at reset. Shapes requiring transformations beyond
these common options still need a reusable extractor primitive, not a
provider-name branch in the kernel.

### Opportunistic quota enrichment

```text
real attempt returns quota-like 409/429
  -> classifier requests enrichment
  -> singleflight fetch for the relevant connection/model
  -> exact remaining/reset windows recorded
  -> inference fallback continues independently
```

Enrichment is deduplicated with `x/sync/singleflight`, detached from the
downstream request cancellation, and bounded by a 15-second default timeout.
Its per-route cooldown cache is capped at 8192 keys by default; stale entries
are pruned before the oldest live key is evicted. Its failure never breaks an
inference response. Periodic quota polling is disabled by default;
providers that truly require scheduled refresh must opt into an explicit
policy rather than inheriting a daemon-wide ticker.

## Deadlines and provenance

```text
BlockDeadline {
  at?
  source:
    retry_after | rate_limit_header | error_body
    quota_api | estimated_backoff | permanent
  confidence: authoritative | strong | inferred
}
```

Deadline precedence:

```text
authoritative provider reset
  > Retry-After date/seconds
  > rate-limit reset header
  > provider retry delay in the error body
  > opportunistic quota API
  > category-specific estimate
```

For the generic HTTP/JSON classifier, an explicit reset timestamp in the error
body wins, then a valid `Retry-After`, then `X-RateLimit-Reset`, then a
structured body retry delay. The selected header reset is also retained on the
typed rate-limit window, including when the response omits a remaining count.
Expired or malformed timestamps do not mask a lower-precedence future
deadline.

Authoritative reset timestamps are not capped. Exponential backoff and maximum
delay apply only to estimates. Small jitter may be added when reopening to
avoid a reset-boundary thundering herd, but the reported reset remains visible
unchanged.

## Passive circuit breaker

```text
UNKNOWN
  ├─ real success -> CLOSED / available
  └─ real failure -> classify
                       ├─ transient -> OPEN until estimated deadline
                       ├─ limit     -> OPEN until exact reset
                       └─ config    -> INVALID until config/discovery changes

OPEN
  -> deadline expires
  -> HALF_OPEN
       ├─ one real request succeeds -> CLOSED
       └─ one real request fails    -> OPEN with new evidence/deadline
```

Half-open permits one in-flight trial for the breaker key. Other concurrent
requests use alternatives, preventing a stampede after reset. With no traffic,
no probe is sent; observations become stale rather than magically healthy.

## Success and neutral outcomes

HTTP 2xx headers alone are not success:

```text
headers accepted -> first byte -> stream/protocol completes -> success
```

| Event | Runtime effect |
|---|---|
| Complete valid response | success and performance sample |
| Evidenced provider-origin stream failure | operation-scoped reliability penalty; no success performance sample |
| Transform, renderer, client-write, or unknown-origin failure | neutral unless the wrapped evidence identifies a provider fault |
| Client cancels after first byte | neutral cancellation |
| Operation deadline during provider work | operation-scoped timeout; local transform/render deadline remains neutral |
| Empty or malformed upstream response | upstream protocol failure |
| Invalid client payload | request failure; route neutral |

Success reward is emitted only at the completion boundary defined by the
adapter/stream contract. Provider usage observed before client transformation
is retained if rendering later fails or the caller cancels, with terminal
`error` or `cancelled` status when nonzero usage was reported. This accounting
does not create a success health/performance observation or authorize fallback
after an accepted upstream effect. Unknown usage is not fabricated. A decoder
that ignores a callback error cannot erase the first latched response failure;
ambiguous post-transform validation remains unknown-origin and does not receive
a guessed provider penalty.

## Derived status

Status is a projection over observations, breakers, limits and freshness:

```text
unknown | available | degraded | blocked | misconfigured | disabled | stale
```

```text
DerivedStatus {
  state
  cause?
  scope?
  since?
  blockedUntil?
  confidence
  lastAttempt?
  lastSuccess?
  successRate?
  limits[]
  nextEligibleAt?
}
```

`health.list` implements this projection for one route. Each view carries the
route's label, provider and account, and a `state` derived when it is read, from
the same evidence that admits requests:

| State | The route is |
|---|---|
| `healthy` | usable; its last attempt succeeded |
| `recovering` | usable; its last attempt failed and the cooldown is over |
| `untested` | usable; no attempt since its configuration changed |
| `degraded` | usable for some operations, blocked for others |
| `cooldown` | skipped until `cooldownUntil` |
| `invalid` | skipped until its configuration changes |

A block found by one route of an account or provider shows on every listed route
it stops, including refused credentials; `blocker` holds its cause, scope, error
and end. The top-level evidence stays operational, so authentication trouble
never hides it. Quota windows are separate evidence and stay in `quota.list`.

Physical and provider status are aggregates:

```text
Physical available  at least one compatible source is eligible
Physical degraded   only a subset is eligible or reliability regressed
Physical blocked    every compatible source is temporarily blocked
Physical invalid    no valid source binding remains
```

## Static priority and adaptive preference

```text
base priority       durable user intent/source order
adaptive evidence   ephemeral preference learned from real attempts
effective order     result of an explicit ranking policy
```

Runtime feedback never rewrites base priority. Candidate order is explainable
as a lexicographic policy:

```text
1. hard eligibility
2. session/cache affinity
3. health tier
4. user priority tier
5. adaptive score
6. original order
```

### Positive feedback

- **Session affinity:** a strong, short-lived preference for a route/connection
  that succeeded in the same conversation, preserving continuity, warmth and
  provider cache.
- **Global adaptive preference:** a smaller decaying preference based on
  completed success, TTFT, throughput, latency, reliability and quota headroom.

One success never permanently promotes a route. Failure penalties are stronger
than success rewards; both decay. Performance affects ranking only after
minimum sample and freshness requirements are met.

### Ranking modes

```text
strict_order          static order; failures only remove blocked candidates
adaptive_within_tier  adaptive ranking within user priority tier (default)
adaptive_global       adaptive ranking may cross tiers
lowest_latency
highest_throughput
lowest_cost
quota_preserving
```

### Exploration

Pure positive feedback creates a monopoly. Adaptive policies allow bounded
exploration of eligible stale/new routes:

- unknown routes are not unhealthy;
- blocked/incompatible routes are never exploration candidates;
- low-confidence routes receive limited safe traffic;
- high-risk requests may disable exploration;
- original order is the fallback when confidence is insufficient.

Bandit algorithms are deferred until deterministic bounded
boost/decay/exploration is measured and explainable.

## Request-class performance

Performance observations are bucketed where request shape materially changes
behavior:

```text
RequestClass {
  modality: text | vision | other
  context: small | medium | large | very_large
  effort: none_low | medium | high_plus
  tools: bool
  stream: bool
}
```

If a bucket lacks samples, ranking falls back to broader route/connection
aggregates and then static order.

```text
PerformanceSummary {
  sampleCount
  observedAt
  window
  ttftP50/P95
  outputTokensPerSecondP50/P95
  latencyP50/P95
  completionRate
  rateLimitRate
}
```

## Provider primitives

Provider manifests compose:

```text
outcomeClassifier
limitExtractor
quotaEnricher
deadlineParser
healthPolicy
```

```json
{
  "runtime": {
    "outcomeClassifier": "openai-json",
    "limitExtractor": "openai-rate-limit-headers",
    "quotaEnricher": "antigravity-on-limit",
    "healthPolicy": "passive-default"
  }
}
```

Adding provider-specific parsing does not add provider-name branches to the
kernel.

## Error examples

### 429 with Retry-After

```text
cause       rate_limited
scope       classifier-defined connection/model scope
deadline    exact Retry-After
action      try another eligible connection/route
```

### Quota exhausted with reset timestamp

```text
cause       quota_exhausted
scope       connection + model + named window
deadline    exact reset timestamp
limit       remaining=0
action      no retry before reset
```

### Provider overload

```text
cause       provider_capacity
scope       provider or provider node
deadline    short estimated backoff
action      fallback to another provider
```

It is not recorded as user quota merely because the status is 429.

### Authentication failure

```text
refreshable credential -> refresh once -> retry same connection once
refresh fails/static key invalid -> misconfigured until credential changes
```

### Model not found

```text
route/model invalid -> persistent invalid -> clear on discovery/config change
```

### Invalid request

If every conforming route would reject the same payload, the failure is
request-scoped and terminal; it does not penalize route health.

## Aggregate client errors

When no route remains:

```text
all compatible routes quota/rate-limited -> HTTP 429
all compatible routes transient/capacity -> HTTP 503
all compatible routes misconfigured      -> HTTP 503 + control diagnostic
no route satisfies request capabilities  -> HTTP 422
```

`Retry-After` and `next_eligible_at` use the earliest authoritative or
high-confidence time at which a compatible route can become eligible. Public
diagnostics are redacted; full details are available only through authorized
control IPC.

## Persistence and concurrency

Persist compact summaries:

```text
active breaker deadlines
limit windows
last classified outcome
EWMA/histogram summaries
sample counts
last attempt/success timestamps
```

Raw attempt history has bounded retention. On restart, unexpired exact resets
remain active, expired blocks disappear, performance scores decay and stale
routes become unknown/degraded rather than healthy.

Updates are scoped by breaker/observation key and never hold a global lock over
upstream I/O. Persistence is bounded/asynchronous and cannot delay first byte
or stream completion.

## Runtime interfaces

```text
AttemptObserver
  ObserveStart
  ObserveHeaders
  ObserveFirstByte
  ObserveComplete
  ObserveFailure

OutcomeClassifier
  Classify(AttemptObservation) -> ClassifiedOutcome

EligibilityPolicy
  Evaluate(route, request, runtime) -> Eligible/Reason

RankingPolicy
  Rank(eligibleRoutes, request, runtime) -> orderedRoutes

FailureTransitionPolicy
  Next(outcome, remainingCandidates) -> retry/fallback/return
```

The `Gate`/`MarkFailure` methods remain the small eligibility boundary; richer
runtime behavior enters through the typed outcome observer and ranker.

## Management UX

Route status explains state and effective order:

```text
orca/deepseek-v4-flash
  state        blocked
  reason       weekly quota exhausted
  scope        account + model
  reset        2h 31m
  confidence   authoritative
  source       quota API after HTTP 429

  performance
    success    97.2% / 142 samples
    TTFT       820ms p50
    output     48 tok/s p50

  priority
    base       tier 1 / position 2
    effective  position 3
    reason     quota-blocked
```

Physical aggregate:

```text
deepseek-v4-flash
  27/33 available
  3 rate-limited
  2 quota exhausted
  1 invalid model
  next recovery 18s
```

The TUI supports manual test, disable, unblock and policy selection, but does
not hide evidence/provenance behind a generic “healthy” badge.

## Architectural invariants

1. No synthetic network healthcheck runs by default.
2. Client errors and cancellation do not degrade route health.
3. Every non-neutral health transition has cause, scope, evidence and confidence.
4. Authoritative reset times are not capped or replaced by local estimates.
5. Quota/rate-limit evidence does not implicitly block an entire provider.
6. A streamed attempt succeeds only at the adapter completion boundary.
7. Hard eligibility runs before adaptive ranking and strategy selection.
8. Runtime feedback never mutates durable user priority.
9. Positive feedback is bounded, decayed and confidence-gated.
10. New or stale routes are unknown, not unhealthy or healthy.
11. Half-open permits one real trial for the scoped breaker key.
12. Provider quirks live in classifier/extractor/enricher primitives.
13. Outcomes from a request pinned to an obsolete provider/credential/model
    generation cannot update health, quota or performance for the active route.

Authentication, permission and model-not-found rejections are persistent
invalidations at their classified scope, not cooldowns that periodically send
the same failing request again. Credential/provider configuration changes
reset their affected health and quota state; successful model discovery clears
a model invalidation only for upstream IDs present in the returned catalog. A client
request-validation error never invalidates provider health.

Persisted feedback is valid only for the opaque provider/credential/model
generation that produced it. Generationless or stale rows are treated as
unknown, and late outcomes, usage, or quota enrichment from an older immutable
request snapshot cannot change routing for the current configuration.

## Delivery sequence

1. Introduce AttemptObservation and ClassifiedOutcome contracts.
2. Extract passive limit windows from real response headers and bodies.
3. Replace route-only cooldowns with scoped breakers and half-open trials.
4. Derive explainable route/connection/Physical/provider status projections.
5. Record passive performance summaries by request class.
6. Add session affinity and bounded adaptive-within-tier ranking.
7. Add opportunistic quota enrichers with singleflight/cooldown.
8. Disable daemon-wide periodic quota polling by default. The daemon exposes
   an explicit `--quota-poll` opt-in for providers that require it.
9. Expose evidence, limits, effective order and policy controls in IPC/TUI.

## Remaining implementation gaps

- Scoped route/connection/provider breaker state, scope-preserving SQLite
  persistence/restoration and one-real-request half-open trials are implemented.
- Health-event persistence is non-blocking and coalesced by typed scope; queue
  saturation and SQLite failures are visible in daemon logs, and accepted work
  is drained during orderly shutdown. Bounded retry, a durable bounded spool,
  dead-letter retention and CLI inspection/requeue are implemented. Failure of
  both SQLite and the spool remains an explicit unrecoverable-storage case.
- Request-class performance summaries are held in a bounded in-memory EWMA
  book; durable request-class performance evidence is not complete.
- Rich aggregate Physical/provider status projections and log streaming are
  not complete; route-level health and usage evidence are durable and exposed
  through IPC/CLI/TUI.
- Runtime ranking uses bounded success/failure feedback plus request-class
  performance when at least two class samples exist, falling back to route
  aggregate otherwise.
- User priority and runtime preference are not yet exposed in the control UI.
- Status does not explain aggregate cause, confidence or next eligibility.
