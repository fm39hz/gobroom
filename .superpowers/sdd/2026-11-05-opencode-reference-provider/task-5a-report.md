# Task 5A backend typed diagnostics report

Status: DONE_WITH_CONCERNS

## TDD evidence

The restored Task 4 baseline was tested before implementation.

RED command:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./cmd/gobroomd -run TestProviderRefusalProjection -count=1
# github.com/fm39hz/gobroom/cmd/gobroomd [build failed]
cmd/gobroomd/provider_refusal_test.go:19:21: undefined: kernel.ClientFailureRefusal
cmd/gobroomd/provider_refusal_test.go:23:31: undefined: runtimehealth.WrapRouteRefusal
cmd/gobroomd/provider_refusal_test.go:28:17: diagnostics.Refusal undefined (type kernel.ClientFailureDiagnostics has no field or method Refusal)
cmd/gobroomd/provider_refusal_test.go:43:48: undefined: kernel.ClientFailureRefusal
FAIL
```

Focused GREEN commands and outputs:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./cmd/gobroomd -run TestProviderRefusalProjection -count=1
ok   github.com/fm39hz/gobroom/cmd/gobroomd 0.013s

GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime -run 'Test(PolicyRefusalProjection|PolicyRefusalProjectionIncludesHealthOnlyLocalRetry)' -count=1
ok   github.com/fm39hz/gobroom/internal/runtime 0.009s

GOCACHE=/tmp/gobroom-go-cache go test -race ./internal/runtime -run 'Test(PolicyRefusalProjection|PolicyRefusalProjectionIncludesHealthOnlyLocalRetry)' -count=1
ok   github.com/fm39hz/gobroom/internal/runtime 1.044s

GOCACHE=/tmp/gobroom-go-cache go test ./internal/kernel ./internal/ingress ./internal/api ./cmd/gobroomd -run 'Test(ClientFailure|DefaultPublicJSON|PublicJSON|ProviderRefusal)' -count=1
ok   all four packages

GOCACHE=/tmp/gobroom-go-cache go test ./... -run '^$' -count=1
ok   all root packages (compile-only)

GOCACHE=/tmp/gobroom-go-cache go vet ./...
(no output; exit 0)
```

The required full root suite was also run once with `GOCACHE=/tmp/gobroom-go-cache go test ./...`. It could not complete in this restricted environment: existing tests that bind Unix/TCP listeners fail with `setsockopt: operation not permitted` or `httptest: failed to listen ... operation not permitted`. No product assertion failed before those environment-bound fixtures.

## Changes

- Restored `internal/runtime/policy.go` to committed Task 4 baseline `2781fe6` using `apply_patch`; retained only fresh backend changes.
- Removed only the Task 5 post-execution fresh-Resolve wrapper from `internal/daemon/daemon.go`; group CRUD and deletion guards remain.
- Added bounded typed `kernel.ClientFailureRefusal` data to existing `ClientFailureDiagnostics`, with clone/validation/privacy limits and JSON renderer support.
- Added generic kernel `ExecutionFailure` context carrying frozen serving snapshot version, exact operation, and operation-compatible candidates. It preserves `errors.Is(ErrNoRoute)`.
- Added runtime projection using one quota applicability predicate for eligibility and explanation, deterministic route deadline aggregation, health-only local cooldowns, conservative scope/reset authority, and no provider text.
- Added public JSON/server, control-projection, privacy, empty-graph, unknown/local retry, and multi-route regression coverage.

## Interfaces for chunk B

- Public JSON failure envelope: `error.refusal` is an optional typed object with `cause`, `effectiveScope`, `scopeKnown`, `resetAuthority`, `upstreamResetAt`, `localRetryAt`, and `nextAction`.
- Control route explanations expose the same object as optional `refusal`; absence remains the safe signal for empty graphs or non-aggregate cases.
- `kernel.ExecutionFailureForError(err)` exposes frozen candidates/operation/snapshot version to host-side wrappers without binding kernel to runtime storage.
- `runtime.WrapRouteRefusal(err, *kernel.ClientFailureRefusal)` is typed and preserves `ErrNoRoute`; it does not authorize retry or clear state.

## Remaining concerns

- Full runtime/public listener suite needs an unrestricted test environment; no install, service restart, live provider, real DB, or original-app access was used.
- The projection deliberately reports `unknown` when upstream scope/reset provenance is not explicit; retained reset timestamps from an unproven source are not upgraded to authority.
- Chunk B owns CLI/TUI/CAS work and remains untouched except for consuming these contracts.

## Task 5A fix1 correction

Status: verified; commit pending.

Chronology evidence from the first pass is preserved: `git log --oneline -3` showed `c9167eb` on top of `2781fe6`; the worker then used `apply_patch` to restore `internal/runtime/policy.go` to `2781fe6` and removed only the daemon post-execution wrapper before the first new test. The earlier compile RED above is the genuine missing-contract RED. It is not being relabeled as a behavioral RED.

New behavioral RED commands:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime -run TestPolicyRefusalProjectionPairsWinningDeadlineWithItsAuthority -count=1
--- FAIL: TestPolicyRefusalProjectionPairsWinningDeadlineWithItsAuthority
    policy_test.go:251: winning timestamp was paired with the wrong authority on attempt 0: ... ResetAuthority:"quota_api", UpstreamResetAt:2026-11-06T15:00:00Z
FAIL

GOCACHE=/tmp/gobroom-go-cache go test ./internal/kernel ./internal/ingress -run 'Test(ClientFailureRefusalUsesClosed|FailureRendererRejectsNonNative)' -count=1
--- FAIL: TestClientFailureRefusalUsesClosedSemanticValues
    client_failure_diagnostics_test.go:150: non-native refusal was accepted: ... Cause:"provider-acme"
--- FAIL: TestFailureRendererRejectsNonNativeRefusalMetadata
    failure_test.go:208: failure context accepted non-native refusal metadata
FAIL
```

Focused GREEN results:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime -run TestPolicyRefusalProjectionPairsWinningDeadlineWithItsAuthority -count=1
ok   github.com/fm39hz/gobroom/internal/runtime 0.010s

GOCACHE=/tmp/gobroom-go-cache go test ./internal/kernel ./internal/ingress -run 'Test(ClientFailureRefusalUsesClosed|FailureRendererRejectsNonNative)' -count=1
ok   both packages

GOCACHE=/tmp/gobroom-go-cache go test ./internal/kernel ./internal/ingress ./internal/runtime ./internal/api ./cmd/gobroomd -run 'Test(ExecutionFailureRetains|PolicyRefusalProjection|ClientFailureRefusal|FailureRendererRejectsNonNative|DefaultPublicJSON|PublicJSON|ProviderRefusal)' -count=1
ok   all five packages

GOCACHE=/tmp/gobroom-go-cache go test -race ./internal/kernel ./internal/runtime -run 'Test(ExecutionFailureRetains|PolicyRefusalProjection)' -count=1
ok   both packages

GOCACHE=/tmp/gobroom-go-cache go test ./...
ok   all root packages (approved socket/cache run)

GOCACHE=/tmp/gobroom-go-cache go test ./...
ok   example.com/gobroom-external-provider (15.202s)
```

The independent-provider proof is characterization/integration coverage because the generic execution propagation already existed at `c1fcb62`: the public SDK-only fixture executes a real external module through the daemon, triggers a real Retry-After cooldown, receives typed public 503 JSON, and reads typed `routes.explain` IPC data. It also retains the existing accepted-response/no-replay test. The kernel fixture publishes snapshot 2 during execution and proves the returned `ExecutionFailure` remains pinned to snapshot 1, exact `example` operation semantics, and source route A. This closes the Task 6 independent-provider execution/frozen-context gate; do not duplicate it in Task 6.

Fix1 changes: winning deadline timestamp and authority are updated as one candidate; refusal values use closed cause/scope/authority/action allowlists plus pointer/authority consistency; invalid optional refusal data is rejected by the real ingress renderer and dropped by the error-boundary extractor. No provider text, route IDs, secrets, retry/effect authority, group/CAS, CLI, or TUI behavior changed.

Residual concern: the external fixture's public failure dialect is JSON (with IPC control proof); existing root SSE renderer/cancellation/post-commit suites remain covered by the successful full root run, but no new provider-specific SSE wire is invented for this independent job dialect.

## Task 5A fix2 correction: deterministic equal-deadline ties

Status: verified; commit pending.

Behavioral RED on base `988f2c6`:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime -run 'TestPolicyRefusalProjectionTies' -count=1
--- FAIL: TestPolicyRefusalProjectionTiesPreferUpstreamCandidatePerRoute
    policy_test.go:279: per-route equal deadline tie was order-dependent on attempt 0: ... ResetAuthority:"local"
--- FAIL: TestPolicyRefusalProjectionTiesPreferUpstreamAlternativeDeterministically
    policy_test.go:303: alternative equal deadline tie was order-dependent on attempt 0: ... ResetAuthority:"local"
FAIL
```

Tie rule: compare timestamp first; per-route selection keeps the later timestamp, alternative selection keeps the earlier timestamp. For equal timestamps, prefer a candidate carrying an actual upstream reset over a local retry, then compare authority, known-scope bit, effective scope, cause, route key, and window key lexicographically. These fields remain one candidate; the rule only makes presentation deterministic and never upgrades local evidence or infers upstream scope.

GREEN and verification:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime -run 'TestPolicyRefusalProjectionTies' -count=1
ok   github.com/fm39hz/gobroom/internal/runtime 0.010s

GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime ./internal/kernel ./internal/ingress ./internal/api ./cmd/gobroomd -count=1
ok   all five packages

GOCACHE=/tmp/gobroom-go-cache go test -race ./internal/runtime -run 'TestPolicyRefusalProjection' -count=1
ok   github.com/fm39hz/gobroom/internal/runtime 1.064s

GOCACHE=/tmp/gobroom-go-cache go test ./...
ok   all root packages; approved socket/cache run

GOCACHE=/tmp/gobroom-go-cache go test . -run TestIndependentClientFailureNoEligibleRouteAfterRealCooldown -count=1
ok   example.com/gobroom-external-provider 0.087s
```

Fix2 changes only `internal/runtime/policy.go` and its literal reversed-order tie tests. Existing independent-provider, frozen-context, closed-enum, cancellation, post-commit, and replay/effect proofs remain unchanged and green.
