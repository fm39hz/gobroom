# OpenCode Free Reference Provider Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make OpenCode Free a usable, observable reference integration, then prove its shared primitives with an unrelated provider without provider-specific kernel changes.

**Architecture:** Continue the existing provider modules, public SDK, IR, owned transports and passive runtime feedback. Separate upstream refusal evidence, quota subject identity and local scheduling decisions. Provider modules interpret provider semantics; generic host policy owns suppression, persistence, replay safety and management projections.

**Tech Stack:** Existing Go module graph, Bubble Tea/Bubbles, SQLite, public `pkg/provider`, maintained HTTP/TLS and OAuth dependencies already integrated. No new dependency is authorized merely by this plan; research maintained libraries before adding one and record exact version, license and resource cost.

**Spec:** The reference-provider design below, [existing cohort plan](2026-11-05-opencode-free-codex.md), [passive health/routing](../../PASSIVE_HEALTH_ROUTING.md), [provider E2E acceptance](../../PROVIDER_E2E_ACCEPTANCE.md), and [current evidence](../../OPENCODE_CODEX_ACCEPTANCE.md).

## Scope and baseline

This is a continuation, not a replacement implementation of the cohort. At documentation checkpoint `3ad7660`, OpenCode and Codex modules are installed; public codec composition, bounded transports, session isolation and stock-daemon fixture workflows exist. Actual OpenCode catalog/import works; actual inference returned `FreeUsageLimitError`. Codex real login/inference, full TUI authoring and matched performance acceptance remain open. Recheck HEAD and receipts before executing; do not assume a pending OAuth challenge is still valid.

This plan takes priority for the remaining OpenCode reference vertical and shared-limit validation. The older cohort plan retains Codex-specific work. Neither plan's unchecked tasks nor milestone status imply a completed live integration.

### Execution checkpoint — 2026-11-06

| Task | Status / evidence |
|---|---|
| 1 | Complete: `372c593`, pinned source and synthetic refusal fixtures |
| 2 | Contract/index foundation complete: `4a48529`; runtime enforcement remains Task 4 |
| 3 | Complete: `f4aec27`, module classifier, shared public parser and installed CLI/stock-daemon refusal fixture |
| 4–7 | Pending: shared enforcement/persistence, actionable aggregate diagnostics/full TUI, combined acceptance and finite live/resource gates |

Task 2 uses immutable `NewQuotaSubjectIndex(routes, bindings)` instead of
incremental membership mutation. This keeps admission atomic and rejects
conflicting generations before publication. Snapshot/persistence integration
is deliberately owned by Task 4, not a classifier-supplied subject identifier.
Tests, installed receipts and source caveats are in
[cohort acceptance](../../OPENCODE_CODEX_ACCEPTANCE.md).

2026-11-11 continuation at HEAD `b48decf`: Task 4 and Task 5A source gates are
committed and verified; Task 5B CLI/TUI mutation fencing and exact revisions
are integrated. `TestStockOpenCodeConstraintWorkflow` passes with a local fake
upstream. Receipts in
`.superpowers/sdd/2026-11-05-opencode-reference-provider/nov11-*.log` record
full `go test ./...`, focused race, vet, external-module, installation and
installed CLI workflow/refusal checks passing. The installed TUI passed a
keyboard navigation/form-entry/cancel/back/quit smoke without saving config;
the independent daemon remained healthy at revision575 afterward. Five short
process-resource repetitions passed with 6,000 valid responses and no invalid
bodies. This closes the short baseline gate, not saturation/soak acceptance.

One actual live OpenCode call returned HTTP 503 `no_route` in 0.486590s. The
recorded result is `scopeKnown=false`, `resetAuthority=local`,
`localRetryAt=2026-11-12T07:00:00.572066065+07:00`, `nextAction=wait`; cause and
scope remain unknown. This is neither live success nor evidence of an IP or
account quota or authoritative upstream reset. Execution stopped immediately,
with no identity rotation, retry or state clear. Live acceptance and broader
resource evidence remain pending; see the updated
[acceptance record](../../OPENCODE_CODEX_ACCEPTANCE.md) and [product snapshot](../../PRODUCT_STATUS.md).

Task 6 continuation: named stock-daemon conversation and fallback fixtures now
exercise caller tool schemas, fragmented arguments, reasoning effort/output,
two-turn history/session correlation, precommit rejection, skipped shared-budget
sibling, committed text interruption and accepted buffered-tool non-replay.
The independent external module exercises admitted quota ownership with its own
opaque auth and error schema using public SDK types alone. The profile's tool
buffering means an interrupted tool-only segment is not labelled committed
output. The stock image fixture now separately covers discovered native PNG
input, unknown image capability and explicit custom-model unsupported input,
with normal graph admission and observed dispatch counts. Signature/history
variants, additional media envelopes, broader cross-protocol composition and
live harness cells remain explicit open work.

The postcommit tool cell is now a separate stock-daemon fixture using a generic
OpenAI-compatible source and an Anthropic client. It checks visible tool
identity/arguments, missing success terminal and zero fallback dispatch after
truncation. This keeps the OpenCode accepted-buffered-tool case distinct from
actual client-visible tool output.

### Design decisions

- **Chosen approach:** extend existing typed primitives only where independent fixtures demonstrate a missing contract; keep OpenCode endpoint, session encoding, catalog interpretation and response semantics in its module.
- **Rejected:** a second Node proxy/sidecar; an OpenCode switch in the scheduler; a new universal provider framework alongside the existing SDK; treating all HTTP429 responses as the same quota failure.
- **Provider-specific is allowed; kernel-specific provider branches are not.** A module may own code that has no second consumer. Do not extract its tool names, UA, fingerprint or session algorithm into generic configuration solely to claim reuse.
- **Success has two independent axes:** deterministic semantic correctness and actual source-isolated usefulness. Fixtures cannot substitute for a live pass; an upstream refusal cannot invalidate a passing deterministic contract.
- **Second-provider proof:** use an unrelated public-SDK fixture first, then Codex after independent login. Shared primitives must work without imports from `providers/opencodefree`, copied OpenCode logic or kernel edits for that provider.

## Global Constraints

- Documentation now; implementation only after plan review. Work at the current checkout as already requested; preserve unrelated edits.
- No importer, legacy compatibility layer or writes to the original application's DB. Existing roles and credentials are not test scratch space.
- No rotating IP/account/session to evade a refusal, forged network identity, quota bypass or request flooding. Reuse only supported, authorized access; a client restriction can be a documented blocker.
- No periodic healthcheck, egress-IP lookup or quota polling. Real attempts supply evidence; explicit diagnostics require user action.
- A network profile ID is not proof of an egress IP. Do not merge quotas merely because connections use the same proxy hostname, provider, model prefix or error name.
- Keep caller prompts, tools and reasoning intact unless a named compatibility change was explicitly admitted. Never execute or fabricate results for injected placeholder tools.
- No provider-controlled value may declare unrelated routes to share a budget. The host resolves approved subject bindings within its authority boundary.
- Unknown limit, remaining, scope and reset stay unknown; zero is not unknown. Local retry deadlines are distinct from authoritative upstream reset times.
- No secrets, raw IPs, session headers, proxy URLs or prompt bodies in normal logs, public errors or portable test receipts. Opaque subject IDs remain local operational data, not portable configuration.
- Reuse existing auth, codecs, renderers, network ownership, persistence and IPC. Make one clean contract revision if required, updating fixtures/schema together without dual legacy paths.

## Review Focus

1. Two unrelated users/networks/providers receive similar429 bodies: never cross-suppress them (Tasks 2–4).
2. A shared budget is exhausted while a sibling's auth or model metadata changes: do not accidentally clear the budget or retain stale bindings (Tasks 2–4).
3. Missing/malformed/conflicting reset information: no invented daily deadline or unbounded automatic retry (Tasks 1, 3, 5).
4. HTTP200 errors, fragmented tools and disconnects: no false success, hidden placeholder execution or replay after public commit (Tasks 3, 6).
5. TUI exits during setup, daemon restarts or observation persistence fails: accepted state and explanations remain usable without a frontend (Tasks 4–7).

## File map and proposed contract

Existing owners: `internal/quota/quota.go` owns snapshots/identity/merge; `internal/kernel/contract.go` owns normalized outcomes; `internal/runtime/{policy,health}.go` owns routing feedback; `internal/netpolicy/config.go` owns private networking. `pkg/provider/provider.go` exposes aliases; `internal/provider/schemas.go` and `internal/provider/primitives.go` bind module contracts. Extend these owners rather than creating parallel engines.

Proposed additions, finalized by Task 2's independent tests:

- `internal/quota/subject.go`: `SubjectKind` values `route`, `credential`, `workspace`, `network`; `SubjectRef{Kind SubjectKind, ID string, Generation string}`; bounded, validated, opaque host-local identity. A subject is separate from the response's origin route and from a quota window/group.
- `internal/quota/constraint.go`: `ConstraintRef{Subject SubjectRef, Group string, Operation extensions.Ref}`. `Group` is a versioned, host-admitted budget namespace; no inferred OpenCode model-prefix grouping on live data. Preserve explicit operation-independent scope where already supported.
- Snapshots gain an optional typed constraint reference; absent means existing exact-origin scope, not a guessed shared scope. `ClassifiedOutcome.Limits` continues carrying measured windows. Do not turn unproven refusals into fabricated `Remaining=0` measurements.
- `internal/runtime/quota_subjects.go`: host binding/index and generic sibling eligibility lookup. Planned public behavior: `BindQuotaSubject(routeID string, subject quota.SubjectRef) error`; `ExplainRoutes` exposes only safe scope/group/evidence labels, never the subject's raw identity material.
- `internal/store/quota_subject.go`: durable constraint evidence and generation ownership using the existing store/outbox. Reuse existing timestamps/authority and add only missing reset provenance; do not create another journal.
- `providers/opencodefree/outcome.go`: implement existing `provider.OutcomeClassifier` (`ClassifyOutcome(status int, headers http.Header, body []byte) provider.ClassifiedOutcome`) and accepted-response classification if required; bind through the module registry/manifest. No provider-specific scheduler callback.

For network subjects, support only an explicitly configured local shared-budget group in this delivery. Its meaning is an operator assertion of shared quota, not a detected IP. Store the binding in typed private network configuration, validate membership and generate an opaque host ID. Unknown/dynamic egress remains origin-scoped. Restart/configuration revisions must preserve or invalidate evidence according to subject generation, not connection label.

## Task 1: Freeze a reproducible evidence baseline

**Files:** Create `docs/OPENCODE_LIMIT_EVIDENCE.md`; update `docs/OPENCODE_CODEX_ACCEPTANCE.md`; add sanitized cases in `providers/opencodefree/testdata/limits/`.

**Interfaces:** Produce a source-to-behavior matrix with exact source revision, endpoint family, input, output, confidence and fixture name. This is evidence, not a production contract.

- [ ] Resolve exact upstream revisions before copying code: Console `v2` files `ipRateLimiter.ts`, `keyRateLimiter.ts`, `trialLimiter.ts`, `handler.ts`, subscription/model configuration, plus current inference routing and ingress if available. Compare with local reference executor; distinguish hosted inference from public Console source.
- [ ] Record that public code separates anonymous request counts, trial token accounting, API-key rate limits and session affinity. Private deployment limits, ingress trust and production equivalence remain unknown until independently supported. Do not treat forum reports or bot replies as implementation proof.
- [ ] Capture the existing failed attempt's safe status/body type and actual reset evidence, if retained. Never reconstruct a missing header from the stored cooldown or issue a new call just to fill a receipt.
- [ ] Define fixture cases: free refusal alone; free refusal plus valid Retry-After; generic429; client restriction403;200 error event; malformed/oversized error; conflicting deadlines. Label synthetic vs captured cases.
- [ ] Review source attribution/privacy and commit `docs: pin OpenCode quota evidence and unknowns`.

## Task 2: Prove typed shared-quota subjects without OpenCode

**Files:** Create `internal/quota/{subject,constraint,subject_test}.go`, `internal/runtime/quota_subjects.go`, `internal/runtime/quota_subjects_test.go`; modify `internal/quota/quota.go`, `internal/kernel/contract.go`, `internal/netpolicy/config.go`, `pkg/provider/provider.go`, `internal/provider/schemas.go` only as required by the contract.

**Interfaces:** Produce the `SubjectRef`/`ConstraintRef` contracts above and host binding validation. Provider outcomes report observations; only the host resolves admitted sharing.

- [ ] Write `TestQuotaSubjectIsolation` with two independent providers, two subjects, shared/different groups, explicit operation scope and unknown subjects. Assert same admitted subject/group shares only its budget; unrelated or unknown subjects never merge.
- [ ] Write `TestQuotaSubjectBindingAuthority`: reject overlong/unknown kinds, forged sibling membership, portable foreign IDs and invalid generation; network profile equality alone must not establish membership.
- [ ] Run `go test ./internal/quota ./internal/runtime ./internal/netpolicy -run 'TestQuotaSubject' -count=1`; record RED from missing behavior, not compilation infrastructure failures.
- [ ] Implement the typed identities, explicit configuration binding and bounded host index. Reuse route generations, extension refs and public schema/export conventions; update host contract version if the SDK boundary changes.
- [ ] Rerun focused tests and the external-module suite. Review and commit `feat: add host-bound shared quota subjects`; perform the installed gate below.

## Task 3: Classify refusal evidence conservatively

**Files:** Create `providers/opencodefree/outcome.go`, `providers/opencodefree/outcome_test.go`; modify `providers/opencodefree/{module.go,manifest.json,response.go}` and existing generic classification contracts only where an independent fixture needs the same behavior.

**Interfaces:** Consume Task 1 fixtures and existing classifier interfaces. Produce normalized cause, evidence, confidence and retry action; measured reset information must remain distinguishable from a local backoff.

- [ ] Write `TestOpenCodeRefusalEvidence` for every Task 1 case: a free-error name confirms a reported refusal, not a quantified quota or network membership; explicit client restriction must not trigger auth refresh; unknown body remains unknown.
- [ ] Write `TestOpenCodeResetAuthority`: valid Retry-After seconds/date, absent/invalid/overflow/past values, conflicting Date and body signals. Honor usable retry guidance without claiming it proves which budget is exhausted; never infer midnight solely from public source.
- [ ] Write `TestOpenCodeAcceptedStreamFailure`:200/error and empty/truncated completion cannot count as successful output; errors after commit cannot authorize transparent replay. Preserve existing fragmented-placeholder bounds.
- [ ] Run `go test ./providers/opencodefree -run 'TestOpenCode(Refusal|Reset|Accepted)' -count=1` for RED, implement the module classifier with typed JSON/header parsing, then obtain GREEN. Reuse an existing parser before adding one.
- [ ] Verify the unrelated-provider fixture classifies its own errors without OpenCode imports. Review, commit `fix: preserve refusal and reset evidence`, and perform the installed gate.

## Task 4: Integrate shared constraints, restart and passive feedback

**Files:** Modify `internal/runtime/{policy,health,quota_persistence}.go`, `internal/store/operation_quota.go`; create `internal/store/quota_subject.go`, `internal/runtime/shared_quota_test.go`, `internal/store/quota_subject_test.go`; update existing store schema ownership and test fixtures together.

**Interfaces:** Consume Task 2 constraints and Task 3 outcomes. Existing `PolicyGate.ObserveOutcome`, `SetQuota`, `Usable` and `ExplainRoutes` remain the generic entry points; extend their data contracts rather than adding OpenCode paths.

- [ ] Write `TestSharedQuotaLifecycle`: real-attempt observation affects admitted siblings; unrelated subject/group remains eligible; reset expiry releases only that constraint; unknown reset uses bounded local scheduling policy, never a fabricated reset.
- [ ] Write `TestSharedQuotaGenerationAndRestart`: rename/reload/restart preserves valid evidence; new subject generation cannot inherit it; credential refresh cannot clear an independent network budget; removed memberships stop affecting routes.
- [ ] Write `TestSharedQuotaPersistenceFailure`: bounded queue/spool behavior, fresh-generation fencing and restart replay retain truthful status; no global execution lock or background network check.
- [ ] Run `go test ./internal/runtime ./internal/store -run 'TestSharedQuota' -count=1` for RED, implement against existing persistence/authority merge and get GREEN, then run the same scope with `-race`.
- [ ] Review, commit `feat: enforce scoped quota evidence across routes`, and perform the installed gate. No DB migration compatibility branch is retained for obsolete development contracts; do not reset user state without resolving the exact affected DB first.

## Task 5: Make CLI/TUI diagnostics actionable

**Files:** Modify `cmd/gobroom/main.go`, `internal/tui/{app,rows,setup,network}.go`, existing daemon control projections; extend `internal/tui/live_provider_test.go`, `cmd/gobroom/network_test.go`; create `cmd/gobroomd/provider_refusal_test.go`.

**Interfaces:** Consume ordinary daemon IPC status/route-explain and existing setup actions. Project `reported cause`, `effective scope`, `reset authority`, `local retry deadline` and `next permitted action` separately. Existing JSON clients receive typed fields, not text to reparse.

- [ ] Write `TestProviderRefusalProjection`: when all candidates are suppressed, public output and control diagnostics retain safe causal information rather than only `no_route`; a no-route graph remains distinguishable. Do not expose provider body/identifiers verbatim or turn a quota error into authorization to retry.
- [ ] Write `TestTUIProviderWorkflowActions`: provider/connection setup, explicit profile admission, discovery or custom model, Physical grouping, ordered role Combo, publication, exact-source test and request evidence are keyboard actions through IPC; detail pane supports the relevant actions, not view-only values.
- [ ] Write missing-reset/client-restriction/help/cancel cases: display unknown honestly; no “refresh account” for anonymous quota; no “retry now” that secretly clears state; exit TUI leaves daemon independent.
- [ ] Run focused CLI/TUI/daemon tests for RED; implement safe projections and existing action bindings, then obtain GREEN. Do not create a second UI workflow engine.
- [ ] Review, commit `feat: expose actionable provider readiness`, perform the installed gate and a real PTY keyboard walkthrough against an isolated fixture daemon.

## Task 6: Complete deterministic reference-provider acceptance

**Files:** Extend `cmd/gobroomd/opencode_test.go`, `providers/opencodefree/*_test.go` and `examples/external-provider-module/`; update `docs/OPENCODE_CODEX_ACCEPTANCE.md`.

**Interfaces:** Existing stock-daemon fixture and external-provider module, plus Tasks 2–5. Cross-provider controls use a separately implemented fixture that cannot import OpenCode.

- [ ] Add failing `TestStockOpenCodeConstraintWorkflow`: installed-equivalent setup → discovery → Physical → public role → JSON/SSE → refusal → truthful public/control result → reset/restart. Assert `/models` exposure is configured, not accidentally inherited.
- [ ] Add `TestReferenceProviderFallbackCommitBoundary`: precommit confirmed rejection may use an eligible independent source under ordinary replay policy; postcommit text/tools cannot be replayed; a sibling sharing an exhausted admitted constraint is skipped.
- [ ] Add `TestIndependentProviderQuotaSubject`: independent module uses the same contract with different model/error/session behavior and zero OpenCode imports. Kernel source must not change to add this fixture.
- [ ] Obtain RED then GREEN with `go test ./cmd/gobroomd -run 'Test(StockOpenCode|ReferenceProvider|IndependentProvider)' -count=1`; run full tests/vet and external-module target. Exercise multi-turn caller tools, reasoning and supported image cells; explicitly reject unsupported cells.
- [ ] Review and commit `test: close deterministic reference provider vertical`; perform the installed gate and record fixture-only status honestly.

## Task 7: Live acceptance, second provider and resource gate

**Files:** Update `docs/OPENCODE_CODEX_ACCEPTANCE.md`, `docs/PROVIDER_E2E_ACCEPTANCE.md`, `docs/PRODUCT_STATUS.md` and `docs/IMPLEMENTATION_PLAN.md`. Product code changes discovered here return to the owning task's RED/GREEN cycle.

**Interfaces:** Installed daemon/CLI/TUI and existing user-approved test configuration. No live mocks counted as account acceptance.

- [ ] Freeze a finite live budget: at most six OpenCode inference attempts for the initial acceptance run, concurrency one, automatic test retries disabled. Stop the entire OpenCode live run on its first quota/client restriction, honor existing cooldowns, and report pending cells. Transport/framework fallback must not multiply the attempt budget. Discovery is separate and invoked once when needed.
- [ ] Prefer the already configured exact GLM source only if currently admitted/eligible. Keep a dedicated single-source Physical and public test Combo; do not borrow sibling fallback to claim success. Verify JSON, SSE, caller tools/reasoning and one multi-turn path within the budget where supported. A single response may satisfy multiple evidence cells.
- [ ] Record build, exact source/model, protocol, request/attempt ID, timing, usage presence and safe outcome/reset provenance. Do not clear cooldown, change identity, weaken a profile or replace a model silently to make the run pass.
- [ ] If OpenCode succeeds, independently authenticate Codex through existing setup and run its cohort acceptance; if unavailable, retain independent fixture proof but leave second live-provider acceptance open. Prior login challenges must be rechecked, not reused blindly.
- [ ] Measure the same installed build/configuration at idle, under bounded local fixture concurrency and after clients disconnect: RSS, goroutines, pool retention, allocations, latency distribution and daemon/IPC responsiveness. Compare against the same fixture baseline with the OpenCode module inactive; fix statistically repeatable unbounded retention or request serialization before closure. Live network latency is not a kernel benchmark.
- [ ] Commit the evidence as passed/blocked/pending per cell. Do not claim M15 closure, feature parity or unlimited Free availability from this cohort.

## Execution and installed gate

Execute Tasks 1–7 in order; reviewers may inspect independent fixtures in parallel, but shared contract changes precede their consumers. Commit each independently verified task, not a large unreviewed end-state.

After every task that changes executable behavior: run focused tests, `make install-all`, resolve the installed binary path/version, and exercise the corresponding feature through that CLI against an isolated DB/socket/listener. Announce any user-service restart and check active work first. Record installed fixture evidence separately from live evidence. Docs-only tasks do not install or restart anything.

Before final completion run `go test ./...`, `go vet ./...`, relevant `-race` suites and `make test-external-provider-module`; rerun installed CLI and PTY acceptance. Validate all documented commands against actual `--help` at execution time, without placing secrets in arguments or transcripts.

### Closure checklist

- [ ] Actual OpenCode text inference succeeds through a published Combo; JSON/SSE and supported tool/reasoning cells have explicit evidence.
- [ ] Setup, discovery/custom input, Physical/Combo authoring and source tests work through CLI and keyboard TUI; neither owns daemon state.
- [ ] Unknown refusal scope/reset is represented honestly; independently proven shared constraints suppress only admitted members.
- [ ] Source-isolated errors, fallback commit boundaries, persistence/restart and cancellation pass deterministic gates.
- [ ] An unrelated external module consumes the shared primitives without OpenCode imports or kernel edits; actual second-provider usability is separately recorded.
- [ ] Bounded resource tests, installed build evidence and remaining live blockers are recorded. No anti-abuse bypass is part of acceptance.

If upstream access remains refused, deliver the verified implementation and blocker evidence, but leave live closure unchecked. No further architecture expansion solely to explain an opaque remote refusal.
