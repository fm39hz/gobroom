# OpenCode Free and Codex Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make OpenCode Free and Codex usable through the installed daemon, CLI/TUI and public model endpoint, with source-isolated live evidence rather than manifest-only support.

**Architecture:** Implement statically linked provider modules using the public provider API, existing IR, codecs, authorization drivers, networking ownership and passive feedback. Manifests bind exact versioned primitives; the daemon composition root includes modules once. Provider names, session algorithms and wire quirks never enter kernel scheduling, storage or frontend dispatch.

**Tech Stack:** Existing Go 1.27, Bubble Tea/Bubbles, SQLite, `golang.org/x/oauth2` and `golang.org/x/sync`. Evaluate `github.com/bogdanfinn/tls-client` v1.16.0 for OpenCode transport; compare uTLS v1.8.2 only if the adapter/resource gate rejects it. These are inspected release candidates, not dependencies already added or proven to work upstream.

**Spec:** Existing [vision](../../VISION.md), [Physical models](../../PHYSICAL_MODELS.md), [passive routing](../../PASSIVE_HEALTH_ROUTING.md), [provider acceptance](../../PROVIDER_E2E_ACCEPTANCE.md), and the scope/design decisions below. This is a proposed execution plan for user review, not a claim that the integrations exist.

## Global Constraints

- Priority: finish a usable OpenCode Free vertical before Codex; do not wait for complete provider breadth or M15 closure.
- G4f and OpenCode Go are excluded from this cohort. Do not delete or change existing user configuration merely because they are excluded.
- No importer. The 9router DB is read-only; no token refresh, model tests, migrations or cleanup against it.
- Planning changes documentation only. Live calls, login, install/restart and graph mutations below belong to subsequent authorized execution, not this planning turn.
- Daemon owns credential/session/network state. CLI and bundled TUI use ordinary IPC actions; no TUI-owned refresh workers or required browser process in steady state.
- Reuse typed contracts and JSON/schema bindings. No substring rewriting of serialized requests, comma-delimited configuration, provider switches in the kernel, duplicate OAuth engine or duplicate SSE renderer.
- Every real attempt uses ordinary health/quota/usage accounting. No periodic health checks or quota polling enabled by this work.
- No pre-release compatibility shims for an obsolete contract. If a genuine generic gap appears, pin it with an independent provider fixture and make one clean contract change.
- No tokens, auth codes, cookies, account IDs, session headers, prompt bodies or private proxy URLs in fixtures, receipts, normal logs or portable bundles.
- Preserve attribution/notices for copied substantial code. Check the exact source file and dependency license before reuse; local reference repositories currently carry MIT notices.

## Proposed Design and Scope

### Approach and tradeoffs

Use native Go modules plus data manifests. A 9router/Node sidecar would retain the runtime/resource problem and split ownership. Manifest-only generic Chat is insufficient for OpenCode TLS/session behavior and Codex account/Responses semantics. Do not embed CLIProxyAPI as a second proxy: its relevant Codex packages live under `internal` and depend on its configuration/runtime. Borrow bounded implementation details and fixtures with attribution, not its whole control plane.

These are engineering recommendations, not additional decisions already approved by the user. A material change in runtime, credential ownership, prompt semantics or dependency footprint must be surfaced before implementation continues.

```text
CLI / TUI --IPC--> daemon-owned setup, model graph and runtime
client --HTTP--> ingress -> IR -> Physical / role Combo
                                |
                 +--------------+--------------+
                 |                             |
          OpenCode Free module           Codex module
          session + wire profile         OAuth + account binding
          existing Chat codecs           existing Responses codecs
          owned TLS transport            managed HTTP transport
                 |                             |
          /inference/v1/...              Codex Responses backend
                 +-------------> IR events -> client renderer
```

### Source-backed baseline, not a frozen upstream promise

Observed on 2026-11-05: local 9router `1fe586bb` (v0.5.112); Gobroom `ccbcdcf`. Recheck reference HEADs before implementation and record material changes.

- OpenCode Free has three successful stored calls on 2026-11-05: `glm-5.3-flash-free`, `mimo-v2.6-flash-free`, `deepseek-v4.1-flash-free`. Start with GLM, then the other two; success is not guaranteed by historical records.
- The configured nine OpenCode route IDs also include older aliases. Discover current inventory where possible; retain explicitly assigned custom IDs without inventing entitlement. Do not silently rename MiMo 2.5 to 2.6.
- Codex has historical success for `gpt-5.6-luna`; configured candidates also include Sol/Terra and GPT 6 Luna with an extended-context variant. Start with Luna, verify access to others, and keep context variants explicit rather than assigning fabricated limits.
- Current role graph is not yet migrated. Existing `free` and `middle` are limited test configurations, not complete copies of the user's roles.

### Shared versus provider-owned behavior

| Concern | Reuse | Provider-specific implementation |
|---|---|---|
| HTTP and cancellation | credential leases, managed client selection, bounded bodies, owned pools | OpenCode TLS profile bridge only |
| Protocol | existing Chat/Responses request codecs, IR and client renderers | typed profile wrappers, stream error inspection and native quirks |
| Authorization | existing code/device action coordinator, PKCE, secure credential persistence and CAS refresh | Codex token envelope, account/session headers and issuer parameters |
| Models | configured/static model sources, custom assignment, discovery evidence | provider catalog layout/filter rules and verified native IDs |
| Sessions | request/session contracts and provider session persistence | OpenCode session encoding; Codex stable cache/account scope |
| Health | classifier registry, operation runtime, quota/reset evidence | supported error patterns/header bindings; unknown stays unknown |

Provider modules depend on `pkg/provider`, not `internal/kernel` or `internal/adapter`. Existing public contracts include `RuntimeModule`, `RequestCodec`, `ResponseDecoder`, `CredentialState`, runtime-only credential headers/context, authorization drivers, `ResolveHTTPClient`, `ManagedRoundTripper` and `ProxyConfigurer`. Standard codec constructors are currently internal: expose thin constructors once rather than copying their implementations.

### Explicit boundaries

- OpenCode must match verified protocol requirements, not assume a generic Chrome profile matches the cipher list used by 9router. Do not fall back silently to standard Go TLS when the required profile cannot be applied.
- Preserve user/harness prompts. Required upstream tool fingerprints may not silently replace caller tool schemas, leak synthetic calls, fabricate tool results or trigger local execution. A requirement that cannot be reconciled faithfully is a reported compatibility blocker, not a hidden rewrite.
- Codex OAuth state is a module-owned typed envelope containing tokens, expiry and account metadata. Resolve emits the existing runtime-only credential context/headers; do not add Codex fields to generic database rows.
- Default Codex setup is an independent login through ordinary authorization actions. Never run simultaneous refresh-token owners by casually copying the active 9router credential. A manual one-time transfer is a separate user-approved operation with an explicit owner handoff.
- A 200 SSE body can contain an error or no usable output. Inspect bounded provider evidence before public commit; once public bytes are emitted, no transparent restart/fallback that duplicates text or tools.
- Exact source tests disable sibling fallback. Cross-provider fallback is tested separately, not used to make either provider's acceptance pass.
- First delivery is text/tools/reasoning over OpenAI Chat and Responses ingress where faithfully supported. Image input is an explicit matrix cell; unsupported fetching/projection must fail clearly. WebSocket transport, hosted web search, image generation and provider compact endpoints are not prerequisites for this cohort.

## Review Focus

1. Parallel requests/reload must not cross-bind sessions, accounts, proxy choices or rotated credentials (Tasks 2, 3, 5, 6).
2. Injected tools, long/colliding tool IDs and multi-turn reasoning may not silently corrupt the caller conversation (Tasks 3, 6).
3. 200/error SSE, truncated streams and disconnects may not be reported as successful inference or replay after commit (Tasks 3, 6, 8).
4. Proxy/profile changes, redirects and teardown must retain authority, secret privacy and active-stream safety (Tasks 2, 5, 8).
5. TUI cancellation, restart and fallback may not hide the actual account/source used or lose accepted state (Tasks 4, 7, 8).

## Execution Rules and Installed Gate

Each implementation task follows RED test -> minimal implementation -> focused GREEN -> review -> commit. The test names below are proposed acceptance contracts, not existing passing tests.

After every completed implementation task, run `make install-all`, then exercise the installed CLI against the relevant feature, as requested by the user. Resolve the installed path with `go env GOBIN` or `go env GOPATH`; do not assume shell PATH selects the rebuilt binary. Use an isolated DB/socket/listener for mutation tests. For incomplete live support, use a process-level fixture and label it as fixture evidence.

Record installed CLI/daemon build identity, exact commands, config scope, result and remaining limitations. Installation may restart the user's service; check active streams and announce the restart. Final validation additionally requires actual live calls. No `make install-all` is needed for a docs-only task.

## Task 1: Pin source behavior, dependencies and public codec reuse

**Files:** Create `docs/OPENCODE_CODEX_ACCEPTANCE.md`, `pkg/provider/codecs.go`, `pkg/provider/codecs_test.go`; update `docs/CLIPROXYAPI_REUSE_REVIEW.md` only for new reuse findings. Add sanitized provider fixtures under `providers/opencodefree/testdata/` and `providers/codex/testdata/`.

**Interfaces:** Produce `provider.NewChatCodecs() (RequestCodec, ResponseDecoder)` and `provider.NewResponsesCodecs() (RequestCodec, ResponseDecoder)` as direct wrappers around existing constructors. No new wire implementation.

- [ ] Read the relevant 9router executor, session, fingerprint, catalog and token refresh implementations completely, including their called helpers. Read CLIProxyAPI Codex auth plus HTTP executor/translation helpers; distinguish WebSocket-only behavior from HTTP requirements.
- [ ] Write `TestPublicStandardCodecsComposeWithoutInternalImports`: external-module consumer imports only `pkg/provider`, composes both codec pairs and checks normal tool/reasoning event contracts. Run `go test ./pkg/provider -run TestPublicStandardCodecs -count=1` and observe RED before adding wrappers.
- [ ] Add the thin wrappers; rerun the test and the independent module suite with `make test-external-provider-module`.
- [ ] Record a source-to-contract matrix: session derivation, required headers, force-stream, fingerprints, model paths, auth lifecycle, error signals, prompt changes and supported formats. Each row cites a reference path/HEAD, intended primitive and named test; do not copy every reference workaround uncritically.
- [ ] Inspect TLS dependency tagged APIs, license, module graph, binary/RSS impact and cancellation/proxy support. Prefer the maintained full client if it avoids owning HTTP/2/CONNECT logic. Record the selected exact tag and minimal bridge; do not add both TLS stacks or upgrade unrelated dependencies.
- [ ] Commit the bounded baseline and public API proof; run the installed gate if executable code changed.

## Task 2: Owned fingerprint HTTP transport

**Files:** Create `providers/transporttls/profile.go`, `transport.go`, `transport_test.go`; update `go.mod`/`go.sum` for the selected library. Add an external-module composition test under `examples/external-provider-module/`.

**Interfaces:** `transporttls.NewRoundTripper(options ProfileOptions) (provider.ManagedRoundTripper, error)`; `ProfileOptions` is a typed struct with explicit profile, timeout and resource bounds. The concrete transport implements `http.RoundTripper`, `CloseIdleConnections()` and `RebindProxy(func(*http.Request) (*url.URL, error)) (provider.ManagedRoundTripper, error)`. Provider transports resolve it through `provider.ResolveHTTPClient(ctx, baseClient)`.

- [ ] Write RED tests `TestFingerprintClientHelloProfile`, `TestFingerprintProxyPolicy`, `TestFingerprintCancelAndPoolOwnership`, `TestFingerprintResponseStreaming`, `TestFingerprintRedirectPrivacy`. Capture ClientHello locally and check the required cipher list/ALPN; do not equate a successful HTTPS request with fingerprint parity.
- [ ] Run `go test ./providers/transporttls -count=1`; record RED, then implement the smallest maintained-library bridge. Preserve context, HTTP status/headers, repeated headers, body close/streaming and backpressure without buffering the whole SSE body. Reject unsupported configuration rather than silently ignoring it.
- [ ] Test HTTP CONNECT, direct/inherited selection, TLS verification, redirect auth stripping, disabled/stale binding, independent proxy pools and reload/close while a stream is active. Keep profile choice static and versioned, with no remote fingerprint download worker.
- [ ] Run `go test -race ./providers/transporttls -count=3` and the independent network contract tests. Compare warm connection reuse and binary/resource deltas against the pre-dependency baseline.
- [ ] Commit and run the installed gate through a process fixture that selects the fingerprint transport. No live upstream claim yet.

## Task 3: OpenCode Free module, session, catalog and wire behavior

**Files:** Create `providers/opencodefree/{module,session,request,response,models}.go` with matching tests and an embedded `manifest.json`; create `providers/builtin/modules.go`; modify `cmd/gobroomd/main.go` at the composition root. Add daemon tests under `internal/daemon/opencode_provider_test.go`.

**Interfaces:** `opencodefree.Module` implements `provider.RuntimeModule`; `builtin.Modules() []provider.RuntimeModule` initially returns it. Keep session/profile helpers private. Register schema-bound primitive refs and an exact provider definition; reuse standard codecs from Task 1 and the owned transport from Task 2. Use `daemon.NewWithProviderModules(config, builtin.Modules()...)` once, not a provider switch inside daemon serving/reload.

- [ ] Write RED tests `TestOpenCodeNoAuthSetupAndModelImport`, `TestOpenCodeSessionIsolation`, `TestOpenCodeToolRoundTrip`, `TestOpenCodeReasoningHistory`, `TestOpenCodeSSEFailureBeforeCommit`, `TestOpenCodeNoReplayAfterCommit`.
- [ ] Run `go test ./providers/opencodefree ./internal/daemon -run OpenCode -count=1`; observe RED, then implement typed request/profile wrappers. Force upstream streaming where required while retaining JSON client support through existing renderers.
- [ ] Bind current catalog discovery with positive account/no-auth scope evidence. Custom models remain possible. A static candidate list does not certify access; absence from a partial response does not disable every source.
- [ ] Pin session encoding from inspected source using deterministic clock/random test injection; prove parallel uniqueness, stable conversation affinity, account/source separation, bounded state, cancellation and restart behavior. No package-global mutable current-session field.
- [ ] Test protocol-required tools separately from ordinary tools: definitions, original name/schema preservation, reversible aliases, collisions, fabricated/synthetic events and model output references. Declare explicit compatibility loss or reject before dispatch if fidelity cannot be guaranteed.
- [ ] Decode reasoning aliases and terminal/error events through existing IR contracts; classify auth/gate errors versus rate limits only with evidence. A transport fingerprint failure is not model quota exhaustion.
- [ ] Run focused race tests, independent module composition, CLI catalog/setup/import fixtures and `make test-provider-e2e`. Commit and run the installed gate.

## Task 4: OpenCode live E2E and usable management

**Files:** Extend `internal/tui/live_provider_test.go`; add `internal/daemon/opencode_installed_test.go`; update `docs/OPENCODE_CODEX_ACCEPTANCE.md` and `docs/TUI_OPERATIONS.md` only for accepted behavior.

**Interfaces:** Reuse normal provider/connection setup, models preview/import, custom assignment, Physical sources, Combo members/exposure and selected-source probe actions. Use separate test models/roles; do not rewrite existing `free`/`middle` or five production-intended roles.

- [ ] Write `TestInstalledOpenCodeWorkflow` against an isolated process fixture: CLI and TUI handler setup -> discovery/import -> exact source -> Physical -> public Combo -> `/v1/models` -> Chat JSON/SSE -> restart -> repeat. Include cancel/delete/late-reply fences and useful safe diagnostics.
- [ ] Run the test, implement only demonstrated frontend/control gaps, and verify current keybindings work in an actual installed PTY; handler tests alone do not establish keyboard usability.
- [ ] Run the installed gate, then opt-in live tests starting with GLM Flash, followed by MiMo 2.6 Flash and DeepSeek 4.1 Flash. Lock one source per case; bound call count, deadline and requested output size, and record reported tokens separately.
- [ ] Require nonempty assistant content, valid tool call -> caller-supplied tool result -> final reply, multi-turn continuation, reasoning-effort supported/unsupported behavior and correct terminal status. Test Responses ingress when supported and document image-input fidelity rather than implying it.
- [ ] If a provider failure blocks live acceptance, retain fixture results and safe evidence, report the blocker and do not repeatedly burn requests or count fallback success as a pass. Once the minimal source is usable, document its exact accepted scope before proceeding to Codex.
- [ ] Commit acceptance/UX changes. No user graph migration is implied by this test cohort.

## Task 5: Codex module and daemon-owned authorization lifecycle

**Files:** Create `providers/codex/{module,auth,credential,models}.go`, matching tests and `manifest.json`; extend `providers/builtin/modules.go`; add `internal/daemon/codex_auth_test.go` and independent authorization composition coverage.

**Interfaces:** `codex.Module` implements `provider.RuntimeModule`. A module-private versioned `CredentialEnvelope` is encoded into existing `provider.CredentialState`. Implement `provider.AuthFlow` and compose existing `NewAuthorizationCodeDriver`; resolve tokens/account binding into `provider.Credential`, runtime-only `RequestHeaders`/`AuthContext`. No new generic account-ID column or token database.

- [ ] Write RED tests `TestCodexPKCEAuthorization`, `TestCodexAccountBinding`, `TestCodexRefreshRotationAndCAS`, `TestCodexCancelAndReplacement`, `TestCodexProxyAndSecretPrivacy`.
- [ ] Run `go test ./providers/codex ./internal/daemon -run Codex -count=1`; observe RED, then implement login/exchange/refresh using existing OAuth library and coordinator. Preserve refresh token when an exchange omits a replacement; validate required metadata and explicitly handle missing/invalid expiry.
- [ ] Verify callback state/PKCE, denial, occupied loopback address, expiry, manual callback target validation and late completion after account replacement. Callback resources must close on cancellation, shutdown and success. Select an upstream-supported callback mode; do not invent support for arbitrary redirect URIs or device flow.
- [ ] Test many concurrent expiring requests with one refresh owner, principal/revision fencing, one bounded refresh/retry, invalid_grant requiring login, and reload/restart persistence. Never hold a daemon-wide lock across an upstream call.
- [ ] Register catalog discovery when supported; otherwise provide explicitly labeled static/custom model assignment for the user's Luna/Sol/Terra candidates. Do not mark a catalog-only model as inference-verified.
- [ ] Commit and run installed CLI/TUI authorization against fixtures. Actual browser login is explicit and interactive; do not open or refresh the 9router DB credential through application code.

## Task 6: Codex Responses semantics and passive recovery

**Files:** Create `providers/codex/{request,response,session,errors}.go` with tests; add `internal/daemon/codex_provider_test.go`. Modify existing generic codecs only for independently proven protocol bugs with regression tests, not Codex-specific conditionals.

**Interfaces:** Compose Task 1's Responses codec pair with module-owned `provider.RequestCodec`/`provider.ResponseDecoder` wrappers. Reuse existing usage sources, session update hooks, compatibility facets and error-classifier factories; custom error interpretation remains module-owned.

- [ ] Write RED tests `TestCodexResponsesJSONAndSSE`, `TestCodexToolContinuation`, `TestCodexReasoningAndPromptPreservation`, `TestCodexAccountScopedSession`, `TestCodex200ErrorAndTruncation`, `TestCodexNoPostCommitReplay`.
- [ ] Run `go test ./providers/codex ./internal/daemon -run Codex -count=1`; observe RED, then prepare valid Responses wire data, required headers and store/stream options from inspected source. Do not copy blanket parameter deletion or inject/replace a harness prompt without a declared mapping.
- [ ] Verify function call IDs, typed tool arguments, parallel/interleaved calls, caller tool outputs, long-ID collisions, preserved reasoning/signature data and explicit unsupported losses. Stable session/cache identity must be scoped to account and provider, not a global fallback string.
- [ ] Bound 200-SSE error inspection; distinguish token rejection, rate/capacity/billing errors and ambiguous failures using actual status/body/header evidence. Preserve absolute reset/Retry-After evidence and nullable usage; never manufacture success, token counts or quota windows.
- [ ] Test client disconnect, partial UTF-8/JSON chunks, stream truncation, empty completion, tool-only output and completion failure after public commit. Honor normal kernel fallback authority and current credential/network leases.
- [ ] Commit and run the installed gate with fake token and Responses servers. No live Codex pass claimed by this task.

## Task 7: Codex live setup, inference and role workflow

**Files:** Add `internal/daemon/codex_installed_test.go`; extend `internal/tui/live_provider_test.go`; update the cohort acceptance document.

**Interfaces:** Same ordinary management actions as Task 4 plus authorization actions from Task 5. Reuse the common live harness without a direct-provider bypass.

- [ ] Write fixture acceptance `TestInstalledCodexWorkflow`: login -> account-scoped models/custom assignment -> Physical -> public Combo -> Chat/Responses JSON/SSE -> restart -> continuation. Check TUI action completion/cancel and headless CLI behavior with no TUI attached.
- [ ] Run the installed gate, then perform independent login with the user. If using an existing credential instead, stop for an explicit ownership decision before copying or refreshing it; do not disturb 9router's active refresh owner.
- [ ] Live-test `gpt-5.6-luna` first through an exact-source test Combo. Exercise text, caller-executed tool roundtrip, multi-turn, supported reasoning effort and both client ingress dialects. Test actual refresh only through normal bounded credential lifecycle, never an artificial refresh storm.
- [ ] Probe Sol/Terra or GPT 6 variants only as explicit additional cases; inaccessible model entitlement is not a provider-wide failure. Record unsupported cells and safe upstream errors separately from local bugs.
- [ ] Confirm restart and token rotation preserve the selected account; public `/models`, logs and usage do not leak private identity. Commit the acceptance evidence and any bounded fixes.

## Task 8: Combined routing, resources and handoff

**Files:** Add `internal/daemon/cohort_provider_test.go`; extend performance tests using existing process measurement harnesses; update `docs/OPENCODE_CODEX_ACCEPTANCE.md`, `docs/PRODUCT_STATUS.md`, `docs/IMPLEMENTATION_PLAN.md`.

**Interfaces:** Existing Physical/Combo strategy and source policies only. No source success from one integration may satisfy acceptance of the other.

- [ ] Write RED fixture tests `TestCohortScopedFallback`, `TestCohortReloadDuringStreams`, `TestCohortSlowStreamControlResponsiveness`, `TestCohortFeedbackAndRestart`. Exercise both provider modules in one daemon with independent sessions, accounts, quota scopes and networking.
- [ ] Verify retryable precommit failure can fall back when declared compatible; auth invalidity, unsupported facets and a publicly committed tool stream do not gain unsafe replay. Unknown reset remains unknown; an OpenCode gate failure must not disable Codex.
- [ ] Run `make test`, `make vet`, `make race`, `make test-provider-e2e` and `make test-external-provider-module`. Use deterministic fixtures for concurrency/load, not public free endpoints.
- [ ] Compare the same binary/process workloads before/after integration: idle RSS/CPU, binary size, warmed JSON overhead, SSE TTFT, cancellation, goroutines/file descriptors, pool reuse and shutdown. Use equal load and five repeated runs; investigate repeatable >10% warm p99 or >5 MiB idle RSS increase before acceptance, explaining dependency startup effects. Record saturation/soak gaps; these review thresholds are not universal product SLAs.
- [ ] Run `make install-all` and the installed CLI/PTY acceptance, then one bounded live regression for each provider. Ensure no TUI is needed for ongoing inference, refresh or feedback.
- [ ] Record exact accepted model/protocol/tool/reasoning/media cells, source revisions, dependency version, installed build and known blockers. Update milestone evidence without declaring M15 or whole-product parity complete.
- [ ] Commit. Stop at a usable two-provider cohort. Manually replacing the user's five role definitions is a separate reviewed configuration change; do not silently migrate the full graph.

## Completion Evidence

| Gate | Required evidence |
|---|---|
| Integration architecture | Modules through public contracts; one composition-root registration; independent fixture for any generic host change |
| Provider correctness | Sanitized source-backed fixtures plus live text/tools/reasoning/multi-turn cells, independently for OpenCode and Codex |
| User workflow | Actual installed CLI and bundled TUI setup/edit/import/exposure; public endpoint, restart and headless operation |
| Failure behavior | Auth/refresh, gate versus quota, 200-SSE errors, disconnect/truncation and no replay after commit |
| Operational quality | Same-workload resource comparison, concurrent stream/control responsiveness, safe reload and secret-free diagnostics |

Neither `/models` presence, successful authentication, a green fake upstream, nor a single assistant string closes the cohort on its own.

## Source and Library References

- `9router/open-sse/executors/opencode.js`, `services/opencodeTlsClient.js`, `utils/opencodeFingerprint.js`, provider registry/model fetch helpers.
- `9router/open-sse/executors/codex.js`, registry, token refresh and Responses translation helpers.
- `CLIProxyAPI/internal/auth/codex/`, `internal/runtime/executor/codex_executor*.go` and called translation/session helpers; reference code, not an importable public Codex library.
- [tls-client releases](https://github.com/bogdanfinn/tls-client/releases): v1.16.0 observed on 2026-11-05. Its forked HTTP types require a reviewed bridge; do not assume standard `net/http` interchangeability.
- [uTLS release v1.8.2](https://github.com/refraction-networking/utls/releases/tag/v1.8.2): fallback candidate for a smaller TLS layer, not a complete HTTP/proxy/pool implementation.

Recheck the selected library's latest compatible release at implementation time and record the resulting pin. No Go dependency was changed while writing this plan.
