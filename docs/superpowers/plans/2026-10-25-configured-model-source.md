# Configured model source implementation plan

> **For agentic workers:** Main owns registry/output refs/shared HTTP/discovery and all Go/gofmt/build/test/vet/install/commits. Parser, schema, public fixture workers have disjoint files. Tests-only then main RED before implementation; one final fresh review.

**Goal:** Configure heterogeneous HTTP model catalogs/native extraction without per-provider Go parsers or kernel edits.
**Architecture:** Existing model-source factory, typed JSON Pointer options, declared data refs/dependency closure, existing private model-data pipeline.
**Tech Stack:** Existing Go JSON/SQLite/JSON Schema plus go-openapi/jsonpointer v1.0.2; no selector implementation maintained locally.
**Spec:** `docs/superpowers/specs/2026-10-25-configured-model-source-design.md`

## Global Constraints

- No provider-name kernel branches, implicit inference discovery, codec cache or legacy declaration bypass.
- Private observations remain scoped; preserve numbers and bound response/models/data.
- Main-only Go, temporary fake upstreams/accounts, no live provider calls.

## Review Focus

1. Partial/missing completeness cannot revoke omitted account evidence.
2. Private full-row extraction cannot become default display metadata or error text.
3. Exact data refs/schema/module dependency pins must be declared, not hidden in raw options.
4. Paths, IDs, duplicate records, numbers and oversized bodies fail consistently and without partial writes.
5. Shared HTTP preserves credential guards, cancellation and body cleanup; signed catalogs are not falsely claimed.

## Task 1: Primitive and declaration contract

- [x] Parser worker tests first: typed options/NewHTTPJSONModelSource, DecodeSnapshot and List/Test interfaces; main RED then library-based implementation.
- [x] Schema worker tests first: closed options schema, static execution-data allowance and bounds; main RED then implementation.
- [x] Main adds declared ModelDataRefs cloning/validation/dependency closure, configured ref checks and discovery output fences; no compatibility bypass.
- [x] Shared bounded HTTP helper and registry/factory/public SDK wiring; focused root/full tests and commit verified checkpoint.

## Task 2: Public adoption and evidence

- [x] Public worker replaces bespoke source in native module proof, updates data declarations in all affected fixtures, proves manifest layouts without changing kernel.
- [x] Source-backed Qoder-shaped whole-record decoder test, not live/signed-fetch claim.
- [x] Final review and bounded reproduced fix pass, full regression/vet/conformance/race3.
- [x] make install-all and dedicated installed CLI source/model/probe acceptance; verify real status/config hash read-only.
- [x] Correct stale gate wording and update whole-product/acceptance docs with exact limits; commit.

Evidence: source `5473f86`, independent test-only timer fix `4dd6fee`; full
regression/vet/conformance green; focused race3 provider7.359s/public57.499s;
installedCLI97.614s. Actual daemon healthy524, bundle9valid, config unchanged.
See [acceptance](../../CONFIGURED_MODEL_SOURCE_ACCEPTANCE.md) for boundaries.
This closes the selected declarative primitive implementation, not every
provider-specific signer/auth/catalog mechanism or whole-product objective.
