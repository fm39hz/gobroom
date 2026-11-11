# Physical source split

Installed source: `baf92ba`, 2026-11-11. This is the bounded UC-22 split/review
workflow, not completion of whole-catalog grouping or provider equivalence.

The daemon exposes a read-only `physical_models.split_preview` and an atomic
`physical_models.split`. Preview returns the exact typed commit draft:
`source`, `expectedSourceRevision`, and a complete `target` Physical model.
The source revision hashes persisted configuration and ordered edge metadata;
derived projection is excluded. Commit rereads and checks that source while
holding SQLite's existing immediate writer transaction. It validates both
updates through shared Physical upsert logic and commits them together.

Only a nonempty proper subset can move. Duplicate/foreign routes, existing
Physical/Combo destinations and stale source configuration fail without half
of the split persisting. Remaining source order, metadata, exposure and Combo
references survive. The new target defaults hidden; role membership is never
rewritten. A different canonical name clears inherited intrinsic claims and
turns exact/alias assertions into explicit reviewed user assertions. The same
canonical name preserves metadata. Unknown/compatible/dynamic fidelity is not
promoted to exact.

CLI flow, verified against current command registration:

```sh
gobroom physical-models split-preview --source SOURCE --target NEW \
  --route-id ROUTE_ID > draft.json
# Review/edit the complete target configuration in draft.json.
gobroom physical-models split --file draft.json
```

`--canonical-name` is optional, `--route-id` is repeatable and `--file -` reads
stdin. Strict JSON binding rejects malformed/unknown fields and preserves large
integer policy options through IPC.

TUI: focus a clean Physical members pane, select sources, press `s`, enter the
new name/optional canonical identity, and review the new workspace. Selection
survives filtering by exact source ID; the review shows the complete proposed
subset. Membership, source fidelity, metadata and exposure edits stay local
until Ctrl-S. Esc discards. Background refresh does not treat the uncommitted
destination as deleted. Replies cannot replace a detached workspace.

Verified evidence:

- Store tests cover configuration/order/evidence/Combo preservation,
  reclassification, same-identity metadata retention, invalid selections,
  collisions, rollback and stale drafts. Two concurrent writers of the same
  source snapshot produce exactly one success and one stale conflict.
- `TestPhysicalSplitControlPreservesGraphAndRejectsStaleDraft` covers real
  IPC/storage/reload and `/v1/models`; the new hidden target never appears there.
- `TestPhysicalSplitKeyboardUsesRealDaemonContract` exercises key events,
  preview/cancel/save, real daemon IPC and refreshed source/role configuration.
- TUI regressions cover filter selection, exact numeric binding, detached
  replies and three observed staging REDs: metadata bypass, early exposure
  commit and refresh invalidating an unsaved destination.
- Full root tests/vet, focused race/count3 and the separate-module suite pass.
  `make install-all` completed; `TestInstalledCLIPhysicalSourceSplit` passed
  with the actual CLI against a temporary daemon/SQLite/HTTP fixture.

The user daemon remained healthy at control=serving=580, with zero persistence
failures/drops and 32 goroutines at the read-only check. No provider inference or
user graph split was performed. Receipts are local ignored `nov11-*split*`
logs under `.superpowers/sdd/2026-11-05-opencode-reference-provider/`.

This is a fenced split operation, not global CAS for all model CRUD or hosted
multi-writer sync. Existing explicit unconditional upsert remains unconditional.
Whole-catalog batch review, stronger identity evidence, broader profile
comparison and live harness acceptance remain separate work.
