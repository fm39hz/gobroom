# Main workspace acceptance

Date: 2026-10-27. Production checkpoint installed: `b508b27`, following
`cc445a7`. Scope and remaining operations are recorded in
[TUI operations](TUI_OPERATIONS.md) and the
[design](superpowers/specs/2026-10-27-main-workspaces-design.md).

## Delivered behavior

- Provider main shows its own Connections; Connection main shows account-scoped
  inventory; Discovered main shows account availability; Physical main owns
  ordered Sources/candidates; Combo main owns ordered Members/candidates.
- Enter/0 focuses the child collection. Enter drills, Esc traverses the parent
  stack, v opens secondary details; e/E explicitly edit child/owner metadata.
- Main cursor/filter/multiselection are independent of sidebar selection.
  Space selects members or toggles candidate membership; d detaches, J/K
  reorders, +/- edits weighted edges, and Ctrl-S commits source/member drafts.
  Dirty exit confirms discard, including quit from a clean child of a dirty
  parent. Rejected saves retain source/member drafts.
- Main-owned test/import/custom-model/Physical-grouping/setup/network and
  account enablement actions use explicit account/route identities. Sidebar
  authorization uses the same explicit-account start/cancel helpers.
- Missing refs stay visible; deleted owners cannot retarget actions. Refresh
  reconciles main dependencies independently of sidebar subscriptions. Changed
  dirty owners conflict rather than replacing the draft. This is not a backend
  multi-writer compare-and-swap guarantee.
- Late imports/probes cannot dismiss a different form. Authorization progress
  can still update after navigation, but cannot revive revoked auto-open input
  authority or cancel another account's session.

The duplicate transient typed source/member editor and its dead picker state
were removed rather than retained as a compatibility path. Existing Bubbles
list/filtering and daemon contracts are reused, with no runtime dependency,
provider-name branch, database schema change or kernel rewrite.

## Executed gates

- Initial TUI baseline passed in 2.209s.
- Catalog/workspace tests first failed for missing implementation, then passed.
- Exact account probe/group/setup/enablement and authorization navigation fence
  regressions were observed RED then GREEN.
- Independent review found five Important event-sequence bugs: child refresh,
  late import application, wrong-account cancellation, late authorization input
  reopening and unsaved parent loss on quit. All five reproduced RED then GREEN
  in `workspace_review_test.go`. Sidebar D/O ownership has an additional RED/GREEN
  regression. The related sticky-quit flag and obsolete detail action text were
  corrected in the same pass.
- Final `make test` passed root and independent modules; root TUI took 2.825s.
  `go vet ./...` passed. Focused TUI/workspace/network/setup `-race -count=3`
  passed in 23.716s. `make test-provider-e2e` passed in 1.026s.
- The deterministic provider workflow uses actual TUI handlers, full temporary
  daemon/IPC/SQLite, explicit source review, public JSON/SSE and restart/repeat.
  It does not claim another live provider or new live harness coverage.

## Installed verification

`make install-all` completed and the installed CLI reported daemon `ok`,
control=serving=548, bundle v10 valid, and no persistence failure/drop counters.
The exposed names remained `e2e-openrouter`, `e2e-orca`, `free`, `middle`.
Installed `resolve --model e2e-orca` selected its existing Orca account/source.

Two PTY interaction checks used the actual installed `gobroom` binary:

1. Opened `e2e-orca`'s Members/Candidates main workspace, added a candidate to a
   local draft, drilled into its Physical workspace and pressed q. The parent
   dirty-draft confirmation appeared. Declined quit, returned to the parent,
   explicitly discarded the draft and exited; the terminal left alternate
   screen normally.
2. Opened Orca Provider main, opened its connection's metadata form, cancelled,
   opened that account's network picker and cancelled, then exited. No Save,
   profile mutation or provider probe was performed.

The selected configuration/credential tables had identical before/after SHA256:
`c319e9de3799b065fb10cd25ee72b31a13fafbb7a8cd5aae7fb9761f981a006a`.
Runtime version/usage tables are intentionally excluded from that fingerprint.
No provider inference was sent, no credentials replaced and no real model graph
change was saved in this delivery. OpenRouter's previously recorded rate-limit
blocker was not retried.

PTY evidence is an interaction smoke check, not comprehensive screenshot-based
visual/accessibility acceptance. Rich runtime traces/recovery, advanced batch
actions, capability split/merge curation and hosted client-key controls remain
explicit follow-up work; this delivery does not close all M2 or M15 obligations.
