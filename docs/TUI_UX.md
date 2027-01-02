# TUI interaction and physical-first management

Status: the layout, the keys, the popups and the draft rules below are
implemented. The task chapters further down also describe intended behavior;
the last section says what is still missing.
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

There is no global Connections layer: accounts belong to their Provider.
Transforms and the extension catalog are tabs of System, and the network profile
of an account is in the command menu; none of them has a block of its own.

## Blocks and layout

```text
╭─ [1] Providers ───────────╮ ╭─ [0] Main · model-a · ● unsaved draft ──────╮
│ accounts of one provider  │ │ what the selected row is, and its editor    │
╭─ [2] Models ──────────────╮ │                                             │
│ Physical Combos           │ │      ╭─ popup ─────────────────────╮        │
╭─ [3] Requests ────────────╮ │      │ menu, form, picker, question│        │
│ Requests Logs             │ │      ╰───────────────── its keys ──╯        │
╭─ [4] System ──────────────╮ │                                             │
│ Health Quota Daemon …     │ │                                             │
╰───────────────────────────╯ ╰─────────────────────────────────────────────╯
 what happened last
 what can be done here · : menu · ? keys
```

Selecting a row on the left shows it in the main view. `Enter` goes in, `Esc`
goes back. In Providers, `Enter` replaces the list with the accounts of that
provider.

Three rules carry the whole interface:

1. **One key, one meaning.** `internal/tui/actions.go` lists every action once.
   The key handler, the footer, `?` and `:` are all made from that list, and a
   test fails when a key gets a second meaning.
2. **The left acts at once, the main view is a draft.** Everything changed in an
   open model waits for `Ctrl+S`. The frame shows `● unsaved draft`, and leaving
   asks first.
3. **Questions are popups.** Menu, help, forms, pickers and confirmations open
   above the panes, which stay where they are. A form the daemon refuses comes
   back with the reason and everything that was typed.

## Keys

| Key | Meaning |
|---|---|
| `Enter` / `Esc` | Open / back |
| `1`–`4`, `0` | Go to a block / to the main view |
| `h` / `l`, `Tab` | Previous / next block |
| `[` / `]` | Previous / next tab |
| `j` / `k`, `↓` / `↑`, `Ctrl+N` / `Ctrl+P` | Next / previous row, field or line, in every list, popup and form |
| `gg` / `G`, `,` / `.` | First and last row / page |
| `J` / `K`, `PgDn` / `PgUp`, `Ctrl+D` / `Ctrl+U` | Scroll the main view; the left cursor stays |
| `/`, then `n` / `N` | Search, then next / previous match |
| `Space` | Mark a row; add or remove a candidate |
| `a` | Add what this list holds |
| `e` / `E` | Edit the row / the settings of what is open |
| `d` | Delete or remove, always with a question when it is not a draft |
| `c` | Create a model from the marked rows: routes → Physical, models → Combo |
| `p` | Expose or hide a model |
| `b` | Turn an account on or off |
| `s` | Choose which models are shown, by task and cost |
| `*` | Pin a model to the top |
| `v` | Details; the full record of a request |
| `x` | Explain the routes of a model |
| `t` | Test an account, a route or a model |
| `i` | Import models |
| `D` / `O` | Sign in / cancel the sign-in |
| `f`, `+` / `-`, `Ctrl+J` / `Ctrl+K` | In an open model: fidelity, weight, order |
| `A` | All shown rows: add them to a Combo, or mark them in the import list |
| `Ctrl+S` | Save the draft or the form |
| `r` / `R` | Read this view again / update models and leaderboards from outside |
| `z` | Zoom: normal, half, full |
| `:` / `?` / `q` | Command menu / keys / quit |

`:` lists what applies to the selected row and runs it by name. Rare actions are
only there: split a Physical model, network profile, try a model or an
operation, and a custom model ID from the account list. A key that does nothing
here says so in the status line.

### Forms

Every field is one row: its label, then its value in a common column. Only the
active row carries the cursor and the accent color. The line at the bottom
explains that field; a problem is shown above it, and saving goes to the field
that caused it.

| Field | How it changes |
|---|---|
| Text | typing; an example starts with `e.g.` |
| A known set of values | `Tab` / `Shift+Tab` (also `←` / `→`), never typed |
| On or off | `Tab` or `Space` |
| Strategy | `Tab` or `Enter` opens the list |
| Sources, members, accounts | `a` opens a searchable list, `d` removes, `Ctrl+J` / `Ctrl+K` move |

`Ctrl+N` / `Ctrl+P` or the arrows move between the visible fields and the list of
members below them. `Tab` only changes an option: it never moves, so walking
through a form cannot change a value by accident. `More settings` holds
what is rarely needed, such as the definition ID of a provider. Changing the
protocol of a provider also lets its definition follow.

`Ctrl+N` and `Ctrl+P` are the arrow keys everywhere, so they also work where `j`
and `k` are typed as letters. In a search they end the typing, keep the matches
and move among them.

Mouse wheel and click act on the pane under the pointer.

`Space` marks a model, a model's source or member, or an account's route: a `✓`
takes the place of the cursor sign, and the highlight still shows the cursor.
`[ ]` boxes are drawn only in popups made for choosing rows. The cursor is
bright in the focused pane and plain elsewhere. Mouse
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
mentioned only when a provider did not get the request as it was written; `v`
opens the complete stored record. List rows carry only what tells them apart.
The last page of a list is filled up from the page before.

Selection remains attached to stable row identities across filtering and
refresh. Filtering changes visibility only. `Ctrl+J`/`Ctrl+K` change the order only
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
A row shows the name, `★` for a pinned model and the cost: `free`, `in plan`, a
price such as `$1.4/4.4` (USD per million input/output tokens) or
`price unknown`. It adds only what stands out, such as `1/2 routes`, `disabled`
or `exposed`. The score orders the list and is not repeated on the row. The
frame counts the models left out. `*` pins or releases a model. `v` shows every leaderboard behind
the score, the scores for other tasks and the cost of every route with its
reason. Combo candidates use the same order. The rules are in
[PHYSICAL_MODELS](PHYSICAL_MODELS.md).

### Live data

The daemon announces what changed and the TUI reads only that, and only when it
is on screen. Requests, health, quota, logs and models therefore update without
a key. An update keeps the cursor, the filter and the status line. When the
daemon goes away the rows stay and the TUI reconnects by itself.

A sign-in works the same way: the daemon announces each step, and the TUI reads
it then instead of asking every second.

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

`a` opens the whole catalog in a popup above the sources, ready to search.
Other offers of the same model come first. `Space` adds or removes a row,
`Enter` adds the first hit or finishes, and everything goes into the draft.

### Routes without a Physical model

An opened account lists all its routes in the order they need attention: first
those with `no model yet`, then those in use with `→` and the model's name, last
those the account cannot use, with the reason. The line above the list counts
the first and the last group. `c` turns the marked routes into a Physical model
and proposes its name. A route that no account is known to have is shown in
every account of its provider.

## Combo workspace

Combos are named manual role configurations. The main work area shows the
ordered member table, policy, and exposure state together. The member table
uses the available width. `a` opens a candidate picker only when adding a
member; candidates are canonical Physical/Combo identities, with source names
available as search context. `Space` selects supported rows, `Ctrl+J`/`Ctrl+K`
change member order, and `e` edits Combo metadata. Policy, membership, ordering, and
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

## Still missing

- Endpoint access, client keys, backup and daemon settings are CLI only.

[TUI_OPERATIONS.md](TUI_OPERATIONS.md) has the status operation by operation.
