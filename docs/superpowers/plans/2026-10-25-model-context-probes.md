# Model-context probe integration plan

> **For agentic workers:** Main owns production integration and all Go/gofmt/build/test/vet/install/commits. Chat and non-chat workers own disjoint fixture files. Tests first, hold for main RED, then implement fixtures. One final fresh review.

**Goal:** Both connection probe families consume the same private native-model context as normal serving.
**Architecture:** Indexed account observation lookup independent of inventory, shared frozen-catalog binder, owned route values before Prepare. Existing credentials/artifact/probe execution remains authoritative.
**Tech Stack:** Existing Go JSON, SQLite and extension catalog; no new dependency.
**Spec:** `docs/superpowers/specs/2026-10-25-model-context-probes-design.md`

## Global Constraints

- No automatic discovery, another account, cache, new provider kernel branch or legacy path.
- Exact scope/schema, private/owned data; no probe state/accounting writes.
- Entitlements-only observations work without model inventory or public graph.
- Main-only Go; fake hosts/credentials; install-all then installed CLI acceptance.

## Review Focus

1. Lookup must use the selected account/principal/model/endpoint and current effective definition.
2. No model inventory or routability requirement may hide otherwise valid observations.
3. Invalid/stale data and errors must not dispatch or leak private values.
4. Mutation/cancellation must not change stored/shared observations or leak resources.
5. Existing artifact/accepted-effect/accounting behavior must remain unchanged.

## Task 1: Shared resolver and lookup

- [x] Main adds failing binding/lookup ownership and inventory-independent tests; observes RED.
- [x] Add private observation DTO and shared catalog resolver; reuse in Loader.
- [x] Indexed scoped lookup in Store; attach owned context in both probe functions before Prepare.
- [x] Focused root tests/full regression; commit verified checkpoint.

## Task 2: Public proof and installed acceptance

- [x] Chat/non-chat workers tests first; main RED then fixture implementation, no worker Go.
- [x] Public same-model accounts, entitlements-only, no implicit discovery/accounting writes, privacy and stale-owner cases.
- [x] Final review, reproduced bounded fixes, full root/module tests/vet/race3.
- [x] Dedicated installed CLI gate after make install-all; read-only actual status/config fingerprint.
- [x] Update acceptance/whole-product docs, commit; retain remaining architecture/product obligations.

Source `dd8e9f3`; after reproduced review fixes, full regression/vet passed;
focused race3 store53.171s/public23.711s; installed CLI49.725s. Actual daemon
healthy control=serving523, bundle v9 valid, existing config fingerprint unchanged.
See [acceptance](../../MODEL_CONTEXT_PROBE_ACCEPTANCE.md). The named consumer
gap is closed; a broader M15/use-case audit remains before whole-goal completion.
