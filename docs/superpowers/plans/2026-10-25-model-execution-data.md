# Model execution data implementation plan

> **For agentic workers:** Main coordinates disjoint workers; main-only Go/gofmt/build/tests/vet/install/commits. Tests first then workers hold for main RED; one final whole-feature review.

**Goal:** Schema-bound private per-account discovery data reaches executable codecs and survives restart without kernel provider branches.
**Architecture:** Existing frozen extension catalog validates values; existing catalog import transaction persists owner-scoped records; loader and kernel deep-copy the immutable route view.
**Tech Stack:** Existing Go JSON, JSON Schema library, database/sql+SQLite; no new dependency.
**Spec:** `docs/superpowers/specs/2026-10-25-model-execution-data-design.md`

## Global Constraints

- Exact refs, <=8 refs/model, <=64KiB/value, <=256KiB/model; <=2048 entries/8MiB catalog.
- Private values never enter ordinary control/export; no codec cache/auth/capability escape hatch.
- Preserve complete/incomplete and selected-import semantics, account/principal/endpoint fences.
- No legacy compatibility paths; no production live inference or credential mutation.

## Review Focus

1. Account replacement, endpoint changes and stale in-flight imports cannot reuse another owner's values.
2. Empty/partial/complete observations and selection must not erase or keep the wrong data.
3. Payloads cannot leak via JSON/explain/bundle/errors or shared module-mutated buffers.
4. Restart/missing modules/schema changes must fail closed before dispatch.
5. Bounds cover encoded bytes, aggregate catalog, duplicate refs and invalid JSON.

## Task 1: Registered values and scoped storage

- [x] Registry worker tests first: `ModelExecutionValue`, `OwnModelExecutionValues`, `Snapshot.ValidateModelExecutionValues`, descriptor-only registration validation and exact schema/size checks; main observes RED.
- [x] Store worker tests first: `CatalogImportInput.ModelExecutionData map[string][]extensions.ModelExecutionValue`, private `RouteRecord.ExecutionData`, scoped replacement/absence/reopen; main observes RED.
- [x] Implement workers in disjoint extensions/pkg provider vs store files; main owns discovery/loader/kernel.
- [x] Main adds ModelDescriptor field, validates before transactional import, loads/revalidates private values, hashes model generation and deep-clones at snapshot/request boundaries.
- [x] Root/module regression, vet, focused race; commit verified contract/flow checkpoint.

## Task 2: Independent public vertical and installed acceptance

- [x] Public module discovery for two accounts/native values; public import/model graph/JSON serving/restart.
- [x] Mutation, ownership/scope replacement and privacy regressions; dedicated installed CLI gate.
- [x] Fresh whole-feature review and one bounded reproduced fix pass, full tests/race.
- [x] make install-all + CLI acceptance on temporary hosts, read-only real status/config hash.
- [x] Update product/audit/roadmap with exact coverage and remaining obligations; commit.

Evidence: `6fd5294` then `cd6a61d`; full regression/vet after fixes; focused
race3 (store49.816s/public18.488s), installedCLI27.837s. Review reproduced and
fixed same-ref manifest scope and encoded array framing. See
[acceptance](../../MODEL_EXECUTION_DATA_ACCEPTANCE.md) for boundaries.
Next integration: inference/operation probes currently synthesize routes without
the validated context. No expiring-state, live-provider or full M15 claim.
