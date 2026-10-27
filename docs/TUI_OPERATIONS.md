# TUI operation inventory and ownership

This is the normalized outcome of the 9router-family source review and the
[main-workspace design](superpowers/specs/2026-10-27-main-workspaces-design.md).
Rows marked deferred are required product work, not advertised TUI controls.

## Delivered management slice

| Context | Main collection | Direct operations |
|---|---|---|
| Provider | Own connections | n/c create, e edit focused account, t test account, N network assignment, b enable/disable |
| Connection | Models with positive/explicit account evidence | i preview/import, m custom ID, T exact-account probe, f Physical grouping, D/O setup/cancel, N network, b enable/disable, E metadata |
| Discovered | Account availability | Enter account drilldown, T probe selected account for this exact upstream ID, f Physical grouping, v evidence |
| Physical | Ordered sources + discovered candidates | Space select/add, d detach, J/K reorder, f fidelity, Ctrl-S save, E metadata, p exposure |
| Combo | Ordered members + canonical Physical/Combo candidates | Space select/add, d detach, J/K reorder, +/- weighted edge, Ctrl-S save, E metadata, p exposure |
| Read-oriented leaf | Bounded details | v/Esc, usage d detail policy, transform descriptor n binding, binding e/E metadata |

Main actions address the main owner or focused row, never an implicit sidebar
selection. Enter drills into a child rather than opening metadata by default.
The sidebar still offers explicit creation/edit shortcuts; those are not the
main workspace's action source. Provider prefixes filter candidates through
their sources without creating duplicate Physical rows.

Draft membership/order/weights/fidelity are independent from list filtering and
multiselection. Missing references remain visible and explicitly removable;
they cannot silently disappear on save. Save errors retain drafts. Refresh of
a changed dirty owner creates a conflict; discard/reload is required. This
frontend conflict check is not a claim of backend multi-writer compare-and-swap.

The parent stack preserves cursor/filter/draft while drilling. Dirty exit asks
before discarding. Late command replies cannot replace another context/form.
Navigation fences stale authorization auto-open authority without cancelling
the daemon-owned session. Network pickers pin the account and parent context.

## Separate meanings, separate actions

- Search changes visibility; membership edits change the model graph; policy
  determines which underlying routes may execute. A `free` search is no budget
  guarantee and a prefix search does not pin upstream execution.
- Connection test, exact account/model probe and exposed-model E2E are distinct.
  Upstream calls are explicit and can consume real usage; local refresh does not
  healthcheck providers. Requested token limits are not guaranteed billing caps.
- Configured, enabled, exposed, observed healthy and currently eligible are
  different states. Exposure stays a property, not another publication catalog.
- Sidebar sorting is not source/member execution order. A filtered reorder
  changes the selected edge's actual position in the full ordered draft.

## Deferred operations

| Area | Remaining operations |
|---|---|
| Account fleet | Bulk activation/test/network assignment with per-item receipts; explicit priority editor |
| Inventory | Whole-catalog added/removed/unknown review; richer disabled/unavailable-account curation |
| Physical | Interactive capability/limit comparison, provenance overrides, whole-catalog split/merge |
| Runtime | Integrated attempt timeline, effective-order explanation and navigation, scope-aware recovery actions |
| Deployment | Full network-profile CRUD/options editor, config diff/apply workspace, client-key ACL backend/UI |
| Integration | Additional live harness/tool/reasoning/vision/OAuth acceptance |

Reference evidence is source-grounded: 9router provider/Combo management,
OmniRoute web Combo/account/key controls, VansRouter batch/ACL/log controls,
and CLIProxyAPI management APIs. OmniRoute TUI footer labels alone do not prove
working actions. IDE/MITM/DNS/tunnel installers and marketplaces remain outside
this product slice.
