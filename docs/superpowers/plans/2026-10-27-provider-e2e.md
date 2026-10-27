# Provider E2E and actionable TUI implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans; use test-driven-development for behavior changes.

**Goal:** Keep a small real-provider cohort usable end to end while completing core contracts, with an actionable TUI rather than a read-only frontend.

**Architecture:** Reuse the existing daemon/IPC, Bubble Tea forms, model import review, Physical source editor and Combo editor. OpenRouter and Orca are the initial cohort. The user explicitly deferred JustDoWork because it currently has no models. Do not add provider-name branches to the kernel or bypass management APIs with database writes.

**Tech stack:** Existing Go, Bubble Tea/Bubbles, SQLite, HTTP adapters and testing tools; no new runtime dependency required.

**Spec:** Approved conversation: setup connection → discover/custom models → Physical → role Combo → selected `/v1/models` → JSON/SSE and real client consumption; TUI must perform management actions.

## Global constraints

- Preserve existing credentials and unrelated models. Never print secrets or full private configuration.
- No pre-release legacy/compatibility layer or importer.
- Existing master checkout and user changes are preserved; no destructive worktree operations.
- Main agent alone runs Go/gofmt/build/install/commits. Workers have disjoint source scopes.
- Live inference is bounded, sequential and low-token; do not provoke quota exhaustion or automatically repeat billable failures.
- Fixtures prove deterministic contracts; live runs prove only the provider/model/case actually exercised.

## Review focus

- Provider deletion must atomically remove cascading network assignments without deleting private profile inventory.
- Committed bundle network authority must publish even if its frontend request is cancelled.
- Proxy transport errors must not expose private endpoint configuration.
- TUI imports, candidate selection, reorder, save and exposure must mutate through normal controls and reach actual inference.
- Real-provider failures and unavailable model IDs must remain visible rather than silently switching providers or weakening acceptance.

## Task 1: Deploy blockers

- [ ] Add regression tests for provider deletion cleanup, post-commit cancellation publication, and safe network failures; observe RED.
- [ ] Fix using transactional storage and prevalidated network publication; observe GREEN and focused race tests.
- [ ] Commit verified fixes separately.

## Task 2: Actionable TUI journey

**Files:** `internal/tui/app_test.go`, focused new TUI tests and production files only when a concrete interaction gap is reproduced.

- [ ] Extend onboarding acceptance to consume the exposed role through JSON and SSE, checking actual upstream model/key selection.
- [ ] Exercise keyboard/form actions, member/source filtering, save/cancel and role exposure; no test-only management shortcuts for the user actions being asserted.
- [ ] Reproduce and fix concrete usability gaps with RED/GREEN; retain vi navigation and explicit mutation semantics.
- [ ] Add a rerunnable acceptance target using existing tooling.

## Task 3: Installed and live cohort

**Interfaces:** Existing CLI controls, daemon Unix IPC and public HTTP API; no new routing primitive.

- [ ] Run root/module tests, vet, conformance and focused race; independent review before deployment.
- [ ] Run `make install-all` and installed CLI acceptance for affected features.
- [ ] Test selected connection discovery; choose currently returned upstream IDs or explicit known custom IDs.
- [ ] Configure bounded test Physical/role models through public management controls, preserving existing configuration; verify `/v1/models`, JSON and SSE per viable provider.
- [ ] Inspect usage/logs and report exact upstream failure categories without secret payloads.
- [ ] Record dated acceptance evidence, TUI gaps and remaining tools/harness/restart acceptance honestly. Do not claim whole architecture closure.
