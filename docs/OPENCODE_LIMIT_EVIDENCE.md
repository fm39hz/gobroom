# OpenCode limit evidence

Inspected 2026-11-06. This is provenance, not an upstream entitlement contract.
No inference request or original-application DB write collected this evidence.

## Revisions and deployment boundary

- OpenCode `v2`: `4617210822bdbb31e5749751afbfb4584ccedac8`, dated 2026-10-10.
  Source links below are immutable, not moving-branch references.
- OpenCode `dev`: `76ff9a6ab25fca4b8f0f5c43e4ef12bd0c10cc3e`, dated 2026-11-06.
  Its `packages/console/app/src/routes/zen` contains only `index.css` and
  `index.tsx`; the historical `zen/util` backend is not there. The attempted
  `packages/console/app/src/lib/inference-proxy.ts` path returns404. This does
  not establish where every current backend lives. Hosted inference, ingress
  trust and production quota values remain unverified.
- Local reference: `1fe586bb1cf35e1ed0cb2150a8ef7d1db040b21d`.
  Executor/fingerprint comments report experiments, not authoritative quota
  identity. They do not establish that a session owns a budget.

An incomplete recursive GitHub tree download was not used as evidence.
Current-directory claims use successful directory API responses.

## Source-to-contract matrix

All paths below are in the pinned historical Console revision. None prove
the current hosted inference service deploys the same pipeline.

| Source | Visible behavior | Gobroom consequence |
|---|---|---|
| [IP limiter](https://github.com/anomalyco/opencode/blob/4617210822bdbb31e5749751afbfb4584ccedac8/packages/console/app/src/routes/zen/util/ipRateLimiter.ts) | Anonymous network/day request counter, optional model grouping, local header check disabled | Free-error name alone does not identify current subject or quantitative allowance |
| [Key limiter](https://github.com/anomalyco/opencode/blob/4617210822bdbb31e5749751afbfb4584ccedac8/packages/console/app/src/routes/zen/util/keyRateLimiter.ts) | Key/model-minute request counter | Credential rate limit and network quota are distinct constraints |
| [Trial limiter](https://github.com/anomalyco/opencode/blob/4617210822bdbb31e5749751afbfb4584ccedac8/packages/console/app/src/routes/zen/util/trialLimiter.ts) | IP token accumulator includes cache/reasoning; exhaustion removes trial-provider preference | Trial routing is not a measured daily-request balance |
| [Handler](https://github.com/anomalyco/opencode/blob/4617210822bdbb31e5749751afbfb4584ccedac8/packages/console/app/src/routes/zen/util/handler.ts) | IP/key check before auth; session affinity; local rejection and upstream-error response paths differ | Account presence does not prove quota identity; preserve actual response headers |
| [Subscription](https://github.com/anomalyco/opencode/blob/4617210822bdbb31e5749751afbfb4584ccedac8/packages/console/core/src/subscription.ts) / [models](https://github.com/anomalyco/opencode/blob/4617210822bdbb31e5749751afbfb4584ccedac8/packages/console/core/src/model.ts) | Limits and model overrides are runtime resource data | No hardcoded production daily allowance |

The historical handler reads a network identity header; production ingress
sanitization was not verified. This is not grounds to trust caller-supplied
network identity or implement spoofing.

## Retained actual Gobroom attempt

The earlier source-isolated GLM attempt reached `FreeUsageLimitError`; the
public result was503 `no_route`. Runtime readback reported `quota_exhausted`,
error-body evidence and a local deadline around 2026-11-06 07:00 +07. The
existing receipt is in [cohort acceptance](OPENCODE_CODEX_ACCEPTANCE.md).

No original Retry-After header is present in that retained receipt. Reset
authority cannot be reconstructed from the local deadline. Do not relabel the
attempt as confirmed network exhaustion or a live integration pass.

## Deterministic cases

`providers/opencodefree/testdata/limits/cases.json` contains synthetic inputs,
not copied private responses. Tests generate oversized inputs, not large blobs.

| Case | Required assertion |
|---|---|
| free-refusal | Reported refusal, no invented remaining/reset/shared subject |
| free-refusal-retry | Retry guidance separate from measured quota |
| generic-rate | No inferred provider-specific daily budget |
| client-restriction | No credential recovery or identity-change authority |
| accepted-error | HTTP200 error is not successful inference |
| malformed | No extraction from invalid JSON or guessed substring |
| conflicting-reset | Retry guidance does not establish budget ownership |
| oversized (generated) | Bounded parsing and no retained attacker body/message |

No substantial upstream code is copied by these fixtures. Fingerprint
experiments are not reimplemented by this evidence task.
