# OpenCode Free / Codex cohort

Execution started 2026-11-05. This document distinguishes source precedent,
deterministic tests, installed behavior and actual upstream evidence. It does
not declare either integration usable before its live acceptance gates pass.

Plan: [eight-task implementation](superpowers/plans/2026-11-05-opencode-free-codex.md).
User approved the current checkout and ordered OpenCode Free before Codex.
G4f and OpenCode Go remain outside this cohort; existing configuration stays.

## Source-to-contract baseline

Local reference: 9router `1fe586bb`, inspected 2026-11-05. The source describes
upstream observations, not a promise that those requirements remain unchanged.

| Behavior | Reference | Gobroom owner / acceptance |
|---|---|---|
| Chat protocol and IR events | existing `internal/adapter/openai` | thin public codec constructors; `TestPublicStandardCodecsComposeWithoutInternalImports` |
| Forced upstream SSE, JSON clients | `open-sse/executors/opencode.js` | provider wrapper selects stream; existing decoders/renderers own aggregation |
| Descending timestamp session IDs, stable conversation identity | same executor, session manager | module-owned bounded state, account/source scope; parallel and restart tests |
| OpenCode v2 headers and `/inference/v1` paths | same executor | typed provider profile; no routing-kernel provider switch |
| Required cipher list | `open-sse/services/opencodeTlsClient.js` | managed TLS transport; real local ClientHello/proxy/cancel tests |
| Required `read`/`shell` tools and `<env>` prompt marker | `open-sse/utils/opencodeFingerprint.js` | explicit wire-profile consent; preserve caller content/schema; reject unmapped synthetic output, never execute locally |
| Reasoning echo and aliases | `utils/reasoningContentInjector.js`, stream helpers | explicit typed compatibility mappings; do not silently fabricate prior thinking |
| Free inventory | registry plus `src/app/api/providers/suggested-models/filters.js` | positive discovery evidence and custom assignments; no fabricated entitlement |
| Codex OAuth/PKCE/refresh | CLIProxyAPI `internal/auth/codex/`; 9router refresh helpers | existing action coordinator, module envelope and CAS refresh; independent login by default |
| Codex account headers and cache/session identity | both Codex executors | credential `RequestHeaders` / `AuthContext`; no global current account/session |
| Errors inside HTTP 200 SSE | both Codex executors | bounded precommit evidence; no replay after public output |
| Tool/input/schema/prompt rewrites | both Codex request helpers | review each mapping, preserve instructions or reject declared losses; no blanket copying |

CLIProxyAPI's `internal` Codex packages are implementation references, not a
public library that can be imported into this module. OAuth2, singleflight,
network/session ownership and streaming rendering already exist in Gobroom.
Any substantial copied code must retain its source notice in the relevant file
and third-party notices. No provider credentials belong in test fixtures.

## Dependency decision

The plan's release-page candidate was tls-client v1.16.0. A fresh Go module
proxy query on 2026-11-05 resolves **v1.18.0**, released 2026-10-28, Go 1.27.
The module tag and downloaded source were inspected; its license is BSD-3-Clause.
uTLS resolves v1.8.2. Use one maintained full client, subject to transport and
resource acceptance, rather than owning HTTP/2 and CONNECT implementations.
Its forked HTTP types require a typed bridge, not serialized header rewriting.

## Evidence ledger

- Initial sandbox baseline could not write the existing Go build cache;
  verification was rerun with approval for ordinary Go cache/local sockets.
- Public-codec RED: constructors absent, compile failed at the two missing
  names. GREEN: `go test ./pkg/provider -run TestPublicStandardCodecs -count=1`.
- The raw codec emits a relative operation path; the composed endpoint owns
  URL resolution. The public-consumer test asserts that boundary, not a second
  base-URL resolver.
- Historical 9router usage has three OpenCode successes on 2026-11-05 and
  older Codex Luna success. These are not new Gobroom live results.

## Remaining gates

### OpenCode session and capability boundary

The required wire profile is explicit through the named
`opencode.required-wire-profile` model-path grant, approved by the user on
2026-11-05. Original prompt messages/tool schemas are not replaced. Reserved
`read`/`shell` collisions fail rather than adopting another schema. Synthetic
tool responses, including fragmented names, are blocked before tool events
escape; a bounded tool segment is held until terminal validation.

Session affinity is source/account/model/conversation scoped and bounded at
1024 entries with a two-hour idle lifetime. Anonymous requests without a
conversation hint get independent session IDs, never a shared public bucket.
The cache is intentionally ephemeral: restart renews the upstream cache/session
ID. Clients must supply the complete conversation/tool history; response-ID-only
continuation is not claimed for this Chat lane. The stock fixture verifies stable
identity before restart and continuation with the full transcript after restart,
without pretending the provider cache survived. Live continuation remains a gate.

Per-model tools, reasoning and input modalities come from the native catalog;
definition capabilities describe the module's upper bound, not per-model proof.
Absent facts stay unknown. Native context/output limits survive import/readback.
On 2026-11-05 the live catalog advertised GLM Flash context 200000/output 32000;
no static larger limit from a reference project is substituted.

- [ ] Owned fingerprint transport, streaming/proxy/privacy/resource tests.
- [ ] OpenCode module and explicit required-wire behavior.
- [ ] Installed CLI and actual bundled TUI workflows.
- [ ] Source-isolated OpenCode live text/tools/reasoning/multi-turn.
- [ ] Codex independent authorization and refresh lifecycle.
- [ ] Codex HTTP Responses module and error/fidelity behavior.
- [ ] Source-isolated Codex live text/tools/reasoning/multi-turn.
- [ ] Combined fallback/reload/control responsiveness and resource comparison.

Current status: implementation in progress; no cohort live pass claimed.
