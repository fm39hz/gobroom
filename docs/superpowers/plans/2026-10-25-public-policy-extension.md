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

- [ ] Workers add tests first; main observes missing-public-contract/helper RED.
- [ ] Main exports existing strategy types/constants/ref and feature append helper.
- [ ] Workers implement disjoint strategy/feature fixtures; main executes all Go.
- [ ] Actual routing, strict config/atomic rejection, state isolation and restart proofs.
- [ ] Full root/module tests/vet/conformance/race; commit verified checkpoint.

## Task 2: Installed acceptance and closure audit

- [ ] Fresh review and bounded reproduced fixes; complete tests/race.
- [ ] Install-all and dedicated CLI policy/evaluator gate on temporary hosts; real status/hash read-only.
- [ ] Requirement-level architecture audit distinguishes met C4/SG2 and other finite clauses from provider/product breadth; update docs/commit without unsupported universal claim.
