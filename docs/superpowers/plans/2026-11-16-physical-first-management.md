# Physical-first management implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development or superpowers:executing-plans. User-authorized small-model workers own disjoint files; only the coordinator compiles/tests and integrates results.

**Goal:** Deliver manual provider/account discovery that automatically maintains
Physical models, inherited lifecycle, manual Combos and a task-oriented TUI.

**Architecture:** One typed domain/reconciliation service owns catalog evidence,
identity resolution, membership and lifecycle; existing snapshot compilation
serves inference. CLI/TUI consume the same fenced job and mutation contracts.
Deliver vertical slices instead of postponing all UI until backend completion.

**Tech Stack:** Existing Go 1.27, SQLite transactions, JSON/schema binding, Cobra,
Bubble Tea/Bubbles and existing module/lease/snapshot/control infrastructure.
No new dependency is preselected. At execution, research any genuinely missing
library from official sources, verify current versions and document reuse or
rejection; do not write a substitute for an available maintained primitive.

**Spec:** [Physical-first management](../specs/2026-11-16-physical-first-management.md).
Read it and [source UI mapping](../../reviews/2026-11-16-source-ui-task-mapping.md)
before implementation. The spec decides semantics; this plan decides seams,
order and verification. D0 foundation is in progress; no delivery is complete.

### Execution checkpoint — 2026-11-16

Three small-model workers delivered disjoint typed graph/source-state contracts,
a pure identity resolver, and a storage/compiler transition audit. The coordinator
integrates and verifies them. The public provider SDK reuses the domain types by
alias; the independent consumer exercises exact alias resolution.

Stable Physical/Combo IDs are backfilled in SQLite, included in store DTOs,
used by Combo graph edges and snapshot node references, and carried through
bundle export/apply/diff. Bundle rename preserves IDs and dependent edges.
Existing unresolved Combo references abort the ID migration transaction.
Task 1 remains open: IDs are unique columns rather than primary keys, source
ownership rows still use the Physical display name, and clients do not yet expose
all graph operations through stable IDs. CLI and daemon now accept stable IDs
for model upsert/rename/delete, and ID lookup returns member/source details.
No primary-key table rebuild has been performed.
Identity rules are not yet registered with runtime modules and automatic
reconciliation does not yet create Physical rows.

The resolver's asserted `CanonicalKey` is descriptive; automatic grouping uses
`GroupingKey`, derived from structured identity namespace and material variants.
An unresolved singleton never shares a namespace with a provider declaration.
Unknown request compatibility/health/quota assessments remain distinct from
observed failure and do not rewrite configured source flags.

Verification: 20 domain tests pass; focused store/controlplane/kernel/public SDK
tests pass uncached; domain/SDK race tests and the independent Go-module
consumer pass. `make install-all` succeeded and the installed CLI reported
`status: ok`, control=serving=588 after restart. That CLI check is a regression
smoke test, not proof of reconciliation commands (which do not exist yet).

Stable-ID store/compiler/bundle changes passed `go test ./internal/store
./internal/controlplane -count=1`, including a bundle round-trip and a Physical
and Combo display rename that preserves IDs and Combo membership. These changes
are not yet installed in the user daemon.

The stable-ID CLI/daemon slice passes store, controlplane and CLI packages.
The daemon package's broad run had one unrelated usage-history restart failure;
the isolated test passed on immediate rerun. No stable-ID daemon failure was
observed.

Installed `make install-all` completed; daemon status is healthy at serving
revision 599. The installed CLI created an empty temporary Physical, renamed it
using `--id`, confirmed the same ID in list output, and deleted it by ID.

## Global constraints

- Work in the existing master checkout; preserve unrelated changes. Commit each
  independently verified delivery. No executable edits in the planning turn.
- Raw upstream models are daemon-owned data, not root management objects.
  Discover is manually triggered; assignment/creation of Physical models is
  automatic, not a compulsory suggestion/import approval workflow.
- No discovery/lifecycle action changes configured Combo membership, order,
  strategy or exposure. No frontend is required for serving or accepted jobs.
- No provider-name switch in the kernel, string/CSV member protocol, duplicate
  graph representation, old workflow compatibility shim or silent data wipe.
- No synthetic health ping, periodic catalog job or per-request fetch unless
  separately specified and opted in. Passive health/quotas stay authoritative.
- Keep useful quota/usage/cost/network/access/transform controls; reduce root
  panels through context, not by deleting capabilities.
- Fetch outside write transactions. Bound parallelism, payloads, model counts,
  jobs/results and cancellation. No global inference lock.
- Use temporary DB/socket/upstream for acceptance. Never write the reference
  9router DB or copy its OAuth session to claim independent login.
- The coordinator observes RED/GREEN, reviews diffs, runs checks, announces
  service restart, `make install-all`, then tests the corresponding installed
  CLI and real TUI flow. Workers may gofmt but never build/test/compile.

## Review focus

1. Identical spelling can hide different revisions/dynamic models; automatic
   grouping must remain safe without returning to routine manual grouping.
2. A successful account in a partial batch cannot erase failed/unchecked account
   state; stale credentials/rules/corrections cannot win a commit race.
3. Disable/re-enable must not erase user flags or independent quota state;
   deleting an account/provider must preserve unrelated sources and manual roles.
4. New context, filter, modal or refresh must not redirect an action, overwrite
   a staged draft or turn a local read into upstream network traffic.
5. A committed DB mutation with failed publication or cancelled/detached client
   must report its actual durable/serving state, not claim rollback or retry it.

## Ownership and sequencing

| Delivery | Primary owners | Dependency | Reviewable user outcome |
|---|---|---|---|
| D0: canonical state/identity | domain + store/compiler | none | Stable typed graph and resolver invariants, no second graph |
| D1: first reconcile vertical | discovery/store, daemon, CLI/TUI | D0 | One connection→one command→automatic Physical list |
| D2: lifecycle vertical | store/lifecycle, control, clients | D1 | Disable/enable/delete propagates without manual teardown |
| D3: correction/role vertical | domain, Physical/Combo workspaces | D1, D2 | Corrections survive refresh; roles stay manual |
| D4: complete task shell | TUI navigation/context owners | D1 contracts; D3 before closure | Five useful roots, main pane operates on selected objects |
| D5: operational contexts | access/network/requests/modules | D4 | Existing useful admin actions remain reachable/actionable |
| D6: integrated acceptance | coordinator + independent review | D0–D5 | Installed end-to-end, fault, resource and live readiness evidence |

Do not open concurrent writers on the same files. Parallelize a backend service
with client work after its DTO contract is pinned. Domain/storage changes merge
before consumers; tests are still coordinator-only. Update the whole-product
status after each delivery; source fixtures and live readiness are separate.

## Task 1 — Canonical typed ownership and stable references (D0)

**Files:** create `internal/modelgraph/types.go`, `types_test.go`;
modify `internal/store/model_layers.go`, `internal/store/store.go`,
`internal/controlplane/{snapshot.go,bundle.go}`, `internal/kernel/{contract.go,builder.go}`;
add `internal/store/modelgraph_schema_test.go`.

**Interfaces:** canonical `ProviderModelKey`, `SourceKey`, `PhysicalID`,
`ComboID`, tagged model references, `MembershipOwnership`, `IdentityOverride`,
`ConfigRevision` and `EffectiveSourceState`. Use existing allocator facilities
for stable IDs. Move existing configuration values into the shared contract
where necessary and update consumers directly; do not retain parallel store,
SDK and TUI domain models. Runtime `Route` remains compiled/account-bound.

- [ ] Add `TestGraphTypesKeepModelSourcePhysicalComboDistinct`,
  `TestModelRenameKeepsComboReferences`, `TestSourceStateKeepsInheritedAndUserFlags`.
  Pin stable identity, tagged reference validation and independent state causes.
- [ ] Coordinator runs `go test ./internal/modelgraph ./internal/store ./internal/controlplane ./internal/kernel` and records real failing assertions.
- [ ] Implement ownership/references and clean pre-release schema/config bundle
  replacement. Separate portable user intent from observed catalog/job/runtime
  data; exclude secrets and opaque execution values. Document exact real dev DB
  transition procedure before executing it; fixtures can recreate their DBs.
- [ ] Verify schema round trip, valid snapshot compilation and negative foreign
  ID/duplicate member cases; run the separate public-module consumer before commit.
- [ ] Commit `refactor(models): define canonical managed graph ownership`.

## Task 2 — Deterministic identity resolver and correction precedence (D0)

**Files:** create `internal/modelgraph/identity.go`, `identity_test.go`;
modify `internal/provider/{primitives.go,builtin_primitives.go}`,
`pkg/provider/provider.go`; add `pkg/provider/identity.go` and
`examples/external-provider-module/identity_resolution_test.go`.

**Interfaces:** `IdentityResolver.Resolve(IdentityInput) (IdentityResolution,error)`;
input contains exact source key, typed catalog metadata, admitted rule ref/version
and applicable override revision. Output contains canonical key, fidelity,
evidence/reason and unresolved/dynamic state. Resolver performs no I/O.

- [ ] Add `TestIdentityResolutionPrecedence`,
  `TestResolverSeparatesRevisionQuantizationAndDynamicSources`,
  `TestUnresolvedSourceAutomaticallyGetsSingletonPhysical`,
  `TestRuleUpdateCannotUndoPinnedCorrection` using the spec's precedence.
- [ ] Coordinator runs focused tests for RED, then implement by composing existing
  model-source metadata and module primitives. Replace the TUI-only naming
  suggestion as authority; do not move its string heuristics into the kernel.
- [ ] Prove equivalent provider spellings resolve once, unrelated IDs never merge,
  prefix rename leaves identity stable, rerun creates no duplicates, and an
  independent module supplies identity evidence without kernel edits.
- [ ] Commit `feat(models): resolve automatic Physical membership with provenance`.

## Task 3 — Atomic per-account reconciliation repository (D1)

**Files:** create `internal/modelgraph/reconcile.go`, `reconcile_test.go`,
`internal/store/model_reconcile.go`, `model_reconcile_test.go`;
modify `internal/store/{catalog_import.go,model_execution.go}` and
`internal/controlplane/snapshot.go`.

**Interfaces:** `PlanConnectionReconcile(ReconcileInput) (ReconcilePlan,error)`
is pure. Repository `CommitConnectionReconcile(context.Context,ReconcileCommit)
(CommitReceipt,error)` consumes the typed plan with account/definition/rule/
correction/config fences and writes catalog, evidence, execution values and
auto membership in one transaction. Receipt distinguishes durable revision
from serving publication. Reuse/refactor `ImportConnectionCatalog`; no second
independent import writer or editable copy of auto-membership.

- [ ] Add `TestReconcileAutomaticallyCreatesAndUpdatesPhysical`,
  `TestReconcileCompletePartialFailureStaticAndCustom`,
  `TestReconcileRejectsReplacedAccountAndStaleCorrection`,
  `TestReconcileIdempotencePreservesPreferenceAndRoleGraph`,
  `TestReconcileRollbackLeavesNoHalfMembership`.
- [ ] Coordinator observes RED with `go test ./internal/modelgraph ./internal/store -run TestReconcile -count=1`.
- [ ] Implement spec section4, including retained inactive observations and
  reappearance, stable source/Physical IDs and fresh unknown singleton groups.
  Never infer an empty-complete response from a fetch/parser error.
- [ ] Verify concurrent writers/rule changes and rollback under `-race`, plus
  route expansion excluding unavailable/disabled sources while retaining roles.
- [ ] Commit `feat(models): reconcile account catalogs and Physical sources atomically`.

## Task 4 — Daemon job plus first usable client vertical (D1)

**Files:** create `internal/daemon/catalog_reconcile.go`, `catalog_reconcile_test.go`,
`cmd/gobroom/catalog_reconcile.go`, `catalog_reconcile_test.go`,
`internal/tui/reconcile_task.go`, `reconcile_task_test.go`;
modify `internal/discovery/discovery.go`, `internal/daemon/daemon.go`,
`cmd/gobroom/main.go`, `internal/tui/{app.go,workspace_actions.go}`.

**Interfaces:** implement spec section6 `catalog.reconcile.start/get/cancel`
typed DTOs with exact schema refs and daemon job ownership. Job states:
queued/fetching/validating/committing/publishing/succeeded/partial/failed/cancelled/interrupted.
Reuse existing scoped leases, cancellation, action ownership and snapshot
publication. Every response exposes safe per-account outcome and durable/
serving versions; no credential or raw provider response enters diffs.

- [ ] Add `TestReconcileJobSurvivesClientDetach`, `TestReconcileRestartDoesNotRefetchCommittedWork`,
  `TestReconcileBatchReportsPerAccountPartialResults`,
  `TestReconcileCancelBeforeAndAfterCommit`,
  `TestReconcilePublicationFailureReportsCommittedState` and
  `TestProviderReconcileActionImmediatelyShowsPhysicalResults`.
- [ ] Observe RED; implement backend/CLI and the first TUI `R` task together.
  CLI: `gobroom catalog reconcile --provider ID --connection ID...`,
  `gobroom catalog job get ID`, `gobroom catalog job cancel ID --expected-revision REV`.
  JSON-file binding is supported for structured options; no CSV/string members.
- [ ] Remove the ordinary per-ID import/group approval step from this flow.
  Keep a subordinate read-only catalog view and exceptional custom-ID action.
- [ ] Verify real IPC→SQLite→snapshot→TUI/CLI with two fake providers and explicit
  account scope. Test that `r` is local and `R` is the only discovery side effect.
- [ ] Commit, `make install-all`, then installed CLI + actual PTY walkthrough on
  isolated state. Record that the first vertical requires no raw-model management.

## Task 5 — Lifecycle cascade and inherited eligibility (D2)

**Files:** create `internal/modelgraph/lifecycle.go`, `lifecycle_test.go`,
`internal/store/model_lifecycle.go`, `model_lifecycle_test.go`,
`internal/daemon/model_lifecycle.go`, `model_lifecycle_test.go`;
modify `internal/controlplane/manager.go`, `internal/store/{store.go,network.go}`,
`internal/daemon/daemon.go` and provider/account client actions.

**Interfaces:** `PlanModelLifecycle(LifecycleInput) (LifecyclePlan,error)` and
repository `CommitModelLifecycle(context.Context,LifecycleCommit)
(CommitReceipt,error)`. Replace `ValidateProviderDelete` teardown rejection
with typed cascade planning. Return affected counts/IDs and publication outcome;
delete operation is fenced against the reviewed configuration revision.

- [ ] Add `TestProviderDisableEnableKeepsSourcePreferenceAndQuota`,
  `TestAccountDeletePreservesOtherAccountAndProviderSources`,
  `TestProviderDeleteCascadesOwnedMembershipAndNetworkQuotaLinks`,
  `TestLastSourceRemovalKeepsReferencedPhysicalAndComboOrder`,
  `TestLifecycleFailureRollsBackCascade`.
- [ ] Observe RED; implement atomic cleanup and derived enablement. Never bulk
  overwrite all account flags to simulate provider state or clear unrelated
  cooldown/quota. Keep pinned in-flight request/revocation contracts intact.
- [ ] Replace client manual teardown guidance with one explicit cascade action,
  scope/result view and truthful failure; no per-source confirmation sequence.
- [ ] Verify held-stream responsiveness, lease races and view refresh; commit
  and run installed CLI/PTY cascade tests against temporary configurations.

## Task 6 — Physical correction and manual-role invariants (D3)

**Files:** create `internal/modelgraph/corrections.go`, `corrections_test.go`,
`internal/daemon/model_corrections.go`, `model_corrections_test.go`;
modify `internal/store/{physical_split.go,model_layers.go}`,
`internal/tui/{physical_split.go,workspace_members.go,workspace_actions.go}`,
`cmd/gobroom/physical_split.go`, config bundle handling and matching tests.

**Interfaces:** `physical_models.correct_identity` uses stable tagged source/
Physical IDs plus expected correction/config revision; supports reassignment
and split as one graph mutation. Existing working split is refactored into this
service, not retained as a parallel ownership path. User overrides are portable
intent; derived memberships are recomputed.

- [ ] Add `TestCorrectedMembershipSurvivesNextDiscovery`,
  `TestSplitCreatesPersistentResolverOverride`,
  `TestPhysicalRenameKeepsRoleReference`,
  `TestDiscoveryAndLifecycleNeverRewriteComboMembersOrExposure`.
- [ ] Observe RED; implement typed correction and staged Physical UI actions.
  Preserve fidelity/evidence honesty and the existing staged metadata/exposure
  regression guards. No synthetic user assertions are fabricated by auto rules.
- [ ] Verify named-role member/candidate filtering, explicit ordering, strategy
  and exposure through the full configured graph; commit and installed gate.

## Task 7 — Replace the navigation/inspector shell (D4)

**Files:** modify `internal/tui/{app.go,workspace.go,workspace_view.go,workspace_catalog.go,workspace_commands.go,rows.go,filtering.go}`;
create `internal/tui/task_navigation.go`, `task_navigation_test.go` and
`physical_workspace_test.go`; update `app_test.go` and main-workspace tests.

**Interfaces:** five root context IDs and owned `TaskContext` state: stable
entity ID, breadcrumb, local cursor/filter/selection, staged draft/revision,
visible actions and result state. Reuse Bubble Tea/Bubbles components. Do not
implement a parallel browser-style app or ad-hoc focus framework.

- [ ] Add `TestFiveRootsHaveNoCatalogAdminOrGlobalAccountTab`,
  `TestLeftSelectionPreviewsOperationalRows`,
  `TestMainPaneOwnsActionTargetAndDraft`,
  `TestNavigationGrammarKeepsRowsFocusAndContextSeparate`,
  `TestInspectorAndCandidatePickerDoNotOccupyDefaultWorkspace`.
- [ ] Observe RED then replace the old root structure directly, with spec
  section7 key grammar. Root Status is compact; Providers/Physical/Combos and
  Requests get space according to the active job, not six equal static frames.
- [ ] Port working account/source/member actions into the corresponding main
  tables. Keep raw source access subordinate; remove routine `f` group creation
  and old Discovered-root navigation instead of keeping hidden compatibility modes.
- [ ] Verify real async list filtering, hidden selection exact IDs, draft guards,
  text input, narrow terminal/resize and detached replies. Document any real
  source blocker; handler existence alone is not acceptance.
- [ ] Commit/install; run actual PTY tasks at 80×24 and a wide terminal with a
  finite scripted sequence. Source/row/draft state must match daemon state.

## Task 8 — Operational views and retained actions (D5)

**Files:** create `internal/tui/system_tasks.go`, `request_workspace.go`,
`source_state_view.go` and corresponding tests; modify `rows.go`, `usage_detail.go`,
`network.go`, `quota_groups.go`, `workspace_commands.go`; adapt existing daemon/
CLI access, network, usage and extension controls only where the spec needs it.

**Interfaces:** existing typed services plus `EffectiveSourceState` and
request-scoped compatibility/constraint evidence. Separate configured preference,
catalog observation, current admission and verified execution. A missing action
contract is implemented once and shared with CLI, not simulated by UI state.

- [ ] Add `TestSourceViewSeparatesListedCompatibleHealthyAndObservedSuccess`,
  `TestCatalogFreshnessUnknownAndPartialAreVisible`,
  `TestSystemActionsRemainReachableWithoutRootPanels`,
  `TestRequestConstraintAndAccountingDrilldownOwnsSelectedRequest`.
- [ ] Implement explicit endpoint/key access, account network assignment,
  quota/history/reset provenance, pricing overrides and registered transform
  settings in contextual/System tasks. Preserve authorization/privacy and
  don't invent unsupported backend operations to make a button appear useful.
- [ ] Show model capability comparison in Physical context; source-level tests
  have explicit scope and cost/network side effect. No click or selection polls
  provider quota/catalog implicitly.
- [ ] Keep generic function-tool forwarding/harness execution distinct. If
  first-class tool traces are added, use typed lifecycle/correlation and bounded
  disclosure; never claim gateway executed a harness tool. Live tool readiness
  stays unverified until the separate gate in Task9 succeeds.
- [ ] Commit/install; execute each retained action with CLI + PTY fixtures.

## Task 9 — Integrated acceptance and completion audit (D6)

**Files:** create `internal/tui/physical_first_workflow_test.go`,
`cmd/gobroomd/physical_first_test.go`,
`examples/external-provider-module/physical_first_test.go` and
`docs/PHYSICAL_FIRST_ACCEPTANCE.md`; update roadmap/product/usecase evidence.

**Interfaces:** consume final public module, daemon control and inference
contracts. No internal kernel injection or mocked success payload substitutes
for a real host/storage/client boundary.

- [ ] Prove all ten spec acceptance clauses with named cases and source/fixture/
  installed/PTY/live evidence columns. Include correction during fetch, mixed
  account failure, complete-empty versus malformed catalog, last-source removal,
  provider re-enable with user-disabled sources, cancel after commit and failed
  publication without a blind mutation retry.
- [ ] Run `go test ./...`, `go vet ./...`, scoped `-race -count=3` and
  `make test-external-provider-module`. Compile centrally after worker scopes
  settle; inspect every result and do not call compile failures behavior REDs.
- [ ] Check active user work, announce restart, `make install-all`; verify binary
  build identity and run exact CLI and PTY flows against a temporary daemon.
  No legacy root tabs/API shims remain in the delivered workflow.
- [ ] Measure idle and finite catalog/concurrent-inference load plus held-stream
  IPC responsiveness using the existing process/runtime harness. Record graph
  size, observations, bounds and limitations; no background network or unbounded
  retention. Short samples do not establish production saturation/soak.
- [ ] Verify one currently eligible source through real JSON/SSE and a complete
  function-tool→harness result→next turn. Preserve upstream model/credential
  scope and stop on refusal; don't edit capability evidence just to force a
  pass. Independent OAuth/harness acceptance needs actual user authorization.
- [ ] Fresh review across the whole delivery; fix load-bearing findings with
  regressions. Commit factual evidence and update M2/M6/M7/M15 only for their
  proven scope. If live access remains unavailable, leave those cells open;
  never shrink the objective or call the entire architecture finished.

## Planning handoff

The user's source-audit correction, this spec and its normative doc updates
take precedence over older grouping/import/root-tab descriptions. Start with
Task1, keep the D1 vertical usable, and stop for a user decision only when a
real product ambiguity remains. No implementation or install is authorized by
this planning turn beyond the existing overarching implementation instruction;
this artifact itself is a reviewable plan, not evidence the feature exists.
