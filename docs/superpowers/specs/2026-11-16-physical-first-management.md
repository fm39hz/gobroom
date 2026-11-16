# Physical-first management and task-oriented TUI

Status: approved product direction, specified target; not an implementation
completion claim. Date: 2026-11-16. This supersedes the earlier management
contract of root Discovered/Physical/Combo CRUD tabs and suggestion-based
routine Physical grouping. Historical acceptance remains evidence only for
its stated old workflow.

Grounding: [source UI inventory](../../reviews/2026-11-16-source-ui-task-mapping.md),
[vision](../../VISION.md), [Physical semantics](../../PHYSICAL_MODELS.md).
Source reference: local 9router `1fe586bb`/0.5.112; current gobroom `bfed2f1`.
No screenshot workflow, new library choice or provider-specific kernel branch
is required by this design.

## 1. Outcome and product boundary

A user sets up provider connections, explicitly runs Discover/Reconcile, and
immediately obtains automatically maintained Physical models. The user does
not approve/import raw IDs individually or construct every Physical by hand.
They correct an identity only when necessary and compose manual role Combos.
Provider lifecycle updates its sources without dismantling the role graph.
The daemon performs these transitions with no TUI attached.

Quota, usage/cost, network profiles/pools, request diagnostics, access controls
and applicable transform controls remain useful product capabilities. They
are organized by task, not discarded to reduce panel count. IDE MITM/DNS/CA
mutation, external harness-config installers and cloud relay installers remain
outside the normal routing-management path.

## 2. Domain and ownership

| Type | Identity/owner | Meaning and authority |
|---|---|---|
| Provider definition | Exact versioned module/manifest ref | Endpoints, auth, codecs, discovery/evidence binding, identity rules and classifiers. Built-in/custom use the same primitives. |
| Provider node | Stable installation ID | Configured definition, prefix, endpoint, operator enablement. Prefix is attribution/search, never Physical identity. |
| Connection | Stable account ID under provider | Secret/auth generation, account enablement/priority, transport assignment and observed catalog evidence. |
| Upstream model | Provider ID + exact upstream model ID | Internal discovered/custom catalog data, model profile, opaque execution data and identity evidence. Not an ordinary top-level CRUD screen. |
| Source route | Upstream model + connection | Executable binding, account availability and effective eligibility. Multiple accounts are not multiple Physical identities. |
| Physical | Stable ID + canonical identity + display name | Automatically maintained source membership; user-owned corrections, source preferences, policy, model overrides and exposure. A display rename must not break references. |
| Combo | Stable ID + display/public name | User-owned ordered Physical/Combo references, strategy/options, reasoning/loss policy and exposure. |

Use one canonical typed graph/config contract, not a new parallel graph for
the TUI. Control/persistence and compiled runtime types remain distinct where
their authority differs. A source route is not a Physical/Combo model node.
Existing kernel `Route` and tagged `ModelPhysical`/`ModelCombo` separation is
retained and completed with lifecycle ownership, not replaced by provider
string dispatch. Source IDs, Physical IDs and Combo IDs must not be mixed in
untyped member strings. JSON/schema binding supplies public DTO contracts.

```text
provider + connections
       │ explicit Discover/Reconcile
       ▼
catalog/evidence → identity resolver → maintained Physical sources
                                             │ user edits
                                             ▼
                                  manual Combo/role graph
                                             │ explicit exposure
                                             ▼
                                       /v1/models
```

## 3. Identity resolution and automatic membership

Resolution returns a typed canonical identity key, source fidelity/evidence,
rule ref/version and a reason. Prefix removal affects display only; exact
upstream IDs remain unchanged for dispatch. Version/date/size/quantization and
other material variants are not erased merely to make names match.

Precedence, highest first:

1. Persisted explicit user identity/membership correction for the source.
2. Provider/module-declared canonical identity or authoritative alias evidence.
3. Versioned deterministic identity rules over typed discovery metadata/IDs.
4. An automatically created singleton Physical with unresolved identity state.

This is not a suggestion/approval queue. Every accepted catalog source obtains
a Physical association automatically. An ambiguous source gets an inspectable
singleton/needs-review state rather than remaining stranded in raw-model CRUD.
Do not merge ambiguous identities into an existing Physical. Explicitly
dynamic/auto upstream models remain labelled dynamic and retain the existing
fidelity/policy opt-in boundary; never claim they are fixed weights.

Reconciliation is idempotent: the same observation/rule version does not create
new Physical IDs, duplicate memberships or change user order. Resolver updates
may revise auto-owned associations and record a diff, but cannot undo pinned
user corrections. User split/reassignment updates those corrections atomically;
the next discovery must not reconstruct the old mistaken group.

Automatic source defaults are deterministic. Explicit source enablement,
priority/order and policy preferences survive re-fetch, account disablement,
prefix/display renames and ordinary disappearance/reappearance. Passive ranking
may change effective request order without rewriting configured order.
No discovery operation adds, removes or reorders a Combo member.

## 4. Manual discovery trigger, automatic reconcile

Initial trigger is manual only: a selected connection, or an explicitly selected
provider/account set. Provider-wide means all selected enabled accounts, not
silently the highest-priority account. Disabled accounts are reported skipped;
the caller may explicitly include them only through a declared administrative
mode. No startup fetch, scheduler, per-request catalog fetch or health ping is
introduced implicitly.

One operation performs fetch → bind/validate → reconcile catalog/evidence and
Physical membership → compile/publish snapshot → report the result. Fetching
runs outside the writer transaction and inference hot path. Concurrency and
input/model/result bounds are explicit and bounded; reuse existing lease,
cancellation, action/job and snapshot primitives instead of a second controller.

Initial defaults are two concurrent fetches globally, one active fetch per
connection, a 30-second fetch deadline, a 4 MiB response limit and 4,096 models per
account. Respect stricter module/operation bounds. Exceeding a limit is explicit
partial/truncated or failure, never complete-negative evidence. Keep at most 16
active/queued jobs and 64 completed result summaries, with 24-hour maximum retention
(capacity eviction can be earlier). Diff pages default to 100 rows and encoded
pages to 64 KiB. Results state truncation
and continuation explicitly. Duplicate-start protection applies within admitted
job/receipt retention; expired/unknown job IDs are not silently retried by clients.
These limits are configurable within validated operator bounds, not a claim
about production capacity or authority to bypass upstream restrictions.

Per connection, one transaction applies accepted catalog rows, exact principal/
definition-scoped execution data, availability evidence and auto membership.
Compare the credential/principal, effective provider definition and reconciliation
generation captured before fetch. A result from a replaced credential, provider
or superseded job cannot overwrite newer state. Recheck explicit correction
revision inside the transaction; stale mapping decisions are recomputed or
rejected, never applied over a user correction.

| Observation | Required behavior |
|---|---|
| Complete catalog | Returned IDs gain positive evidence; omitted owned IDs become not-listed/inactive, not silently user-deleted. Reconcile corresponding active memberships. |
| Partial/truncated catalog | Add/update positive observations only. Omission cannot revoke membership/evidence. |
| Fetch/schema/auth/transport failure | Record operation failure separately; retain prior catalog/mapping/preferences. Do not manufacture empty-complete success. |
| Static registry | Candidate data plus explicit account assignment; not proof that an account can invoke the model. |
| Custom upstream ID | Exceptional provider/account action; passes through the same resolver/membership path and preserves explicit assignment across refresh. |
| Source reappears | Reactivate derived availability on the same identity/binding where applicable; preserve operator disablement and preferences. |

A batch may have per-account successes/failures. Each account commit is atomic;
the operation reports partial results rather than claiming whole-batch success.
Snapshots publish coherently from committed state. A publication error reports
durable control revision and actual serving revision; never roll back an
already committed operation in the UI or blindly resubmit it.

Cancel before commit leaves that account unchanged. Cancel after commit does
not undo it; report the committed outcome and publication state. Detaching a
client does not transfer job ownership to another client or require the TUI
for continuation. Repeated command IDs within receipt retention do not duplicate
committed mutations. On daemon restart, uncommitted jobs are reported interrupted
and require an explicit new/resume command; they do not refetch automatically.
Committed receipts recover their actual publication outcome. Local snapshot
recovery must not repeat the upstream fetch or config mutation.

## 5. Provider/account lifecycle

Effective source state combines independent facts:

```text
operator source preference
  ∧ provider enabled
  ∧ connection enabled / credential activation
  ∧ observed availability or explicit custom/static assignment
  ∧ request capability/limits/compatibility
  ∧ current passive health/quota admission
```

Keep those facts and causes separate. `listed`, `native tools`, `not in
cooldown` and `successfully invoked` are not interchangeable readiness claims.

| Operation | Atomic/configuration effect |
|---|---|
| Disable provider | Inherit provider-disabled eligibility for all owned sources; preserve account/source user flags and identities. Other providers remain eligible. |
| Enable provider | Recompute effective state. Never enable an individually disabled source/account or clear independent quota/cooldown evidence. |
| Disable/delete connection | Affect that account's bindings/evidence and owned transport/quota memberships; preserve other accounts and raw model identity while still owned. |
| Delete provider | Remove owned connections, catalog/evidence/execution data, auto memberships, transport assignments and quota-group memberships through one lifecycle service. No requirement to manually dismantle Physical/Combo references first. |
| Physical loses final source | Preserve stable identity, overrides and manual Combo references; mark zero-source/unavailable. Do not silently remove or replace the role member. |
| Cleanup | Unreferenced, untouched, auto-owned empty identities may be explicitly garbage-collected by policy; retained/user-owned/referenced identities cannot be guessed disposable. |

Deletion may require one clear user confirmation showing its affected scope,
not per-source teardown. IDs are not rebound to unrelated replacement objects.
In-flight requests retain their pinned snapshot and obey existing credential/
network revocation and drain fences; new requests see the newly published state.
Do not introduce a global inference lock for lifecycle mutations.

## 6. Proposed control contracts

These are target names/shapes to implement, not currently available endpoints.
They use existing IPC/optional authenticated HTTP control and exact versioned
schemas; CLI/TUI share the same DTOs and services.

| Command/view | Contract |
|---|---|
| `catalog.reconcile.start` | `{requestId,scope:{providerId,connectionIds,includeDisabled?},expectedConfigRevision}` → daemon-owned job ID/revision. `includeDisabled` defaults false and is explicit administrative intent; listed accounts must belong to the provider. Empty account selection means all eligible accounts in that provider. No per-ID import/group approval list. |
| `catalog.reconcile.get` | Job status, bounded progress, per-account completeness/outcomes, catalog/membership diff, control/serving revisions, safe errors. |
| `catalog.reconcile.cancel` | Explicit job ID + expected job revision; phase-aware committed/cancelled result. |
| `physical_models.list/get` | Stable Physical identity, configured policy/exposure, source counts, effective readiness summary and needs-review state. |
| `physical_models.sources` | Account-bound source rows, upstream IDs, configured/effective states and provenance; prefix/capability/account filtering. |
| `physical_models.correct_identity` | Fenced correction/split/reassignment with explicit identity evidence and persisted precedence over auto reconciliation. |
| Provider/connection lifecycle | Fenced enable/disable/delete with bounded cascade diff and publication outcome. Existing referenced-route rejection is replaced, not worked around in clients. |
| Combo mutation | Fenced manual member/order/policy/exposure transaction; tagged references only. |
| `requests` / `constraints` views | Selected logical model and actual source, attempts, compatibility/losses, usage/cost and passive limit causes/deadlines. Tool proposal/result boundaries are distinguished from external tool execution. |

Revisions distinguish entity/config state, account/principal generation, job
revision and serving snapshot version. They are not interchangeable counters.
Secret material and opaque execution state do not enter public diffs or
secret-free bundles. Portable bundles include definitions, identity rules/user
overrides and manual graph intent; exclude observed availability, jobs, passive
runtime state and derived auto-membership caches. Rebuild those locally.

Pre-release schema/API changes are direct replacements. Do not retain old
per-model import/grouping APIs or shadow catalogs as a compatibility workflow.
Use isolated fixture DBs; any real development DB transition targets an exact
path and preserves/recreates explicit configuration deliberately. Never touch
the reference 9router DB or silently wipe user state.

## 7. Task-oriented TUI contract

Five root blocks: compact Status, Providers, Physical, Combos, Requests.
Endpoint/access, network profiles/pools, transforms, pricing/config and service
tasks are contextual/System views reachable through actions/palette. They stay
fully operable without consuming a permanent root frame each.

```text
left object navigation       wide main work surface
──────────────────────      ───────────────────────────────────────────
Status                      endpoint/service/access task
Providers                   account table / setup / reconcile job+result
Physical                    source table / effective state / corrections
Combos                      manual ordered members / policy / exposure
Requests                    attempts / constraints / accounting / trace
```

There is no root Discovered list or global Connections admin tab. Raw catalog
and connection records remain accessible inside their provider/Physical
context. Left selection previews the real workspace rows and actions; Enter
focuses/drills into that workspace. Default main content is not detail JSON.
Inspectors are optional (`v`), and candidate pickers open on Add instead of
permanently occupying half an editor. List/cursor/filter/selection/breadcrumb
ownership uses stable context IDs and survives navigation.

| Input | Meaning outside text/modal input |
|---|---|
| `h/l`, `1..5` | Choose left blocks when navigation is focused; j/k never crosses blocks. |
| `Tab` / `Shift-Tab` | Explicit left/main focus movement; forms own their field traversal. |
| `j/k`, `/`, Space | Navigate, search and select the focused list. Hidden selections retain exact IDs and a visible count. |
| Enter / Esc | Drill/focus task / return; dirty drafts require explicit discard confirmation. |
| `[` / `]` | Named subviews within the focused context, not unrelated root entities. |
| `R` | Explicit Discover/Reconcile in provider/account context; clear scope and network side effect. |
| `r` | Refresh local daemon views only; never implicitly fetch/probe upstream. |
| `a`, `e`, `b` | Contextual add/edit/activation tasks, shown in action help. No silent different object target. |
| `J/K` | Explicit configured order changes in an ordered draft. |
| `p`, Ctrl-S | Stage model exposure / commit complete model draft. Never a second publication object. |
| `?`, `:` | Context action list / command palette including System tasks. |

Provider setup is a complete task: select definition/auth mode → enter account
configuration → explicit endpoint/auth test → explicit reconcile → see Physical
results. Results show created/changed/unavailable groups and failures, not a raw
ID picker plus a separate grouping form. No periodic network check is required.

Physical workspace shows source provider/account/upstream ID, identity fidelity,
configured/effective enablement, catalog freshness, capability/limits, passive
quota/reset/cooldown, price and observed performance where known. Unknown is
visible. Users can filter by provider prefix, adjust preferences/policy, probe
explicitly and correct mappings. Correction is exceptional management of the
Physical identity, not routine catalog maintenance.

Combo workspace shows the ordered set of Physical/Combo members, effective
availability/capability summaries, strategy/options and staged exposure. Add
opens a searchable picker of unique models; prefix search uses underlying
sources without duplicating Physical rows. No discovery path mutates this draft.

Requests/constraints keep filtering, sorting, cost accounting and useful quota
controls. They distinguish catalog presence, request compatibility and observed
health; show last observation/freshness rather than inventing readiness. A tool
trace reports proposed tool call, forwarding and submitted result separately;
the daemon never claims it executed a harness-owned tool. This delivery requires
request-level tool intent/compatibility evidence; a complete persisted tool
argument/result timeline is a separate explicit capability, not assumed from
token usage or generic request logs.

## 8. Acceptance and limits

1. API-key and one OAuth fixture complete setup→explicit reconcile→automatically
   populated Physical list without a per-model import/grouping step.
2. Two providers and two accounts report equivalent IDs; one Physical gains
   correctly scoped bindings, exact upstream IDs remain intact and rerun is
   idempotent. Distinct revisions/quantizations and ambiguous sources do not merge.
3. User mapping correction, source disablement/order and Physical ID survive
   reconcile, prefix rename and observation disappearance/reappearance.
4. Complete/partial/error/static/custom catalog cases follow section4, including
   one failed account in a successful batch and an account replaced mid-fetch.
5. Provider/account disable→enable preserves individual preferences and unrelated
   constraints. Delete atomically removes owned data/memberships; other sources
   and every manual Combo member/order/exposure are unchanged.
6. A zero-source referenced Physical is visibly unavailable, not rebound or
   silently removed. Published Combo names remain explicitly configured names;
   execution readiness is reported separately.
7. Late jobs, cancellation at commit boundary, stale corrections and publication
   failure produce truthful result/revisions, with no partial per-account graph.
8. TUI real key sequences exercise all five root tasks, visible actions, filters,
   focus, add/edit/order/exposure, cancel/stale replies and provider cascade.
   Metadata, candidate selection and refresh cannot bypass a staged mutation.
9. CLI operates the same service/contracts headlessly; closing TUI does not stop
   inference or an accepted job. Control remains responsive during a held stream.
10. Temporary installed daemon/CLI and PTY acceptance, relevant race tests and
    bounded resource samples accompany source tests. Actual provider/harness
    usability is a separate named live gate; fixtures cannot stand in for it.

This spec does not promise arbitrary semantic identity inference, every provider
catalog's completeness, every media operation or universal tool/signature
compatibility. Those limits remain explicit and must not recreate the old
routine manual catalog/grouping workflow.
