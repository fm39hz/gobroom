# Physical source split implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development or superpowers:executing-plans. User-authorized Luna workers own disjoint files; only the coordinator compiles/tests.

**Goal:** Review and atomically split a proper subset of Physical sources into a new Physical without changing Combo membership.

**Architecture:** Read-only preview builds a typed, editable commit draft. SQLite owns one fenced transaction for both Physical records. CLI/TUI consume the same daemon methods; routing has no split-specific logic.

**Tech stack:** Existing Go, SQLite/sql transactions, JSON binding, Cobra and Bubble Tea/Bubbles. No new dependency.

**Spec:** UC-22 in `docs/USE_CASES.md`, Physical management in `docs/TUI_UX.md` and identity/fidelity in `docs/PHYSICAL_MODELS.md`; concrete contract below.

## Contract and decisions

- `physical_models.split_preview`: `{source,targetName,canonicalName?,routeIds:[...]}` -> draft `{source,expectedSourceRevision,target}`. `target` is a complete typed Physical model, not a second graph representation.
- `physical_models.split`: accepts that draft -> `{source:<remaining Physical>,target:<created Physical>}`.
- A split selects at least one source and leaves at least one behind. Unknown/duplicate route IDs, same names and any existing destination Physical/Combo are errors. No implicit merge, deletion, exposure or Combo update.
- Preview clones identity, execution policy, losses, enablement and selected edge metadata. New target defaults hidden. Projection is derived and excluded from the draft's persisted authority.
- Optional canonicalName explicitly changes identity: start a fresh identity with that canonical name, clear intrinsic profile/limits/reasoning, and replace exact/alias claims with reviewed `user_assertion` alias evidence. Keep unknown/compatible/dynamic fidelity conservative and preserve their explicit opt-in policy. This is never independent verification of weights.
- `expectedSourceRevision` is a SHA256 of the complete source configuration including ordered references/evidence, excluding derived projection. No new DB column or portable bundle field. Commit compares it while holding the existing immediate SQLite writer transaction; normal unconditional CRUD remains explicit CRUD, not a claim of global multi-writer CAS.
- Commit rereads the source, validates selected references and validates the complete target through the ordinary Physical upsert logic in the SAME transaction. A failed target write leaves both records unchanged. Preserve remaining source order and all original metadata.
- Reload follows the existing daemon durable-commit/publication boundary. Report publication failure truthfully; never silently retry a completed split. Existing Combo links continue pointing to the old Physical; operators add the new model to roles explicitly.
- No user configuration is changed during acceptance: temporary DB/socket/upstream only. No importer, legacy compatibility or provider-name branch.

## Tasks

- [ ] Store: add typed preview/draft/result, stable config fingerprint, shared transactional Physical read/upsert helpers and fenced atomic split. Prove proper subset/order/metadata/Combo preservation, stale config, duplicate/unknown sources, destination collision and rollback.
- [ ] Daemon: strict typed IPC dispatch for preview/commit, read-only preview, existing reload path and safe failures; test through real IPC/HTTP projections.
- [ ] CLI: `physical-models split-preview --source NAME --target NAME [--canonical-name NAME] --route-id ID...`; `physical-models split --file DRAFT.json`. Strict JSON binding, no CSV/string parsing. Preview output can be edited then submitted directly.
- [ ] TUI: select Physical member rows, `s` opens target/canonical input then preview. Review the normal Physical workspace draft; Ctrl-S sends the fenced split, Esc discards. Preserve original workspace and reject stale/detached responses. Never mutate membership before commit or auto-expose the target.
- [ ] Coordinator: observe relevant REDs, run focused/full/vet/race and external-module regression; review, commit, announce `make install-all` restart and run the installed CLI against a temporary daemon. Record whole-product progress and remaining UC-22 catalog review work.

## Review focus

- A hidden selected row must not turn into a different source after filtering.
- Reclassification must not inherit unsupported identity/capability assertions.
- Existing destination or stale source must not cause half of a move to persist.
- A reply after navigation must not replace another workspace or erase a draft.
- Combo references, exposure, fidelity/evidence and remaining order must remain explicit.
