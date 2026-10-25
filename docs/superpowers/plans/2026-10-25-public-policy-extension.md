# Public policy extension implementation plan

> **For agentic workers:** Main owns SDK and all Go/gofmt/build/tests/vet/install/commits. Strategy and feature proof workers own distinct external test files; tests-only then main RED before implementation. One final fresh review.

**Goal:** External modules can implement configured routing strategies and namespaced capabilities through ordinary public workflows.
**Architecture:** Alias existing contracts; prove existing catalog/scheduler/evaluator integration using public modules, not a new runtime branch.
**Tech Stack:** Existing Go/schema/HTTP/SQLite; no new dependency.
**Spec:** `docs/superpowers/specs/2026-10-25-public-policy-extension-design.md`

## Global Constraints

- No internal imports from independent module, reflective type construction or duplicated public types.
- No new kernel categories/provider branches/storage columns/frontend-specific workflow.
- Main-only Go; fake upstreams/accounts, installed CLI gate after install-all.

## Review Focus

1. SDK exports must preserve exact method identities/options/failure enums.
2. Public configuration/restart must drive actual selection, not only catalog presence.
3. A strategy cannot override host accepted-effect/replay policy.
4. New evaluator requirements must exclude unsupported/unknown evidence before dispatch.
5. Invalid versions/schema/options must fail without replacing healthy serving state.

## Task 1: SDK and independent proofs

- [x] Workers add tests first; main observes missing-public-contract/helper RED.
- [x] Main exports existing strategy types/constants/ref and feature append helper.
- [x] Workers implement disjoint strategy/feature fixtures; main executes all Go.
- [x] Actual routing, strict config/atomic rejection, state isolation and restart proofs.
- [x] Full root/module tests/vet/conformance/race; verified checkpoint `6aa705b`.

## Task 2: Installed acceptance and closure audit

- [x] Fresh review and bounded proof-coverage fixes; complete tests/race.
- [x] Install-all and dedicated CLI policy/evaluator gate on temporary hosts; real status/hash read-only. Installed-boundary failure reproduced/fixed at `c9df461`; final race/count3 gate passed 54.517s, real control=serving=526 and config unchanged.
- [x] Requirement-level architecture audit distinguishes met C4/SG2 and other finite clauses from provider/product breadth; acceptance/audit/roadmap updated without universal claim.

Results: [acceptance](../../PUBLIC_POLICY_EXTENSION_ACCEPTANCE.md),
[remaining named composition](../../M15_CLOSURE_AUDIT_2026-10-25.md#concrete-remaining-composition-guarded-provider-follow-up-io).
