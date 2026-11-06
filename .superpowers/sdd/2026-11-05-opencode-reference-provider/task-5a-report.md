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
