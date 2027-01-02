# TUI interaction and physical-first management

Status: target interaction contract. This document describes the intended
physical-first TUI, not a claim that every interaction is implemented today.
For current implementation coverage and the disposition of earlier controls,
see [TUI operations](TUI_OPERATIONS.md). Source-control mapping is recorded in
the [UI task audit](reviews/2026-11-16-source-ui-task-mapping.md).
The [canonical spec](superpowers/specs/2026-11-16-physical-first-management.md)
owns lifecycle, automatic membership and acceptance semantics.

## Management model

The TUI is organized around the work users do: manage provider accounts,
reconcile their upstream inventories into Physical models, compose explicit
role Combos, and understand requests. Provider catalogs are evidence feeding
that work; they are not a user-curated root catalog.

```text
Providers + accounts
  └─ explicit Discover/Reconcile
       └─ upstream catalog and source evidence → Physical identities/sources
                                                └─ manually ordered Combo members
Requests ← effective Physical/Combo routing and constraints
```

- **Provider/account** is an upstream integration and one credentialed or
  otherwise configured account. Provider activation affects its accounts;
  account and source preferences remain independently meaningful.
- **Physical** is a stable model identity with zero or more account-bound
  upstream sources. The daemon assigns catalog entries to Physical identities
  as part of reconciliation. Users can inspect and manage Physical models and
  their source evidence without curating raw catalog rows.
- **Combo** is a manually authored, ordered role/use-case model made from
  Physical models and, where supported, other Combos. Discovery never adds,
  removes, or reorders Combo members.
- **Exposure** is staged model metadata/action state, not a separate catalog.
- **Request** is the evidence view for what was selected, attempted, constrained,
  and returned, including the relevant account/source and policy context.

There is no root Discovered screen and no global Connections CRUD layer.
Account management belongs to its Provider. Endpoint/access, Network, System,
and Transforms remain available as contextual tasks or through the command
palette; they do not consume permanent root frames.

## Root workspaces and layout

The left rail is compact and the main area is wide. The main area always owns
the selected workspace's useful work surface, not a generic detail dump.

```text
┌─ Workspaces ───────┐ ┌─ Main work area ─────────────────────────────────┐
│ Status             │ │ Providers: account table / reconcile task         │
│ Providers          │ │ Physical: source table / effective settings       │
│ Physical           │ │ Combos: ordered members / policy / exposure       │
│ Combos             │ │ Requests: request evidence / attempts / causes    │
└────────────────────┘ └──────────────────────────────────────────────────┘
```

The five root workspaces are **Status** (compact daemon state), **Providers**,
**Physical**, **Combos**, and **Requests**. Status stays compact and does not
compete with the active task. Optional inspectors supplement the main work
area. A Combo member picker appears only while adding members; it does not
permanently split the ordered member table.

Selecting an item in the left rail previews the corresponding real workspace
rows in the main area. `Enter` focuses or drills into the selected work;
`Esc` returns to the parent workspace/context. The Providers block opens on the
provider list; `Enter` on a provider replaces that list with the provider's own
connections, and `Esc` brings the providers back. Provider work opens its account
table and task results; Physical work opens the source table; Combo work opens
the ordered member table; Requests opens request evidence. Empty and loading
states explain the next available action.

## Navigation and editing grammar

Bindings are focus-aware and visible in contextual help/footer text.

| Key | Target behavior |
|---|---|
| `Tab` / `Shift+Tab` | Move focus between left rail and main work area |
| `h` / `l`, `1..5` | Choose root blocks only while navigation is focused |
| `j` / `k` | Move rows in the focused list |
| `[` / `]` | Move between named subviews inside the same workspace |
| `Space` | Toggle stable multiselection in a supported list |
| `Enter` | Focus or drill into the selected row/task |
| `Esc` | Return one context; for dirty drafts, ask before discarding |
| `/` | Search/filter the focused view |
| `?` | Show actions and bindings for the focused context |
| `:` | Open the command palette, including System tasks |
| `v` | Open an optional inspector for the focused item |
| `J` / `K`, `PgDn` / `PgUp`, `Ctrl+D` / `Ctrl+U` | While a left block has the focus: scroll the main area; the left cursor stays |
| `,` / `.` | Previous / next page of the focused left block |
| Mouse wheel / click | Scroll the pane under the pointer without moving focus / focus that pane and row |
| `J` / `K` (main area) | Change explicit source/member order in an editable ordered table |

A `[ ]` box is drawn only in lists whose rows `Space` can mark: models, model
members and candidates, an account's routes, and the multi-choice pickers. Other
lists show a cursor only, bright in the focused pane and plain elsewhere. Mouse
reporting is on, so the terminal's own text selection needs `Shift` + drag.
Borders, colors and text styles are declared once, in `internal/tui/style.go`.

### What a detail screen says

A detail screen answers a question; it does not list the fields of a record.
Every one is built with `report` in `internal/tui/report.go`:

1. The first line is the verdict: answered by whom, usable or not, and why not.
2. Then the facts that led to it, as label and value. A value nobody reported is
   left out instead of shown as "unknown", "none" or zero.
3. Identifiers come last and muted, for use with the CLI and the log.

Usage has one row per client request. Its attempts share an invocation and are
listed in order, each failed one with its normalized cause. Compatibility is
mentioned only when a provider did not get the request as it was written; `d`
opens the complete stored record. List rows carry only what tells them apart.
The last page of a list is filled up from the page before.

Selection remains attached to stable row identities across filtering and
refresh. Filtering changes visibility only. `J/K` changes persisted order only
inside a draft and the new order is committed with that draft. Text fields and
forms own their input: while editing, ordinary text and navigation characters
are not interpreted as workspace shortcuts.

`r` performs a local read refresh. It does not contact providers, probe health,
or reconcile inventory. `R` explicitly starts upstream Discover/Reconcile in
the relevant Provider/account context and presents progress, results, and
errors as a task. Network calls are never hidden behind selection, navigation,
opening a screen, or local refresh.

## Provider and account tasks

Providers presents one list of provider definitions and their accounts. Select
a provider to work with its account table, connection status, priority, setup,
and task results. Credential setup uses typed forms and masks secret input.
OAuth/device/callback flows are daemon-owned tasks that can be inspected,
resumed, or canceled where supported; leaving a form does not transfer session
ownership to the TUI.

`a` starts the account setup/add task from its provider context. `e` edits
metadata for the focused provider/account; the action help names the exact
target before a mutation is applied.

Provider activation is an explicit action and its result reports per-account
outcomes. Disabling a provider changes inherited eligibility without erasing
account/source preferences. Deleting a provider removes its owned accounts and
source memberships atomically; it preserves other providers' sources. Physical
identities referenced by Combos remain explicitly unavailable when they have
no source; deletion or disable never silently rewrites Combo membership/order.

### Discover and reconcile

`R` is the explicit upstream Discover/Reconcile action for the selected provider
or account. The task fetches available catalog evidence, automatically resolves
upstream entries to Physical identities, and reports created, updated,
unavailable, conflicted, and failed outcomes. Exact upstream IDs are preserved
for dispatch. Unresolved or unavailable sources remain visible with an explicit
state; the user is not asked to approve each returned ID or create a Physical
group for every catalog row.

Catalog evidence may be incomplete. Results distinguish a complete snapshot
from positive-only evidence; an unknown entitlement is not reported as absent.
Reconciliation does not alter Combo membership, order, policy, or exposure.
Correcting an exceptional identity is an explicit resolver/Physical action and
the correction persists across later reconciliations.

An upstream ID omitted by `/models` may be entered through an exceptional
provider/account action. It enters the same automatic reconciliation pipeline;
it is not a separate raw-route management workflow. No routine per-ID import
picker or manual grouping-suggestion step is part of onboarding.

`R` also downloads the public leaderboards that order the Physical list. The
daemon does the work and keeps them fresh afterwards, so closing the TUI stops
nothing.

### Order of the Physical list

`s` opens one popup with two tabs that do not depend on each other:

| Tab | Chooses |
|---|---|
| Task | what the models are for: code, writing, vision and so on |
| Cost | which ones may appear (free, in a plan, paid, unknown price, unusable), a price limit, and whether the cheapest come first |

The list beside the popup follows every change. `Enter` keeps the choice, also
for the next start; `Esc` undoes it. It is stored per user in
`gobroom/tui.json` under the user configuration directory.

The tab title names the order, such as `Physical ↓Code` or `Physical ↓Cost`.
Each row starts with its score out of 100, `★` for a pinned model or `–` for an
unrated one, followed by the cost: `free`, `in plan`, a price such as `$1.4/4.4`
(USD per million input/output tokens) or `price unknown`. The frame counts the
models left out. `*` pins or releases a model. `v` shows every leaderboard behind
the score, the scores for other tasks and the cost of every route with its
reason. Combo candidates use the same order. The rules are in
[PHYSICAL_MODELS](PHYSICAL_MODELS.md).

### Live data

The daemon announces what changed and the TUI reads only that, and only when it
is on screen. Requests, health, quota, logs and models therefore update without
a key. An update keeps the cursor, the filter and the status line. When the
daemon goes away the rows stay and the TUI reconnects by itself.

## Physical workspace

Physical is a first-class root workspace. Its main table shows model identity,
source/account rows, availability, relevant capability or pricing context, and
exposure state. Selecting a Physical opens its ordered source table and
effective controls in the main area. Source IDs remain exact upstream values;
display names never rewrite dispatch identifiers.

Users can inspect source evidence, edit Physical metadata, and explicitly add
or remove eligible sources where that action is supported. `a` adds a source
from a candidate picker opened for that action. The picker is scoped to the
current task and is not a permanent pane. Missing sources and references are
shown as unavailable instead of being silently dropped. Physical changes are
staged in a model draft; `Ctrl+S` saves and a dirty `Esc` asks whether to discard.

`e` edits metadata for the focused object. `p` stages exposure edits in the
model draft. `b` is the explicit activation action in provider/account
contexts; it is not an implicit consequence of editing a model. Reconcile does
not create, reorder, or repair Combo membership on the user's behalf.

## Combo workspace

Combos are named manual role configurations. The main work area shows the
ordered member table, policy, and exposure state together. The member table
uses the available width. `a` opens a candidate picker only when adding a
member; candidates are canonical Physical/Combo identities, with source names
available as search context. `Space` selects supported rows, `J/K` changes
member order, and `e` edits Combo metadata. Policy, membership, ordering, and
exposure edits are a draft committed by `Ctrl+S`; dirty `Esc` prompts before
discard. Reconciliation leaves all Combo fields untouched.

The candidate picker is filtered to eligible identities. Filtering and
selection do not alter member order. Missing references remain visible and
require an explicit user action to remove. Strategy options and member-edge
properties remain distinct typed fields; editing one preserves the others.
The focused context explains its available policy and weight actions.

## Requests and operational workspaces

Requests makes the actual request path inspectable: request/model identity,
selected Physical and source/account, attempts, effective ordering, policy or
capability constraints, errors, and response/accounting details when retained.
Logs distinguish request history from translator/debug output. Local refresh
does not trigger probes. Explicit tests and provider quota operations identify
their target and show progress/results; billable or stateful probes are labeled
before dispatch where applicable.

Usage and quota remain useful tasks reachable from Requests, Providers, or the
command palette. Preserve date/provider filters, sorting, grouping, request
drilldown, quota/reset provenance, account context, and history where
implemented. Pricing overrides remain explicit accounting controls associated
with the relevant Physical/source or accounting context.

Network profiles/pools and account assignment remain typed daemon tasks,
reachable from the selected account or palette. Endpoint and access tasks
distinguish upstream credentials from incoming client keys and preserve
allowlists, listener/auth state, and remote-access controls where implemented.
Transforms remain optional typed configuration under System or selected scope;
they are not a permanent root panel. System includes daemon configuration,
backup/lifecycle, logging, and local TUI preferences as supported.

## Current behavior versus target

The existing implementation has provider, connection, Discovered, Physical,
and Combo navigation concepts, model forms, task handlers, and historical
acceptance coverage. Those facts do not establish that the new task-oriented
interaction is implemented or usable. In particular, the current root tabs,
per-model catalog import/grouping flow, permanently split candidate editor,
and key semantics are not this target contract. Read
[TUI_OPERATIONS.md](TUI_OPERATIONS.md) for the operation-by-operation status
and historical test boundaries.

Historical accepted tests remain evidence for the behavior they tested at the
time, such as setup, discovery/import, Physical/Combo editing, exposure, or
request serving. They are historical evidence, not normative requirements to
retain old tabs, user-mediated catalog curation, or old keybindings.
