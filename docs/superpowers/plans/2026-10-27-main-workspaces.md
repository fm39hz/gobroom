# Main workspaces implementation plan

> **For agentic workers:** Use superpowers:executing-plans and test-driven-development. Main alone runs Go/gofmt/build/install/commits.

**Goal:** Make the main pane a context-owned management workspace rather than an inspector with forwarded shortcuts.

**Architecture:** Typed owner identity, scoped catalog projection, Bubbles lists,
parent stack and staged model edits reuse existing daemon mutations. UI replies
are owner-fenced. Sidebar and main selections remain independent.

**Spec:** `docs/superpowers/specs/2026-10-27-main-workspaces-design.md`

## Global constraints

- Preserve user credentials, existing model graph and master checkout.
- No legacy behavior shims, importer, new provider-name branches or runtime deps.
- Upstream calls are explicit; no background provider probes.
- Worker write scope: workspace_catalog.go and workspace_catalog_test.go only.
- Source/member mutations preserve strategy/options, identity, capabilities,
  limits, reasoning, loss policy, exposure, enablement and fidelity evidence.

## Review focus

- Main selection differs from sidebar: mutations must affect the main row/owner.
- Missing/deleted references: show unavailable, never silently remove or retarget.
- Dirty drafts and external refresh: preserve unsaved data and report conflicts.
- Late mutation replies: do not dismiss another context/form or clear its draft.
- Narrow terminal, filtered ordering, empty collections and nested navigation.

## Task 1: Typed collections

- [ ] Add projection tests for account isolation, saved order and missing refs; RED.
- [ ] Implement buildWorkspaceCatalog using existing typed view builders; GREEN.

## Task 2: Main ownership and model drafts

- [ ] Test Enter/0 opens main collection, j/k/Space affect main only, drill/back,
  filter, staged add/remove/order/weight, save/cancel and owner-safe replies; RED.
- [ ] Implement workspace state, rendering, context keys and typed save payloads.
- [ ] Replace legacy focusInspector naming and main-to-sidebar forwarding.
- [ ] Update old interaction tests to the new contract, without compatibility shims.

## Task 3: Provider and connection actions

- [ ] Test scoped connection edit/test/discovery, creation and availability drilldown.
- [ ] Bind existing forms/setup/network actions to explicit main context identity.
- [ ] Ensure empty/unsupported contexts have honest actions and safe refresh.

## Task 4: Acceptance and delivery

- [ ] Full root/module tests and vet, focused race, independent review/fix pass.
- [ ] Commit checkpoints, make install-all and installed CLI verification.
- [ ] Exercise installed TUI with actual configured providers without saving
  unrequested graph/credential changes or retrying blocked OpenRouter inference.
- [ ] Record delivered boundaries and update product/UX status honestly.
