# Task 4 report — shared quota runtime/persistence

## Result

Implemented the Task 4 runtime, persistence, reload, and daemon glue for
host-admitted shared quota constraints. No OpenCode-specific branch was added
to the kernel or policy gate. Existing origin-scoped quota behavior remains
the default when a snapshot has no typed constraint.

## Implementation

- Extended `quota.Snapshot` with optional typed `ConstraintRef` ownership and
  host-owned `OriginRouteID`; shared `quota.Identity` keys merge by typed
  constraint/window ownership rather than reporting connection.
- Extended the immutable `QuotaSubjectIndex` with constraint lookup/admission
  helpers. `PolicyGate` now accepts an index atomically, attaches admitted
  constraints to real-attempt limit evidence, suppresses only admitted sibling
  routes, and preserves shared evidence across member connection/provider
  resets. Subject generation is checked on admission and replay.
- Added daemon compilation of private `netpolicy.QuotaGroup` membership from
  actual configured connections and published routes. Missing connections or
  group members without routes are rejected. The subject derivation namespace
  is host-local to the configured DB path and is never placed in portable
  network requirements.
- Added typed `quota_subject_snapshots` storage with constraint subject,
  generation, group, operation, provenance, authority, timestamps, and the
  existing freshness merge rule. Shared rows are separate from origin quota
  rows, so connection refresh/removal does not delete an admitted network
  budget. Restart restore and durable spool replay use the subject-generation
  admission fence.
- Updated the bounded quota queue and spool key/reset behavior so member
  connection/provider resets do not discard shared pending evidence.
- Added lifecycle, generation/reload, persistence-failure, and typed store
  round-trip tests.

## RED/GREEN evidence

The required focused RED command was run with the task-local Go cache after
the default cache was found read-only:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime ./internal/store -run 'TestSharedQuota' -count=1
```

RED failed at compilation for the intentionally absent `SetQuotaSubjects`,
`Snapshot.Constraint`, and `Snapshot.OriginRouteID` contracts.

After implementation, focused GREEN and race runs passed:

```text
go test ./internal/runtime ./internal/store -run 'TestSharedQuota' -count=1
ok runtime; ok store

go test -race ./internal/runtime ./internal/store -run 'TestSharedQuota' -count=1
ok runtime (1.079s); ok store (1.356s)
```

The first broader package attempt was blocked before assertions by the
sandbox denying localhost test sockets. The approved socket-enabled rerun
passed all packages.

## Final verification

```text
GOCACHE=/tmp/gobroom-go-cache go test ./... -count=1
PASS: all listed packages; no failures
```

The full run included daemon, runtime, store, quota, netpolicy, provider,
OpenCode, TUI, CLI, and external-facing package tests. No installation,
service restart, live inference, original-app DB access, or dependency change
was performed; the installed gate remains controller-owned per task scope.

## Files

Modified: `internal/quota/quota.go`, `internal/runtime/policy.go`,
`internal/runtime/quota_persistence.go`, `internal/runtime/persistence_spool.go`,
`internal/runtime/quota_subjects.go`, `internal/store/store.go`,
`internal/daemon/daemon.go`, `internal/daemon/network.go`,
`internal/daemon/persistence.go`.

Created: `internal/runtime/shared_quota_test.go`,
`internal/store/quota_subject.go`, `internal/store/quota_subject_test.go`.

## Unresolved concerns / rulings

- The mandated installed gate was not run because the task explicitly assigns
  installation/service control to the controller and excludes live tests.
- Shared constraints are intentionally operator-admitted; proxy/profile
  equality, provider errors, model prefixes, and inferred egress are never
  used as membership evidence.
- Shared evidence remains eligible after its original reporting member is
  removed when the same subject generation is still admitted by another
  configured member. A changed subject generation or removed constraint
  invalidates it.
- Unknown reset/remaining evidence remains non-exhausting; no numerical limit
  or reset is fabricated by this task.

## Fix round 1 — review/controller findings

Base: `cb67260`.

### Findings addressed

- Constraint validation now runs before the zero `OperationRef` early return.
  Shared snapshots require a valid subject/group, nonempty origin provenance,
  and an exact subject-generation match even when operation-independent.
- Real-attempt limits attach only when `ConstraintRef.Group == limit.Name`.
  Nonmatching windows remain ordinary origin-scoped observations.
- Shared eligibility preserves a measured `Snapshot.OperationRef` even when
  the host group itself is operation-independent; an exhausted generate
  observation no longer blocks status/cancel/create routes.
- Serving reload transition now captures and restores generations, subject
  index, and retained quota evidence as one rollback unit when health restore
  or publication fails. The daemon has a regression fixture for this path.
- Unknown zero-remaining evidence without an upstream reset uses a bounded
  `LocalRetryAt` derived from observation time. It never fabricates `ResetAt`.
  Merge, ordinary storage metadata, shared storage, and spool validation/replay
  preserve this local scheduling field.
- New shared observations require an admitted origin route. Trusted replay uses
  a separate `ReplayQuota` path and still requires the typed admitted constraint
  and current subject generation. A removed reporting member can therefore
  leave accepted evidence usable for an admitted sibling without allowing a
  foreign new origin to claim it.
- The immutable subject index now has an explicit admitted-constraint catalog
  separate from active route bindings. Configured groups remain loadable when a
  connection temporarily has no models/routes; active sibling eligibility
  still requires a current bound route.
- Durable shared-row upserts now update newest provider/connection/model and
  `OriginRouteID` provenance together. Store tests cover newer sibling merge
  and reopen.

### Finding refuted with evidence

The nil-receiver allegation is not present in the current code. The call in
`PolicyGate.ObserveOutcome` reaches `QuotaSubjectIndex.Constraints`, whose first
branch is `if i == nil { return nil }`. The added
`TestObserveOutcomeWithoutSubjectIndexRemainsOriginScoped` exercises an actual
no-index `ObserveOutcome` with a quota-bearing limit and passes without a
panic. No redundant guard was added.

### RED/GREEN evidence

RED, after adding the review regressions:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/runtime -run 'Test(SnapshotValidatesShared|SharedQuota|ObserveOutcomeWithout)' -count=1
```

Failed as expected on missing `LocalRetryAt`, missing `ReplayQuota`, and the
zero-operation validation bypass. After implementation, the focused review
set passed:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/runtime ./internal/store ./internal/daemon -run 'Test(SnapshotValidatesShared|SharedQuota|ObserveOutcomeWithout|ConfiguredQuotaGroup|QuotaReloadRollback)' -count=1
PASS: quota, runtime, store, daemon
```

The first post-fix full suite exposed one compatibility regression in
`TestEnforcedAttemptEvidenceOverridesAdvisoryQuotaSource`: merging a measured
zero without reset became immediately usable. The final merge implementation
derives bounded local retry while keeping provider reset unknown. The corrected
verification passed:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/runtime ./internal/store -run 'TestSharedQuota' -count=1
PASS
GOCACHE=/tmp/gobroom-go-cache go test -race ./internal/runtime ./internal/store -run 'TestSharedQuota' -count=1
PASS: runtime 1.054s; store 1.339s
GOCACHE=/tmp/gobroom-go-cache go test ./... -count=1
PASS: all packages
```

### Fix-round files

Modified: `internal/quota/quota.go`, `internal/quota/quota_test.go`,
`internal/runtime/policy.go`, `internal/runtime/persistence_spool.go`,
`internal/runtime/quota_subjects.go`, `internal/runtime/shared_quota_test.go`,
`internal/store/store.go`, `internal/store/quota_subject.go`,
`internal/store/quota_subject_test.go`, `internal/daemon/daemon.go`,
`internal/daemon/network.go`.

Created: `internal/daemon/shared_quota_test.go`.

### Residual concerns

- The installed/service gate remains controller-owned and was not run. No live
  upstream or real user database access was performed.
- The local retry delay is intentionally scheduling-only evidence and is not
  projected as an upstream reset or quota authority.
- Route-less configured groups are admitted for lifetime/persistence, but they
  cannot affect routing until a route is published and explicitly bound.

## Fix round 2 — re-review findings

Base: `ae16556`.

### Restart/restore coverage

Extended the existing manifest-backed daemon quota fixture rather than adding
a constructor-only policy test. It now creates two configured connections in
the admitted private `QuotaGroup`, a separate configured provider/source,
actual catalog-backed serving routes, and a fake local upstream returning
classified limit headers. The fixture persists one typed shared row, stops the
first daemon, starts a new daemon on the same temporary DB, verifies both
shared routes remain suppressed, verifies the unrelated source remains usable,
and verifies persisted health/evidence behavior. It also exercises the
reporting-member removal tolerance through the admitted sibling route and the
existing failed-reload rollback fixture remains intact.

### Stale reset fix

Added `quota.LocalRetryAtFor` as the shared local scheduling helper. Merge
semantics now distinguish a new measured remaining value from a partial report:

- an expired prior reset is cleared for a newer measured zero and bounded
  `LocalRetryAt` is retained/derived;
- a still-future authoritative reset is preserved when newer evidence omits
  reset/remaining information;
- `ResetAt` is never populated from the local deadline.

Origin, operation, and typed shared SQLite upserts now use the same reset
decision instead of unconditional `COALESCE`. Generated local retry metadata is
persisted and restored. Tests cover in-memory merge plus origin/shared upsert,
reopen, remaining-zero, expired-reset, future-reset, and local-retry cases.

### RED/GREEN and final verification

RED reproduced both open issues:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/store -run 'TestMergeSnapshot(ClearsExpired|PreservesFuture)|TestQuotaUpsertsDoNot' -count=1
RED: undefined quota.LocalRetryAtFor; expired ResetAt retained by merge
```

After the narrow implementation, the focused fix set passed:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/runtime ./internal/store ./internal/daemon -run 'Test(MergeSnapshot|QuotaUpsertsDoNot|SharedQuota|ObserveOutcomeWithout|ConfiguredQuotaGroup|QuotaReloadRollback|DaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart)' -count=1
PASS: quota, runtime, store, daemon
```

The actual daemon lifecycle fixture was run with approved localhost test
sockets and passed:

```text
go test ./internal/daemon -run TestDaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart -count=1 -v
PASS: daemon restart fixture executed; 0.105s
```

Relevant race scope passed:

```text
go test -race ./internal/quota ./internal/runtime ./internal/store ./internal/daemon -run 'Test(MergeSnapshot|QuotaUpsertsDoNot|SharedQuota|DaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart)' -count=1
PASS: all four packages
```

Final full verification passed:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./... -count=1
PASS: all packages
```

### Fix-round2 files and residual gap

Modified: `internal/quota/quota.go`, `internal/quota/quota_test.go`,
`internal/store/store.go`, `internal/store/operation_quota.go`,
`internal/store/quota_subject.go`, `internal/store/quota_subject_test.go`,
`internal/runtime/policy.go`, `internal/daemon/daemon_test.go`.

The installed/service gate remains controller-owned. No live requests, real
user DB, service restart, dependency installation, or upstream access was
performed.

## Fix round 3 — field-presence merge and persistence consistency

Base: `b6ad659`.

### Finding and fix

`mergeKnownWindowFields` now captures whether incoming `Remaining`, `ResetAt`,
and `LocalRetryAt` were originally present before filling known fields from the
current snapshot. A partial observation with no new measurement preserves the
prior remaining/reset/local deadline exactly; it cannot become a measured zero,
clear reset authority, or extend local retry. A genuinely measured zero uses
the expired-reset/future-reset rules from round2 and derives only its own
bounded local deadline. A positive measurement clears prior local exhaustion.

The origin, exact-operation, and typed shared SQLite upserts retain prior
`metadata_json` when the incoming row has neither Remaining nor ResetAt. This
prevents a partial write from dropping the prior local deadline and causing a
later reopen/replay to derive a newer deadline. Explicit operation identity is
covered in the operation-row fixture.

### RED/GREEN evidence

RED was observed before the fix:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/store -run 'TestMergeSnapshot(ClearsExpired|PreservesFuture)|TestQuotaUpsertsDoNot' -count=1
RED: expired-reset merge retained stale ResetAt; persistence test lacked LocalRetryAtFor
```

After the minimal typed merge/SQL metadata fix:

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/runtime ./internal/store ./internal/daemon -run 'Test(MergeSnapshot|QuotaUpsertsDoNot|SharedQuota|ObserveOutcomeWithout|ConfiguredQuotaGroup|QuotaReloadRollback|DaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart)' -count=1
PASS: quota, runtime, store, daemon

GOCACHE=/tmp/gobroom-go-cache go test -race ./internal/quota ./internal/runtime ./internal/store ./internal/daemon -run 'Test(MergeSnapshot|QuotaUpsertsDoNot|SharedQuota|DaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart)' -count=1
PASS: all four packages

GOCACHE=/tmp/gobroom-go-cache go test ./... -count=1
PASS: all packages
```

The table-driven memory tests cover partial no-measurement with prior local
retry, positive Remaining, new measured zero, expired ResetAt, future ResetAt,
and prior ResetAt=nil. Store tests cover origin, exact operation, and shared
rows through SQLite reopen with partial metadata replacement.

### Round3 files and residual concern

Modified: `internal/quota/quota.go`, `internal/quota/quota_test.go`,
`internal/store/store.go`, `internal/store/operation_quota.go`,
`internal/store/quota_subject.go`, `internal/store/quota_subject_test.go`.

No CLI/TUI, provider, schema engine, queue/spool engine, live request, or
installation changes were made. The installed gate remains controller-owned.

## Fix round 4 — field-specific SQL metadata merge

Base: current checkout after fix round 3.

### Finding and fix

Round 3's SQL upserts retained the entire previous `metadata_json` for a
partial row. That incorrectly retained an old `RoutingEffect` while also
retaining the intended old local deadline. The three typed upserts now use
incoming metadata for routing policy and carry forward only `localRetryAt`
when the incoming row has neither `Remaining` nor `ResetAt` and truly omits
that field. New local deadlines remain authoritative; positive measurements
clear local exhaustion; numeric/reset merge behavior is unchanged.

### Tests and results

Added literal table-driven memory cases and origin, exact-operation, and
shared-row SQLite cases through close/reopen. Cases cover enforce-to-observe,
observe-to-default-enforce, explicit and absent local deadlines, positive
remaining, and the existing future-reset/unknown-vs-zero behavior.

```text
GOCACHE=/tmp/gobroom-go-cache go test ./internal/quota ./internal/store ./internal/runtime ./internal/daemon -run 'Test(MergeSnapshot|QuotaUpsertsDoNot|SharedQuota|ObserveOutcomeWithout|ConfiguredQuotaGroup|QuotaReloadRollback|DaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart|QuotaMetadataPartialMerge)' -count=1
PASS

GOCACHE=/tmp/gobroom-go-cache go test -race ./internal/quota ./internal/runtime ./internal/store ./internal/daemon -run 'Test(MergeSnapshot|QuotaUpsertsDoNot|SharedQuota|DaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart|QuotaMetadataPartialMerge)' -count=1
PASS

GOCACHE=/tmp/gobroom-go-cache go test ./... -count=1
PASS
```

### Round4 files and residual concerns

Modified: `internal/quota/quota_test.go`, `internal/store/store.go`,
`internal/store/operation_quota.go`, `internal/store/quota_subject.go`, and
`internal/store/quota_subject_test.go`. SQLite JSON functions are already
provided by the existing SQLite runtime; no dependency or schema change was
introduced. No residual concern for this metadata issue; installed gate
remains controller-owned.
