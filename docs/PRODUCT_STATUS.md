# Product progress

Snapshot: 2026-12-31. This is a use-case-level review, not a completion
percentage or a parity claim. The [roadmap](IMPLEMENTATION_PLAN.md) owns
milestone status, [use cases](USE_CASES.md) own product acceptance, and
[M15 conformance](M15_CONFORMANCE.md) records architecture evidence.

The [Physical-first spec](superpowers/specs/2026-11-16-physical-first-management.md)
now owns the target management flow; its [plan](superpowers/plans/2026-11-16-physical-first-management.md)
has typed graph/source-state and identity-resolution foundations. Stable
Physical/Combo IDs flow through store, snapshot compilation, bundle round-trip,
and rename. Installed CLI/daemon upsert and delete accept stable IDs; a temporary
installed-CLI create/rename/list/delete sequence passed against the user daemon.
Catalog refresh and `physical-models reconcile` now create Physical models
automatically through the versioned `qualified-upstream-id@4` rule. A name has
one Physical and never carries a vendor or provider prefix. When a name is
already taken, for example by a model the operator made, a further offer gets no
Physical of its own and is suggested under Matches instead. A bare ID joins the
vendor's model when exactly one vendor in the catalog publishes that name; known
vendor aliases such as `grok` and `zai-org` and other spellings of a version are
folded, and the server in an aggregator's ID is never part of a name.
`:free` offers stay a separate model so that a free group never falls through to
a paid route. `:batch` and `:tee` offers, router targets such as
`openrouter/auto`, and delisted routes stay under Discovered only.
Floating `latest` names stay singletons.
Reconcile re-derives automatic models from older rule versions, but leaves
edited or exposed ones alone and keeps the ID of any that a Combo uses. Removing a source from an automatic group is not undone by
the next pass. Daemon-owned reconcile jobs, provider lifecycle cascade and
persisted identity overrides remain pending. User management starts
at Physical; manual role Combos stay independent. This correction changes the
acceptance bar, not the implementation status of completed semantic primitives.
The dated receipts below remain historical; no new live/installed/performance
pass is claimed by this foundation checkpoint.

Latest installed curation checkpoint: `baf92ba` adds a typed, read-only split
preview and fenced atomic source-to-new-Physical transaction, consumed by CLI
and the staged TUI review workspace. Existing role Combo links and exposure
remain explicit. Real TUI→daemon and installed CLI gates pass; the user service
is healthy at revision 580. See [split acceptance](PHYSICAL_SPLIT_ACCEPTANCE.md).
This advances the catalog→Physical→role journey; whole-catalog batch review,
live provider/harness acceptance and broader resource gates remain open.

## Integrated work in progress — 2026-11-11

The dated receipts below remain historical evidence, not current whole-product
acceptance. The reference-provider continuation has committed shared budget
ownership/persistence and typed public refusal context; the CLI/TUI management
integration has passed source and installed-client verification at `b48decf`.
Only the coordinator runs builds
and tests; small-model agents edit disjoint frontend/test scopes.

| Journey | Evidence now | Remaining acceptance |
|---|---|---|
| Provider/account setup and inventory | Existing scoped API-key/OAuth setup, discovery/import and custom-model contracts; OpenCode live inventory previously worked. | Actual OpenCode inference and independent Codex login/inference remain unproven. Historical catalog success is not current availability. |
| Physical sources → role Combos → `/models` | Existing editor/onboarding fixtures; new stock fixture exercises three single-source roles and rejects hidden Physical/source discovery. | Full installed keyboard authoring and broader catalog grouping/review remain separate gates. |
| Consume JSON/SSE, tools, reasoning | Stock daemon fixtures cover caller tool schema, fragmented arguments, reasoning effort/output and two-turn tool-result/session history. PNG input is preserved when discovery advertises it; unknown/explicit unsupported image support reject before dispatch. A separate generic-provider → Anthropic fixture proves committed tool data cannot replay after truncation. | Complete live harness/modality coverage, including source-isolated tools/reasoning/multi-turn, is not established. |
| Headless Unix operation and control | Installed group CAS/CLI mutation workflow passed on an isolated daemon. Actual PTY navigation/form-entry/cancel/back/quit passed; daemon remained `ok`, control=serving=575 after frontend exit with no persistence failures/drops. | Broader installed keyboard authoring and recovery remain separate gates. |
| Passive limits and recovery | Shared owner/generation, operation isolation, replay, restart, bounded local deadlines and memory/SQLite partial-field semantics have fixtures. Management tests cover stale/concurrent writes and same-owner readmission; an independent module composes its own opaque auth/error schema with shared-budget controls through the public SDK. | High-contention recovery, combined installed recovery and wider provider evidence shapes remain open. No egress identity is inferred from profile equality. |
| Portability and extensions | Private group configuration remains excluded from secret-free bundles; typed public failure diagnostics use independent-module proof rather than provider-name kernel branches. | C1–C6/SG closure, alternate databases, remote logging and hosted multi-writer sync are not implied. |
| Resources and responsiveness | Installed `ea05c86` exposes on-demand Go counters through status. Five process runs passed: 6,000 valid direct/proxy JSON/SSE responses; median idle/peak RSS 31.96/36.97 MiB, held-stream IPC 0.560 ms. Daemon goroutines were 32 idle, 38 held and 34–35 immediately after load. | Saturation/soak, pool retention over time, active provider TLS and larger graphs remain open; short local runs are not a universal performance claim. |

The original reference application database is not modified. No importer,
automatic quota polling, identity rotation or bypass mechanism is part of this
delivery. Source, deterministic, installed, PTY and live evidence are recorded
separately in [cohort acceptance](OPENCODE_CODEX_ACCEPTANCE.md).

Installed `07ac01e` extends Physical source eligibility with the shared versioned
image MIME evaluator. Stock-provider and independent-module fixtures verify
matching admission, mismatched/unknown-format exclusion and ordered Combo
selection without probing an incompatible source. Actual installed daemon and
CLI gates pass using a declarative manifest and temporary state. Requirement
provenance preserves explicit intent while recomputing derived facts after
transforms; quoted image data-URL text no longer creates vision requirements.
The real service remained healthy at revision 579. Live provider/harness and
broader format/conditional-capability/performance gates remain open.

The [main-workspace delivery](MAIN_WORKSPACE_ACCEPTANCE.md) replaces the
inspector-first management path: Provider/Connection inventories and ordered
Physical sources/Combo members now have main-owned cursor, filters, selection,
parent navigation and staged saves. The installed TUI was checked through
draft/add/drill/discard and scoped connection editor/network-picker flows;
the real graph/credential fingerprint stayed unchanged. Advanced batch,
runtime recovery/trace and hosted client-access controls remain separate work.

Latest installed checkpoint: stored versioned network profiles/assignments now
reach daemon consumers and CLI/TUI controls. Review fixes close provider-cascade
cleanup, post-commit network publication under frontend cancellation and private
proxy error text. See [provider E2E acceptance](PROVIDER_E2E_ACCEPTANCE.md): Orca
passed the TUI/IPC-managed graph and live JSON/SSE path; OpenRouter management
passed but inference hit upstream shared-pool rate limiting. Catalog search now
actually filters Bubbles lists/pickers instead of dropping their async replies.
This supersedes the historical foundation-only networking checkpoint below;
it does not establish full provider, harness or architecture parity.

Registered operation errors now have a required safe precommit client boundary
(provider host contract 14), independently exercised with a non-stock wire
schema and reused job primitives. Ordinary error text and staged upstream
headers do not become public failure output. This is a bounded architecture
follow-up, not broad provider parity; see [F1 acceptance](CLIENT_FAILURE_ACCEPTANCE.md).

The source-backed Qoder fixture exposed a native-model data-flow gap. The
[account-scoped contract](MODEL_EXECUTION_DATA_ACCEPTANCE.md) now carries exact
schema-bound private discovery values through atomic import, immutable routes
and normal API serving, including shared-node accounts and same-ref manifest
scope changes. Explicit codec options are no longer the only available path.
Inference/operation probes now share that resolver too; the
[probe acceptance](MODEL_CONTEXT_PROBE_ACCEPTANCE.md) covers observations without
inventory, selected-account wire data, late scope edits and preparation privacy.
The subsequent [configured model-source primitive](CONFIGURED_MODEL_SOURCE_ACCEPTANCE.md)
adds manifest-selected layouts and native extraction without bespoke Go parsers.
The finite audit corrected stale missing-gate wording; it did not equate
provider-specific implementation breadth with a missing generic kernel hook.

## Current product shape

The [source-backed signing-provider fixture](QODER_VERTICAL_ACCEPTANCE.md)
demonstrates configured native model payloads through normal setup/model graph,
public JSON/SSE and restart, reusing existing signing and response primitives.
It is test evidence, not a shipped/live Qoder integration or dynamic catalog
acceptance; resource and provider breadth obligations remain open.

| User journey | What is demonstrated | What is not yet closed |
|---|---|---|
| Set up provider/accounts and obtain models | API-key onboarding, selected-connection endpoint tests, discovery/import review, custom assignments and entitlement fences through TUI/IPC/SQLite/API fixtures. Code/device setup shares the action coordinator; CLI and TUI can submit registered schema actions. Inference, quota, discovery and probes share scoped leases. Discovery import atomically fences catalog/evidence/health writes. | Broad live-provider auth acceptance, complete lifecycle/fault composition and polished acceptance across all provider schemas. |
| Turn sources into Physical models | Typed identity/revision/fidelity, source evidence, capability/limit projections, conservative grouping and model policies. | Whole-catalog review/split UX, stronger identity evidence and convenient capability comparison across sources. |
| Build role Combos and expose selected names | Ordered typed members, registry-backed strategy/options, source-prefix filtering, exposure and `/v1/models` have onboarding and editor acceptance fixtures. | Complete interactive/headless acceptance for every management action, including Physical exposure through the UI. |
| Consume the provider endpoint | Chat has fake verticals and a limited live acceptance history. Responses/Anthropic/Gemini, tools, JSON/SSE and committed-stream fallback have many deterministic IR fixtures. | The complete cross-protocol, reasoning/signature/history/continuity/modality matrix and live harness coverage. A supported vertical is not universal wire compatibility. |
| Run headless and operate through CLI/TUI | Daemon owns state, listeners and workers; Unix IPC lifecycle/ownership, stream-independent control, reload, logs, usage and installed-client smoke tests exist. | CLI/TUI operation probes now stream declared file artifacts through Unix IPC with bounded storage, interpreter validation and cleanup fixtures. Lazygit-like keyboard contracts and automated workflows do not alone establish polished UX for every screen. |
| Route from real health/quota/performance evidence | Passive feedback, reset-aware gates, usage, EWMA, bounded asynchronous persistence/spool and restart fixtures. Exact operation health/quota, workload ranking and affinity have deterministic integration evidence. The installed-process gate now measures PID RSS/CPU and JSON/SSE latency at 100 req/s for 30s/case. | More provider-specific evidence shapes, saturation/soak, TTFT and larger model graphs. The bounded local baseline is not proof of the “nearly invisible” whole-product resource target. |
| Configure, move and extend the product | Secret-free bundle export/validate/diff/apply, exact refs, single-writer portability, independently configurable control/data planes, and a separate static module executing JSON/multipart/signing/job fixtures. | Full C1–C6/SG1–SG7 closure; alternate databases, hosted multi-writer sync and direct remote log backends are not shipped features. |

Useful acceptance anchors include
`TestConnectionModelListToPublicComboOnboardingEndToEnd`,
`TestDiscoveredPhysicalComboOnboardingPublishesThroughModelsAPI`,
`TestComboEditorSaveAndExposureReachOpenAIModelsProjection`,
`TestKernelStreamsInterleavedToolLifecycleToAnthropicClient`,
`TestDaemonIPCReloadAndDeviceAuthRemainResponsiveDuringHTTPStream`, and
`TestPublicDaemonHostsExternalProviderModuleAndManifest`.

## Current integration milestone

### 2026-10-26 network client primitive checkpoint

The [managed client foundation](NETWORK_CLIENT_PRIMITIVE_ACCEPTANCE.md) at
`a38307e` adds typed proxy selection, owned reusable pools, current-binding
guards and a public client getter. Real proxy/TLS/HTTP2/CONNECT tests and the
installed standalone regression passed; real control=serving=529 and existing
config/credentials were unchanged. This is not user-configured per-connection
networking: stored profiles/assignments, controls, discovery/quota/probes and
OAuth context injection still need integration. Existing provider/model/role,
data-plane and daemon workflows are regression-tested, not replaced by a new
network dashboard. The known NaN value-type transport cache-key minor is
bounded and explicitly tracked in the acceptance map; M15 remains partial.

### 2026-10-26 guarded HTTP follow-up checkpoint

The scoped provider-owned capability and typed
`OperationBinding.TransportOptions` implementation are verified at `1966b5b`;
see [acceptance](HTTP_FOLLOWUP_ACCEPTANCE.md) and the
[dated plan](superpowers/plans/2026-10-25-guarded-http-followups.md). The
capability uses the injected configured client (including its proxy, TLS and
timeout), live lease and owner cancellation, same-origin or explicitly
approved-origin GET/HEAD, selected headers, shared request budgets and bounded
bodies. Provider job states remain module-owned. Typed transport options reach
the schema-validated factory, are defensively cloned, and remain excluded from
portable secret-free configuration. Explicit session-cookie headers can be
selected; ambient cookie jars are excluded. Fresh full tests, both vet runs,
literal conformance and focused race/count3 passed. Following install-all,
installed CLI acceptance passed race/count3 (56.952s); real daemon status was
ok, control=serving=528, bundle v9 valid and config/credentials unchanged.
`ConnectionTransport`/`ProxyPool` persisted rows are still not consumed by
runtime networking: the injected-proxy fixture does not prove per-connection
networking. Integrate that path through ordinary management and discovery,
quota and probe callers next. M15 remains partial; this does not claim live
BFL/Fal parity or product completion. Existing provider/model/role/client and
daemon management remain the current product surface; the implemented delta is
provider networking extension.

The [public policy/evaluator follow-up](PUBLIC_POLICY_EXTENSION_ACCEPTANCE.md)
addresses a real SDK gap: external modules could register strategies but could
not name all their public method contracts. Existing type aliases now expose
those identities, with independent strategy/options, capability exclusion,
fallback-authority and ordinary configuration/restart proofs. No new scheduling
engine or provider branch is introduced. The
[requirement audit](M15_CLOSURE_AUDIT_2026-10-25.md) maps finite C4/SG2 clauses
to evidence rather than requiring unlimited fault permutations. The next named
M15 obligation is guarded provider-owned follow-up HTTP; complete architecture
or live-provider parity is not claimed.

Configured discovery at `5473f86` extends the existing model-source factory:
pointer-bound catalog layouts, declared native output refs/dependency closure,
exact numbers and explicit completeness. The native proof module now uses it
instead of its own parser. Signed fetches, arbitrary new data schemas and live
provider/harness breadth are separate module implementation/acceptance work;
this change does not claim a finished Qoder integration or polished whole UX.

Native model execution data is implemented and installed at `cd6a61d`, following
the initial contract/store/serving checkpoint `6fd5294`. Probe integration at
`dd8e9f3` extends that flow to explicit chat/non-chat test commands without
requiring inventory or making implicit model-list calls. Expiring-state, live
provider and whole-product obligations remain distinct. No runtime library or
background polling loop was added for this contract.

The approved [hybrid usage plan](superpowers/plans/2026-10-22-hybrid-usage-implementation.md)
is implemented and verified against its [specification](superpowers/specs/2026-10-22-usage-contract-design.md).
The frozen catalog now supports bounded, private-by-default, exact-schema usage
values. The common envelope carries nullable input/output/cache/reasoning
counters, cost and throughput, plus registered values and bounded diagnostics.
Partial observations preserve absent fields; full snapshots can retract a
previously known quantity. Native normalization and client rendering share
those semantics. SQLite and daily summaries preserve unknown versus reported
zero and expose reporting coverage; TUI uses that distinction too.

Each actual upstream dispatch now has host-owned invocation/attempt identity
and one final accounting record, including rejected, failed and cancelled
dispatches. Sources receive bounded response/error evidence before release;
required accounting gates completion without granting replay or poisoning
health. Direct callbacks and aggregate partial updates share admission bounds.
Protocol bindings now preserve documented cache/thinking semantics and private
reported charges without inventing currency or treating them as estimates.
Historical extension values retain their immutable data descriptor, exact
schema documents and dependency pins after module removal. Ordinary lists
stay payload-free. Bounded opt-in raw retention, independently authorized detail
access and separate public-module inference/history/CLI acceptance are verified.
Scoped resource measurement and final combined review passed; C1 is not closed.
The [usage acceptance map](USAGE_ACCEPTANCE.md) records the spec's eight items
and distinguishes deterministic, installed-client and unmeasured boundaries.
Registered values do not automatically become aggregation, pricing or routing
inputs. Native passthrough alone is not normalized accounting.

The [typed-jobs plan](superpowers/plans/2026-10-22-typed-job-results-implementation.md)
has verified module-owned result artifacts and independently validated client
envelopes. It required a generic correction to remove the unintended text-event
requirement for non-chat operations. Projectors still consume artifact metadata,
while renderers receive schema-validated values; no second payload system or
direct projector access was introduced.

Session persistence now exposes queue rejection, asynchronous writer faults and
unexpected kernel Save errors through safe run-local counters and diagnostics,
preserving live continuity and acknowledged invalidation. Typed expected fences
are discarded without false degradation. Stop/Wait reports fault history after
joining the worker; this is not a new durable journal or hard shutdown budget.

Usage persistence now receives context through the existing atomic event/daily
transaction. It is independent of request cancellation and provider health.
The daemon owns producer close, a configurable cooperative drain budget, worker
join, and the retained Stop/Wait result. IPC and HTTP status share typed
received/persisted/failed/abandoned/queue-dropped counters. Lost acknowledgement
evidence remains degraded after a later successful write; raw database errors
are not exposed. Failed writes are not automatically retried.

The real-daemon fault fixture rejects a usage write while inference succeeds,
checks IPC/HTTP status and private-error-safe logs, restores storage and verifies
the next inference succeeds without provider retry. Worker/deadline fixtures use
standard contexts, channels and virtual time; cancellation-before-admission and
event/daily rollback have store tests. A cooperative budget is not a hard
wall-clock guarantee for arbitrary storage or all daemon workers.

C2 fallback accounting now has an exact selected-plan/usage assertion for both
compatibility exclusion and confirmed upstream rejection. Invocation, model,
route, provider and connection transforms run at their declared scopes; selected
steps occur once, rejected/skipped state does not leak. This required no new
routing logic or provider-specific core branch.

## Verified foundation

- Provider/account setup, discovery/custom assignment, Physical grouping and
  ordered role Combos reach selected public model names through normal control
  and serving boundaries. The table above owns remaining user-journey gaps.
- Exact compiled module/contract refs, schemas, compatibility/loss policy,
  operations/artifacts and auth actions share the frozen extension catalog.
  Independent modules execute through public provider/daemon APIs.
- Finite SG5 transform and SG6 replay boundaries have named conformance tests.
  Finite SG7 config isolation includes rejected apply during held SSE,
  secret/runtime-state-free export/import and exact CLI JSON numbers.
- Session preload independently bounds newest scoped state and persisted-time
  TTL. Provider-expired updates use ordered clear markers; graceful restart
  does not revive an older parent. Usage admission and close are synchronized,
  and accepted event drain completes before repository close.
- The measured performance fixture is reproducible with `make perf`.
  [Operations](OPERATIONS.md#local-performance-baseline) records its measured
  source checkpoint and limits. A separate
  [installed-process baseline](PROCESS_PERFORMANCE_ACCEPTANCE.md) now records
  isolated PID RSS/CPU and 30s/case request tails. Whole-product resource,
  saturation, long-term memory and provider/harness targets remain open.

Detailed named evidence lives in [M15 conformance](M15_CONFORMANCE.md).
Historical installation/version records remain in Git and that evidence file;
this overview is current state, not an append-only installation log.

## Latest acceptance

Session persistence checkpoint `eeec107` / `7eda7ed`: ordinary write failures,
queue rejection and unexpected custom Save errors now reach safe status/logs
and retained Stop/Wait errors without changing accepted inference, provider
health or replay. Expected authority/endpoint/expiry fences use a shared typed
result and count as nonfault `discarded`; SQL metadata failures remain faults.
Counter history is per daemon run, not an assertion of continuing disk mismatch.
Full regression/vet/conformance and focused three-run race passed. Real SQLite
shutdown-only failure plus a failing pre-drain snapshot mutation protect the
owner ordering. Installed-session CLI acceptance passed three race runs (6.894s);
main status=ok, control=serving=513, config valid and fingerprint unchanged.
Final review approved with one nonblocking drain-branch coverage minor, recorded
in the plan. No live provider calls. Root filesystem remains nearly full; only
owned build copies were moved recoverably to `/tmp`, not user data.

Task 8 checkpoint `fd33fb0` / `1be757f` / `1a642b1` completes both approved
usage and typed-jobs plans. All eight spec items have named evidence in the
[acceptance map](USAGE_ACCEPTANCE.md). Paired actual JSON/SSE extension proxy
samples now supplement helper costs; a small private extension adds about
30 KiB and 500 allocations/request in this workload. This is not negligible
overhead or proof of the ultra-light target. Standard three-second header
deadlines fix the reproduced idle-connection shutdown mechanism without a
body/stream deadline; the exact cause of all old intermittent failures is not
claimed. Full regression, root/external vet, conformance and final installed
gates passed. The entire external suite with installed CLI and race count 3
passed in 139.466s, including typed jobs. Final combined/scoped review has no
remaining findings. Main status=ok, control=serving=512, config validates,
fingerprint unchanged and usage rows 0/0. No live provider calls.

Earlier integration checkpoints:

Public usage-module checkpoint `71e66f4` / `881f453`: a separate module adds
private search units through existing codecs and public registration, persists
exact data contracts, and reads history after active-config/module removal.
Provider output 3 remains distinct from client-transformed output 103. Real
SQLite blocking/full-queue acceptance proves one inference with an explicitly
observed accounting drop, followed by a complete accepted-record drain.
Root/external regression, vet, conformance and selected three-run race passed.
After installation, `make test-installed-usage` passed six named CLI fixtures
across root/external modules, three race runs each. Main status=ok,
control=serving=506; config/credential fingerprint unchanged, usage rows 0/0.
Task 8 and final combined review remained open at that checkpoint. No live upstream traffic.

Capture/disclosure checkpoint `0bcfe20` / `767bab1` / `9b0e8e9`: bounded
opt-in raw usage, independently granted detail classes, authenticated HTTP
control, explicit CLI/TUI detail views and exact local retention are verified.
Full root/external regression, vet and conformance passed, with scoped review
fixes and selected three-run race suites. After `make install-all`, installed
CLI raw/detail, presence, attempt identity, historical reads and reported-charge
acceptance each passed three race runs. Main status=ok, control=serving=505,
zero persistence failures; configuration/credential fingerprint unchanged and
usage rows remained 0/0. Capture and detail grants remain off by default.
No live provider traffic or additional history loss occurred.

One initial full external run timed out at the existing HTTPS callback test's
Stop deadline. Its untouched test passed 33 subsequent focused repetitions and
later full regression/conformance passed. The cause is not established; no
shutdown fix is claimed. Task 7 public-module inference proof and Task 8
resource measurements remained open at that checkpoint.

Earlier verified protocol/history acceptance:

Protocol/history checkpoint `d2c587c` / `29ebd03`, inference acceptance
`2e8e5ed`: full root/external regression, vet, selected three-run race suites,
independent review and scoped fixes passed. Full conformance rerun passed after
one external-suite failure that did not reproduce in a direct run; its first
output was truncated, so no exact cause is claimed.

After `make install-all`, explicit installed CLI tests each passed three race
runs for charge JSON/SSE inference, history after module removal, per-dispatch
identity/fallback and unknown versus zero. Each JSON/SSE invocation retained
its own precise amount or explicit zero; ordinary controls exposed neither
extension values nor credentials. Installed public-module regressions for typed
jobs, catalog, concurrent JSON/SSE and response transforms also passed three
race runs. Main status=ok, control=serving=504, persistence failures=0;
configuration/credential fingerprint unchanged and usage rows 0/0 across the
upgrade. No live provider traffic or additional history loss occurred.

The initial nullable-usage cutover discarded 4 ambiguous events and 3 daily
rows under the pre-release reset policy, preserving configuration/credentials.
Exact earlier catalog, presence, typed-jobs and session-store acceptance records
are retained in [M15 conformance](M15_CONFORMANCE.md) and the linked task plans.
Typed jobs is an extension proof, not a hosted job service in the standard
daemon. The newer session-observability checkpoint above supersedes the earlier
queue-rejection-only evidence without changing those invalidation guarantees.

## Next core work

The [finite C1–C6 audit](ARCHITECTURE_AUDIT_2026-10-24.md) identifies a concrete
remaining named public-boundary proofs separately from provider breadth. F1's
registered client-specific precommit failure boundary is implemented and
verified; it is a regression gate, not next implementation work.

1. Complete the source-backed difficult-provider onboarding/serving vertical.
2. Complete a clause-by-clause C1–C6 audit against ordinary public-module/control/
   serving boundaries. Provider-specific codecs, envelopes and live-harness
   breadth are implementation/product acceptance, not an undefined universal
   core matrix. Usage and typed jobs now have finite combined acceptance, not
   a universal no-kernel-change catch-up proof.
3. Investigate repeated internal compatibility/usage copies while preserving
   ownership fences, then measure isolated RSS and sustained tail latency.
4. Finish explicit persistence-failure durability and whole-daemon shutdown
   obligations. Usage counters/cooperative cancellation are not a durable spool
   or a sandbox for uncooperative module code.

The named fresh-target module portability delta now has an executed
[acceptance map](MODULE_PORTABILITY_ACCEPTANCE.md): startup bundle activation,
ordinary apply, file-managed and DB-only restart, authenticated HTTP serving,
and exact-pin/runtime rejection before configuration writes. This strengthens
the configure/move/extend journey; it does not widen live provider/harness
coverage, finish catalog-management UX or establish the resource target.

The [SG1 composition proof](SG1_COMPOSITION_ACCEPTANCE.md) now joins real
tools/budget/signed-history inference with configured transforms, consistent
session-aware route explanation and installed controls. It also makes output
reservation IR-owned and keeps explicit sufficient Anthropic output limits.
This strengthens serving and management together; provider/harness breadth,
catalog UX and measured resource goals remain open.

The [public callback replacement proof](CALLBACK_REPLACEMENT_ACCEPTANCE.md)
now exercises replacing an account while provider authorization remains held,
late-result rejection and serving through restart. The existing generic
coordinator/CAS/activation implementation already satisfies this bounded case;
no provider-name branch or extra runtime subsystem was needed. Broader live
auth-provider and harness coverage remains separate product acceptance.

## Product-level exit gaps

1. Close the full semantic extension gate, rather than only the existing
   composition subset: compatibility, transforms, auth, replay/artifacts,
   reload and portable configuration must compose through the public module.
2. Broaden real provider/harness acceptance with explicit unsupported behavior.
   Provider catalog size and a generic codec do not prove every provider works.
3. Finish everyday management gaps and extend reproducible measurements to
   isolated idle/loaded RSS and sustained tail latency before claiming the
   core workflow is both polished and ultra-light.

Update this snapshot at integrated milestones and report these journeys
together. State whether evidence is source-level, a deterministic fixture,
an installed-client smoke test or a live provider run. Keep design contracts
separate from demonstrated product behavior.
