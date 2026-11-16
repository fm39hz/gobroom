# TUI operation inventory and target task mapping

This matrix maps source-audited operations to the physical-first target. The
status column distinguishes retained behavior, partial implementation, and
product work still required. A handler or historical accepted test does not
prove that the target workspace or interaction is usable. See
[TUI_UX.md](TUI_UX.md) for the target contract and
[the source UI audit](reviews/2026-11-16-source-ui-task-mapping.md) for the
9router evidence and current gobroom gaps.
The [canonical spec](superpowers/specs/2026-11-16-physical-first-management.md)
owns lifecycle invariants; the [implementation plan](superpowers/plans/2026-11-16-physical-first-management.md)
owns delivery order and executable acceptance gates.

## Operation-to-task matrix

| Source operation / current status | Target task and user outcome | Required conversion or note |
|---|---|---|
| Compact daemon/endpoint overview; endpoint currently occupies dashboard | **Status** root; endpoint details via contextual **Endpoint & Access** | Keep status compact; access administration does not become a root frame. |
| Provider list, setup forms, connection/account actions; partially implemented across separate contexts | **Providers** root with account table, setup, activation, tests, task results | Accounts are nested under Provider; do not preserve a global Connections CRUD root. |
| Provider/account enablement; handler exists, source audit notes optimistic/partial result handling | Provider/account explicit `b` action | Show per-account outcomes; inherited disable must preserve local account/source preferences. |
| Auth/OAuth/device/callback and account import; provider-specific flows exist in part | Provider account setup task | Daemon owns session, callback, credential commit, and activation; form navigation must not own the session. |
| Batch connectivity test; source has grouped tests, gobroom coverage partial | Provider/account test task | Explicit target, progress, cancellation where supported, per-account result; no continuous polling implied. |
| `/models` discovery/import; handlers and historical tests exist, but implementation does not own full automatic lifecycle | Explicit Provider/account **Discover/Reconcile** task | `R` fetches upstream evidence and automatically assigns Physical identities/sources. No per-ID import approval or grouping step. |
| Catalog/custom upstream ID entry; current custom route actions are partial | Exceptional Provider/account action | Custom ID enters the same automatic reconciliation pipeline; preserve exact upstream ID. |
| Discovered root/tab and grouping suggestion; current UI has these concepts | No root task; evidence is shown inside Provider reconcile results and Physical source views | Remove routine raw-catalog curation and manual grouping suggestions from the target. Retain source evidence and unresolved state. |
| Physical list/source editor; handlers and historical workflow tests exist | **Physical** root, wide source table, effective settings, metadata | Make the real source table the main work area; use action-scoped picker only for adding. Keep missing/unavailable sources visible. |
| Physical grouping, split, merge, fidelity controls; partial/currently user-mediated | Physical identity/source management | Reconciliation owns ordinary catalog-to-Physical assignment. Any exceptional identity correction is explicit and persists. Do not imply a routine grouping form. |
| Combo list/editor, ordered members and policy; handlers and historical tests exist | **Combos** root with ordered member table, policy and exposure | Member picker opens only on `a`; `J/K` reorders draft. Discovery never changes Combo membership/order/policy/exposure. |
| Model exposure; model handlers exist | Staged model edit via `p`, saved with `Ctrl+S` | Exposure is a model property, not a separate published-model catalog. |
| Request log, usage summary/detail, translator trace; useful handlers exist | **Requests** root plus contextual Usage and diagnostic log/trace views | Preserve request drilldown and distinguish request history from translator/debug output. |
| Quota/account limits, refresh, reset/credit/history; source controls exist, gobroom UI coverage partial | Provider/account quota task, reachable in context or palette | Retain account context, limits, reset provenance and history. Explicit provider quota refresh is a network task, distinct from local `r`. |
| Pricing/rate overrides; source route exists outside primary navigation | Physical/source or accounting task | Keep explicit overrides and accounting meaning without a permanent Pricing root. |
| Account proxy/network assignment and proxy pools; partial | Network task scoped to Provider/account or palette | Keep profile/pool operations and honest partial-failure results; do not conflate network with model identity. |
| Incoming endpoint keys, allowlists, listener and remote access; source controls exist, target coverage partial | Contextual **Endpoint & Access** task | Distinguish client keys from upstream credentials. Preserve key lifecycle and model/Combo allowlists where supported. Viewing a screen must not create secrets or trigger network setup. |
| System settings, backup/import, lifecycle, logging, local preferences; source features vary | **System** task via palette/context | Preserve useful configuration and operations without a permanent root frame. Keep local TUI preferences separate from daemon state. |
| Transform bindings/catalog, token-saver and optional service diagnostics; partial/optional | Contextual **Transforms** under System or selected scope | Keep typed configuration and diagnostics where installed; no always-visible root panel. |
| Media-provider operation workspaces, IDE tools, tunnel installers, MITM/DNS | Optional module/deployment contexts or out of core scope | Do not use these as required root navigation or as evidence for the core provider/Physical/Combo model. |

## Target key/action distinctions

| Action | Meaning | Network or mutation |
|---|---|---|
| `:` | Open command palette, including contextual/System tasks | No action until a command is selected |
| `?` / `v` | Show focused-context actions / open optional inspector | Read only |
| `r` | Refresh the current local view/data | Local read only; no provider call or probe |
| `R` | Explicit upstream Discover/Reconcile for selected provider/account | Network task; catalog evidence is reconciled automatically to Physical |
| `e` | Edit metadata for focused object | Opens staged form |
| `a` | Add source/account-context item or Combo member, according to focused task | Opens scoped candidate picker; no permanent picker pane |
| `b` | Explicit provider/account activation action | Mutation with visible outcome |
| `p` | Edit model exposure | Staged in model draft |
| `J` / `K` | Change explicit source/member order | Draft-only until save |
| `Ctrl+S` | Save the active model draft | Persists staged metadata, order, membership, and exposure together |
| `Esc` | Return/back | Dirty draft asks before discard |

Focused context and form mode govern bindings. Forms own typed text; letters in
credentials, IDs, and search terms cannot invoke workspace actions. Navigation,
selection, and opening a workspace never initiate upstream calls.

## Lifecycle invariants

- Provider/account disable changes inherited eligibility without destroying
  source preferences; re-enable restores the prior preferences.
- Provider deletion removes its accounts and owned source memberships atomically
  while preserving other providers' sources.
- A Physical identity referenced by a manual Combo remains visible as
  unavailable if no source remains; no implicit Combo rewrite or reorder occurs.
- Reconciliation preserves exact upstream IDs and evidence certainty, updates
  Physical source assignments automatically, and never changes Combo state.
- A local refresh, a provider test, a quota refresh, and Discover/Reconcile are
  separate operations with distinct visible targets and effects.

## Historical coverage and gaps

Historical acceptance tests remain valid evidence for the exact older workflow
they exercised. In particular, tests that set up accounts, preview/import
catalog IDs, manually create Physical/Combo models, expose a Combo, or verify
`/v1/models` do not define the new target interaction and must not be used to
restore old tabs or routine user-mediated catalog curation as requirements.

The source audit identifies the principal implementation gaps: root navigation
still centers Discovered and model layers; the main area does not consistently
present the task table as its work surface; the Combo editor keeps candidates
permanently visible; key meanings are overloaded; and discovery does not yet
own the complete automatic catalog-to-Physical lifecycle. The operation matrix
above is a target mapping, not a claim these gaps have been implemented.
