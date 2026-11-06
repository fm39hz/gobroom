# Task 5 report — actionable CLI/TUI diagnostics

## Result

Implemented Task5 on checkout/master. The change keeps the existing daemon
IPC, network CAS owner, route explanation, setup actions, and model workspace.
No provider-specific kernel branch, egress inference, polling loop, or second
workflow engine was added.

## Files

Modified:

- `cmd/gobroom/network.go` — strict typed `network quota-groups list/get/upsert/delete` CLI commands.
- `cmd/gobroom/network_test.go` — typed IPC binding and malformed JSON coverage.
- `internal/daemon/daemon.go` — public failure-boundary wrapping for normalized refusal reasons; deletion rejects dangling quota membership before mutation.
- `internal/daemon/network.go` — typed quota-group list/get/upsert/delete over the existing network CAS/config owner.
- `internal/daemon/network_control_test.go` — lifecycle, CAS, and deletion-protection fixture.
- `internal/runtime/policy.go` — safe route-health projection, aggregate refusal projection, and public failure diagnostics carrier.
- `internal/tui/app.go`, `internal/tui/forms.go`, `internal/tui/network.go`, `internal/tui/rows.go` — existing network workspace quota-group editor using repeated connection members; no new pane.
- `internal/tui/live_provider_test.go` — required workflow test name `TestTUIProviderWorkflowActions`.

Created:

- `cmd/gobroomd/provider_refusal_test.go` — refusal projection, unknown/local reset separation, no-route graph distinction, and raw-evidence redaction tests.

## Final interfaces

`runtime.RouteExplanation` now includes optional typed `refusal` only when a
nonempty candidate graph is entirely suppressed. It contains:

- `cause`
- `effectiveScope` and `scopeKnown`
- `resetAuthority`
- `upstreamResetAt`
- `localRetryAt`
- `nextAction`

Route health output omits retained `LastError`; normalized cause/scope/evidence
remain available. Public execution failures retain `ErrNoRoute` identity and
status/replay behavior while carrying bounded normalized diagnostic reasons;
raw provider text is never copied.

Quota groups use the existing private `netpolicy.Config` CAS path:

- `network_quota_groups.list`
- `network_quota_groups.get`
- `network_quota_groups.upsert`
- `network_quota_groups.delete`

Group names and budgets are typed fields. Membership is explicit connection
IDs and generation-bound. Provider/connection deletion is rejected before
destructive mutation with an actionable membership error. Removing the group
preserves other members' shared budget state according to Task4 persistence.

## RED/GREEN evidence

The acceptance tests were added after the read-only audit and then driven to
GREEN. A baseline RED transcript was not captured before editing; this is a
reporting gap, not a claimed RED result.

Focused GREEN:

```text
GOCACHE=/tmp/gobroom-task5-cache go test ./cmd/gobroomd ./internal/tui -run 'TestProviderRefusalProjection|TestTUIProviderWorkflowActions' -count=1
PASS

GOCACHE=/tmp/gobroom-task5-cache go test ./cmd/gobroom ./cmd/gobroomd ./internal/daemon -run 'Test(QuotaGroup|ProviderRefusal|NetworkCommands)' -count=1
PASS (socket-enabled fixture run)
```

The same focused socket tests initially hit the sandbox's Unix-socket
restriction; the approved isolated fixture rerun passed.

Race scope:

```text
GOCACHE=/tmp/gobroom-task5-cache go test -race ./internal/runtime ./internal/daemon ./internal/tui ./cmd/gobroom ./cmd/gobroomd -run 'Test(ProviderRefusal|QuotaGroup|TUIProviderWorkflowActions|SharedQuota)' -count=1
PASS
```

Final checks:

```text
GOCACHE=/tmp/gobroom-task5-cache go test ./... -count=1
PASS: all packages
GOCACHE=/tmp/gobroom-task5-cache go vet ./...
PASS
make test-external-provider-module
PASS: example.com/gobroom-external-provider
```

## Keyboard/CLI exercise path

- In the existing Connections workspace, `N` opens network selection; `g`
  opens the quota-group editor; fill Group ID, Generation, and Budget; press
  `Tab` to the repeated member area, `a` to add one connection at a time,
  `d` to remove, `Ctrl+S` to save, and `Esc` to cancel.
- Existing provider workflow remains keyboard/IPC-backed: `n/e/d` setup and
  resource actions, `t` model-list/discovery action, `T` exact-source inference
  test, `P` exact operation probe, `f` Physical authoring, `m` Physical/Combo
  editing, `J/K` ordering, `p` publication, and `Ctrl+S` persistence.
- CLI examples: `gobroom network quota-groups list`,
  `gobroom network quota-groups get --id office`,
  `gobroom network quota-groups upsert --file group.json`, and
  `gobroom network quota-groups delete --id office`.

## Gaps / concerns

- The controller-owned installed gate (`make install-all`) and real PTY
  walkthrough were not run. No service restart, live inference, real user DB,
  credential access, or upstream request was performed.
- The final report records the missing pre-edit RED transcript honestly; the
  deterministic regression tests and all final verification are GREEN.
