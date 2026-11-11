# OpenCode Free / Codex cohort

## Image-format admission checkpoint — 2026-11-11

Installed source `07ac01e`, binary SHA256
`c82eb36800ba348eae778e572540ba2c9df1ae46f563ccd605b59385762f656e`,
adds the versioned image-input feature contract described in
[Physical models](PHYSICAL_MODELS.md#image-mime-admission). A finite source MIME
allowlist now participates in admission before dispatch. Unknown remote image
formats cannot satisfy a finite list; no URL fetch, filename guess or base64
decode is used to infer them. Empty source format lists add no format-specific
restriction beyond native image support.

The ordinary operation compiler derives MIME requirements, and host-owned
provenance lets preparation replace old derived facts after transforms without
dropping explicit caller/module intent. Vision detection uses typed image parts;
plain text and tool descriptions containing data-URL examples stay text. Custom
operation modules reuse the public typed compiler/ref/constraints contract.

Observed REDs cover endpoint PNG/JPEG mismatch, stale derived requirements,
loss of explicit intent, quoted-text false positives, and the old installed
binary accepting PNG through a JPEG-only source. The corrected source passes
full root tests/vet, focused race/count3 and the external-module suite.
`TestIndependentImageFormatAdmission` also proves an ordered Combo skips a
JPEG-only source and dispatches only its PNG source, and an unknown remote URL
is never fetched. `TestInstalledDaemonImageFormatAdmission` runs the same
assertions against an actual installed daemon process with a declarative
manifest, SQLite, public HTTP and the installed CLI. Both that gate and
`TestInstalledCLIImageFormatAdmission` passed after `make install-all`.
Receipts use the `nov11-image-*`, `nov11-independent-image-*` and
`nov11-installed-image-*` files in the local ignored cohort workspace.

The user service remained healthy at control=serving=579, zero persistence
failures/drops and 32 goroutines at the read-only check. No live provider inference or user model/config
mutation was performed for this work. These source/installed fixture gates do
not close live provider, signature/history, other media or soak acceptance.

## Earlier quota integration checkpoint — 2026-11-11

At source checkpoint `b48decf`, fenced quota-group mutations are implemented across the CLI
and TUI, and the stock fake-upstream constraint workflow passes. Verification
receipts under
`.superpowers/sdd/2026-11-05-opencode-reference-provider/nov11-*.log` record
`go test ./...`, focused race, `go vet ./...`, the external-module suite,
`make install-all`, and installed CLI workflow/refusal checks as passing.
The installed default TUI also passed a keyboard smoke: connection → network
picker → quota groups → create draft, entering `alpha`, cancel, back and quit.
No draft was saved. After exit, the independent daemon remained `ok` with
control=serving=575 and no persistence failures/drops. This is a navigation and
cancel smoke; fixture tests and the installed CLI separately cover mutations.

The installed `b48decf` binary passed five process-resource repetitions
(`nov11-resource.log`): four local workloads per repetition, 3s/case at 100req/s,
6,000 semantically valid responses and zero invalid bodies. Median idle/sample
peak/immediate-after RSS was 33.73/38.33/37.61MiB; held-stream IPC median was
0.653ms. See [measurement limits](PROCESS_PERFORMANCE_ACCEPTANCE.md).

One actual live OpenCode call returned HTTP 503 `no_route` in 0.486590s. Its
recorded interpretation is `scopeKnown=false`, `resetAuthority=local`,
`localRetryAt=2026-11-12T07:00:00.572066065+07:00`, `nextAction=wait`.
Cause and scope are unknown: this does not establish a live success, an IP or
account quota, or an authoritative upstream reset. The run stopped immediately;
there was no identity rotation, retry or state clear.

Shared quota ownership/persistence and typed frozen execution diagnostics are
committed in the Task 4/5A series. The management continuation now uses shared
typed group DTOs across daemon, CLI and TUI: explicit config revision (including
zero), expected ownership generation, strict mutation validation and existing
network-config CAS. Unprivileged HTTP management cannot mutate it; host-local
group bindings are omitted from portable bundles. Same-owner re-admission
restores accepted durable evidence rather than forgetting it until restart.

The contextual network workspace supports group search/create/edit/delete,
safe connection selection, all-member prefill, cancel, stale-save conflicts,
and back/reopen reply fencing. Text entry does not consume printable shortcut
letters; Tab selects fields/members, Space toggles members and Ctrl-S saves.
Revisions survive JSON binding above the floating-point exact integer range.

`TestStockOpenCodeConstraintWorkflow` uses stock modules with local fake
upstream and three single-source roles. It exercises configured `/models`
exposure, JSON/SSE, actual measured quota headers, admitted sibling suppression,
unrelated source success, restart and unquantified free refusal without numeric
quota fabrication. A connection preference header is NOT treated as a source
pin: isolation is expressed by the model graph itself.

Coordinator verification: full root tests, focused race, vet and separate-module
suite passed. Small-model workers edited disjoint scopes and did not compile;
the coordinator integrated and ran every Go gate. Focused review found no
blocking functional issue. Installed CLI/actual PTY and the short process run
have their own receipts above. Cross-protocol live tooling, reasoning/media,
independent Codex login and broader resource acceptance remain open; no M15
closure or drop-in parity is claimed.

### Conversation and fallback continuation

`TestStockOpenCodeComboConversationToolsAndReasoning` exercises the stock
daemon through configured discovery, Physical and public Combo routes. The
fake upstream observes the caller's unchanged tool schema and reasoning effort;
public SSE carries reasoning and fragmented tool arguments. A second request
preserves caller tool-result correlation and history with the same scoped
provider session. Each response requires a finish reason and exactly one
terminal marker. This proves the local two-turn contract, not a live harness,
reasoning signature round trip or all supported modalities.

`TestReferenceProviderFallbackCommitBoundary` uses fresh daemon state per case.
A measured precommit rejection skips the admitted exhausted sibling and reaches
an independent connection. Interrupted visible text cannot replay; an accepted
but buffered tool segment fails with `effect=accepted`, `retry=retry_never`
and no sibling/independent dispatch. OpenCode validates fragmented tool names
before publishing the segment, so that latter case is not labelled committed
tool output. `TestStockDaemonCommittedToolDoesNotFallback` supplies the separate
postcommit tool proof: a normal OpenAI-compatible source streams tool identity
and argument fragments through the stock daemon to an Anthropic client, then
ends without a terminal. The client sees the tool data, no successful terminal
is fabricated, and the backup source is never dispatched. This uses semantic
IR/renderer translation rather than the OpenCode tool-buffering profile.

`TestIndependentProviderQuotaSubject` lives in the separate external-module
consumer and imports only the public daemon/provider SDK. An opaque-ticket auth
flow and a distinct `AllowanceSpent` error schema use configured header signals
for the `daily` budget. Explicit group CRUD admits two connections; a measured
response suppresses the uncalled sibling with known shared-group diagnostics,
while an unrelated connection still returns validated assistant output. Removing
the explicit membership releases the uncalled sibling. This is independent
module proof with local fixtures, not a second live provider acceptance.

`TestStockOpenCodeImageCapabilityCells` adds three source-isolated image cases
through a discovered/custom route, Physical and public Combo. A PNG generated
with Go's standard image encoder survives the complete path byte-for-byte in
the data URI when discovery explicitly advertises `image/png`; public SSE must
finish successfully with the expected assistant text. Both unreported image
capability and a custom route explicitly marked `unsupported` reject before
upstream dispatch. The negative cases first prove the text-only route graph is
usable, and the explicit negative profile is checked after storage. Unknown
support is not relabelled unsupported. These are local PNG-input fixtures, not
live vision, output media or every MIME/transport/cross-protocol combination.

The installed `ea05c86` status exposes daemon-owned Go runtime counters on
demand. The actual CLI passed the healthy-status/runtime projection check at
control=serving=578. Five process runs passed with all 6,000 direct/proxy responses
valid, daemon goroutines 32 idle/38 held/34–35 immediately after, and no new
background collector. Source full tests, vet, focused race/count3 and the
external-module suite passed; see [measurement scope](PROCESS_PERFORMANCE_ACCEPTANCE.md).
No additional live OpenCode inference was issued for these fixtures or metrics.

The quota editor follow-up at `8ae6f38` fixes empty membership after toggling
the last connection off and uses the existing Bubbles viewport for large
account lists. Both bugs have observed RED/GREEN regressions. The full TUI
suite passed; `make install-all`, installed CLI CRUD on an isolated database
and a real 80×24 PTY draft/member-scroll/cancel walkthrough passed. The daemon
remained `ok` at control=serving=576 after installation; no draft was saved.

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

- [x] Owned fingerprint transport and local streaming/proxy/privacy tests.
- [x] OpenCode module and explicit required-wire behavior.
- [x] Installed CLI setup/catalog/model/exposure controls.
- [x] Installed bundled TUI search, provider drill-down, help and clean quit.
- [ ] Full TUI authoring/setup acceptance for both providers.
- [ ] Source-isolated OpenCode live text/tools/reasoning/multi-turn.
- [x] Codex authorization/refresh lifecycle with synthetic issuer and host CAS.
- [x] Codex HTTP Responses module with bounded, explicitly scoped fixtures.
- [ ] Actual independent Codex login and account verification.
- [ ] Source-isolated Codex live text/tools/reasoning/multi-turn.
- [ ] Combined fallback/reload/control responsiveness and resource comparison.

## Integrated checkpoint — 2026-11-05

Provider modules are linked at the stock binary's composition root. Shared
codecs, schema identity binding and planned compatibility contracts are public
SDK exports; provider behavior does not branch inside kernel scheduling.
The core fixes needed by the source-backed workflow were generic: semantic-only
decoders may render without raw bypass, the runtime receives their event
contract, and discovery retains typed token limits.

### Deterministic and installed evidence

- Root tests and vet passed after integration; separate-module regression passed
  in 19.344s. Codex/stock-daemon race/count3 passed; OpenCode session race/count10
  passed after moving the session clock read under its mutex.
- Successful CONNECT, exact locally observed ClientHello, trusted certificates,
  pool bounds/ownership, streaming/cancellation and credential privacy have
  local transport fixtures. Public modules compose without internal imports.
- Stock OpenCode E2E creates provider/account/network profile, imports exact
  sources, creates a Physical/role, serves JSON/SSE and repeats after restart.
  Hot reload preserves active-process affinity; a fresh daemon lifetime renews
  upstream session identity while retaining the caller's full history.
- Stock Codex E2E uses a synthetic issuer through the normal coordinator:
  callback login, explicit static model assignment, Physical/role publication,
  Responses JSON/SSE, one HTTP401-triggered token refresh, then a fresh daemon
  restart. This is not an actual OpenAI account acceptance.
- Codex wire options bind version/User-Agent/originator through JSON Schema.
  Caller instructions/tools are retained. Two changes require model-path grants:
  `codex.output-limit-unavailable` (no backend token cap) and
  `codex.system-role-demotion` (system message roles become developer roles).
  Sampling/stop options without a declared mapping remain unsupported. An
  admitted loss never upgrades an unsupported base translation.
- The bounded Codex prelude holds metadata/error-only streams before output;
  once output or unknown native wire data is released, ordinary host commit
  rules apply. Empty completion, errors inside HTTP200 and post-output failure
  have deterministic tests; no transparent post-commit retry is introduced.

### Actual account/provider evidence

| Source | Management | Actual inference |
|---|---|---|
| OpenCode Free | Installed CLI tested a live catalog with 10 free entries and imported exactly GLM Flash, MiMo2.6 Flash and DeepSeek4.1 Flash. Dedicated single-source `e2e-opencode-free` is exposed; existing roles are unchanged. | First GLM attempt reached upstream `FreeUsageLimitError`. The route's runtime cooldown was recorded for 2026-11-06 around 07:00 +07; deadline authority is not independently established here. Public response was HTTP503 `no_route`, while route-explain retained the actual quota cause. Not a live pass. |
| Codex | OAuth and data-plane implementation/fixture gates pass. No real account token was copied from another application. | Independent real login and source-isolated inference are still required. |

The 9router OpenCode proxy pool was read only. Its configured loopback endpoint
refused TCP connections, and strict proxy was false. The new Gobroom profile
was explicitly changed to direct; no implicit transport fallback or proxy URL
disclosure occurred. The original database was never written.

After the failed OpenCode attempt, provider-layer ordering was aligned with the
reference wire sequence offline. No repeated inference, identity rotation or
manual cooldown reset was used to turn a blocked provider into a claimed pass.
The error can also signal upstream wire/client gating, so current account quota
exhaustion is not independently proven by its name alone.

The OpenCode-linked daemon binary measured 22,839,559 bytes versus 17,219,847
bytes before linking; these are on-disk sizes, not idle RSS or latency results.
With Codex linked, the binary measured 22,929,671 bytes. One installed-process
sample while awaiting OAuth reported RSS 38,544 KiB, high-water RSS 58,044 KiB,
13 threads and 0.4% lifetime-average CPU after 101 seconds. This is not a matched
idle baseline, load test, saturation test or comparative performance pass.

Installed checkpoint `e4d5df4`: `make install-all` completed; CLI catalog exposes
both modules; control=serving snapshot 566, status ok, persistence faults zero.
A real Codex provider and pending independent OAuth connection were created
through CLI. Setup is awaiting user interaction; no credential was copied from
9router and no real Codex inference was sent.

The installed PTY verified Providers search for Codex, Enter drill-down into its
connection workspace, keyboard help, closing help and clean `q` exit. The daemon
and CLI-owned pending OAuth flow remained active after the TUI closed. This is
a keyboard/read-only smoke, not full TUI onboarding acceptance.

Whole-cohort resource comparisons, live tools/reasoning/multi-turn/media cells,
full installed TUI authoring acceptance and combined routing fault tests remain
open.

Current status: implementation and local verticals verified, live acceptance
incomplete. Do not mark the eight-task cohort or overall milestones complete.

## Reference-provider follow-up — evidence phase

The [reference-provider plan](superpowers/plans/2026-11-05-opencode-reference-provider.md)
continues the remaining OpenCode vertical and shared-quota proof. Public Console
`v2` source distinguishes anonymous IP request counters, IP trial-token usage,
API-key rate limits and session affinity. That source is not proof that current
hosted inference runs the same pipeline or that a stored retry deadline came
from its daily limiter. Local executor comments about session-sensitive behavior
must not be promoted into an authoritative quota ownership contract.

Remaining work includes preserving refusal/reset provenance, independently
admitted shared-budget subjects, useful public/control explanations, full
keyboard authoring, finite source-isolated live acceptance and matched resource
measurements. No additional live request, configuration change, implementation
or service restart is implied by this documentation update.

Pinned source revisions, production-boundary caveats and synthetic refusal
cases are recorded in [limit evidence](OPENCODE_LIMIT_EVIDENCE.md). The public
`v2` backend is historical (2026-10-10); `dev` (2026-11-06) no longer contains
that `zen/util` directory. Earlier quota descriptions must not be read as a
verified current hosted-inference contract.

### Reference execution checkpoint — 2026-11-06

Tasks 1–2 added pinned historical/current source provenance, synthetic refusal
fixtures, opaque typed quota subjects, explicit private group shape validation
and an immutable host-admitted membership index. That index is a foundation,
not yet shared eligibility or durable shared-budget enforcement; Task 4 owns
that integration. Merely sharing a transport/profile creates no membership.

Task 3 adds the OpenCode module's bounded typed refusal classifier using the
public SDK's wrapper around the existing HTTP/JSON classifier. A free-limit
name alone now retains an unknown-cause route-scoped refusal, not fabricated
zero remaining or confirmed IP ownership. Valid Retry-After remains retry
guidance; unverified body reset fields do not override it. Client restrictions
do not request credential refresh. A shared parser regression rejects integer
overflow before converting retry seconds to time.Duration.

Deterministic checks cover duplicate/malformed/oversized envelopes, conflicting
deadlines, successful envelopes,200 errors, empty/truncated streams and
fragmented placeholder tools. An unrelated external module composes the same
HTTP/JSON classifier with its own envelope and operation scope. The stock
daemon fixture, through the installed CLI, verifies exactly one refusal
dispatch, route-local unknown cause, retained retry guidance and no invented
quota entries. No actual OpenCode inference was sent for this checkpoint.

Full root tests, vet and separate-module suite passed before installation;
provider/public-SDK and stock-daemon fixtures also passed race/count3. These
results do not close Tasks 4–7, full TUI authoring, live acceptance or resources.

Installed production checkpoint `f4aec27`: `make install-all` completed,
daemon status=ok and control/serving=570. The newly installed CLI passed
`TestInstalledCLIOpenCodeRefusal` against an isolated fixture daemon. Existing
user roles were not edited. No new dependency or periodic network worker was
added. This slice received author self-review; no fresh reviewer tool was
available in the session.
