# Actionable main workspaces

Approved basis: the user's source-grounded operation analysis and request to
normalize and implement it. This replaces the inspector-first interaction;
it does not add a second daemon, frontend-owned routing or hidden compatibility.

## Interaction contract

- Sidebar selection previews the selected object's actionable child collection.
- Enter/0 focuses that workspace, not a metadata form. Provider → Connections;
  Connection → assigned/discovered inventory; route → account availability;
  Physical → ordered sources; Combo → ordered members plus candidates.
- The main context owns cursor, filter, multiselection, parent stack and action
  target. Main actions never resolve against the sidebar's selected object.
- h/l changes side blocks only while sidebar-focused; inside a two-column main
  editor it changes columns. j/k moves rows; Space selects rows/candidates.
- Enter drills into the selected child; Esc returns to the parent, then sidebar.
  Metadata is explicit via e/E or a details action, never the default collection.
- Physical/Combo membership edits, order and weights are drafts until Ctrl-S.
  Dirty exit must confirm discard; filtering/navigation never persists an edit.
- Persisted source/member references remain visible when temporarily unresolved;
  unresolved records cannot redirect actions to another object.
- Save validates the exact typed model/strategy/loss/reasoning payload. Failed
  saves retain the draft. Late replies cannot reset another workspace or modal.
- Refresh reconciles against stable object identity. External changes to a dirty
  owner cause a conflict rather than silently overwriting its draft.
- Upstream I/O is always an explicit test/discovery/setup action. Local refresh
  and navigation do not probe providers or manufacture health.

## Source-grounded operation matrix

The reference snapshots are 9router 17c4cc76, OmniRoute 1603c86e and VansRouter
53c4676. 9router's provider page wires connection ordering/testing/bulk/network
actions; its combo page wires membership and strategy editing. OmniRoute web
adds combo test/duplicate and client-key policy controls; its TUI footer is not
evidence that all displayed shortcuts are implemented. VansRouter wires account
batch operations, scoped client keys and richer log operations. None is evidence
that 9router has GoBroom's separate Physical model abstraction.

| Context | Working collection | Core actions |
|---|---|---|
| Provider | Its connections | create/edit account, test, enable/disable, discover |
| Connection | Inventory evidenced for that account | preview/import, custom model, exact probe, auth/network |
| Discovered route | Account availability | inspect evidence, probe exact account, group into Physical |
| Physical | Ordered sources and source candidates | select/add/remove/reorder, fidelity, save, metadata, references |
| Combo | Ordered members and model candidates | select/add/remove/reorder/weight, strategy, save, exposure |
| Runtime | Attempts, health, quota, usage, logs | inspect cause/scope/deadline, navigate to owner, explicit recovery |
| Deployment | listeners/access/config/network/transforms | typed validation/diff/apply and operational controls |

## Delivery boundary

This delivery replaces the main ownership/navigation primitive and implements
the Provider/Connection/Discovered/Physical/Combo management slice using existing
daemon contracts. Runtime trace expansion, advanced bulk operations, client-key
ACL backend and hosting controls remain separately tracked; unsupported actions
must not be advertised as working. No IDE/MITM/tunnel/marketplace work is added.

The daemon remains completely independent of TUI lifetime. Existing Bubbles
lists/filtering and typed IPC/store contracts are reused; no runtime dependency
or new provider branch is necessary.
