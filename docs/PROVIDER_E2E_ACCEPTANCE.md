# Provider E2E acceptance

Date: 2026-10-27. Initial live cohort: Orca and OpenRouter. JustDoWork was
explicitly deferred by the user because it currently has no models.

## What was actually exercised

The real-provider workflow runs the TUI model's actual key/update/command
handlers against the installed daemon's Unix IPC socket. It is not a mocked
control handler and does not write SQL. Existing accounts are reused; their
setup/login is not re-proven by these live cases.

The path is connection selection → model preview → filter/select/import →
Physical review/save → role Combo/save/expose → public `/v1/models` → JSON and
SSE inference. Connection pinning prevents another provider from masking the
selected provider's failure. The final rerunnable harness also explicitly
reviews Physical sources through the TUI editor and retains only the selected
upstream: identity suggestions may legitimately include other paid/free aliases.

| Live case | Discovery | Management | Inference |
|---|---|---|---|
| Orca, `z-ai/glm-5.3-flash-free` | 215 catalog models | `glm-5.3-flash` → public `e2e-orca`, authored through TUI handlers/IPC | JSON and SSE returned nonempty assistant content and terminal stop/DONE; usage confirms both calls used the chosen Orca account and upstream ID. Initial case passed in 10.46s. |
| OpenRouter, `google/gemma-4-26b-a4b-it:free` | 464 catalog models | `gemma-4-26b-a4b-it` → public `e2e-openrouter`, authored through TUI handlers/IPC | Blocked: upstream shared-pool HTTP 429, surfaced as public HTTP 502. Not a live inference pass. |

Initial one-token probes also returned HTTP 429 for OpenRouter
`liquid/lfm-2.5-2.6b:free` and Orca `deepseek/deepseek-v4-flash-free`.
No repeated rate-limit probing or additional OpenRouter candidate search was
performed. Discovery alone is not proof that an account can execute a model.

The initial OpenRouter Physical review included a paid alias of the same model;
fallback reached that alias on the same account and received HTTP 402 (account
has never purchased credits). Both newly created test Physicals were then
restricted through the installed CLI to their exact selected source, removing
all additionally suggested variants. The harness now performs that source
review before inference, and a deterministic regression asserts one source.
The 402 evidence currently classifies as `request_invalid`; richer billing
classification remains a provider-evidence acceptance gap, not a claimed fix.

Requests set output limits of 64/128 tokens, but these are requested upstream
limits, not guaranteed billing caps. Orca reported 112/403 output tokens for
the initial JSON/SSE calls; that discrepancy is recorded, not normalized away.
No claim is made that output-limit fidelity or usage semantics is closed.

## TUI fixes and deterministic evidence

- Real Bubbles filter replies were dropped in dashboard/import/source/strategy
  and Combo-member/candidate lists. Six regression cases failed before the
  fix. Search now uses Bubbles' maintained synchronous filter binding, with
  cursor position preserved while editing the middle of a query.
- Editing model definitions must preserve existing loss/reasoning policies;
  typed loss-policy binding and mutation payloads preserve those fields.
- `TestConnectionModelListToPublicComboOnboardingEndToEnd` now executes the
  real kernel through the exposed role and validates JSON/SSE output, selected
  upstream credentials and model IDs, not only model-list publication.
- `TestProviderTUIWorkflowReachesDaemonInferenceAndRestart` runs the same
  workflow against a full temporary daemon and fake provider, checks explicit
  source selection, then verifies restart and repeatability. It is deterministic
  evidence, not another live provider.
- The installed TUI was opened in a PTY; Physical search and source-editor
  opening/cancel were exercised without saving. This is a terminal smoke
  check, not a claim of comprehensive visual/keyboard UX acceptance.

## Running the gates

```sh
make test-provider-e2e
make test-installed-connection-networks GOBROOM_TEST_CLI=/absolute/path/gobroom
make test-live-providers \
  GOBROOM_LIVE_IPC=/run/user/1000/gobroom.sock \
  GOBROOM_LIVE_CASES_FILE=/absolute/path/cases.json
```

Live tests are skipped without explicit opt-in. They mutate the supplied model
names, leave the configuration in place for further testing, and consume real
upstream usage. Use dedicated test roles; never put API keys in the case file.
Model IDs must come from a current catalog rather than this dated example.

```json
[
  {
    "label": "Selected provider",
    "nodeID": "existing-node-id",
    "connectionID": "existing-connection-id",
    "upstreamID": "exact-upstream-model-id",
    "physicalName": "reviewed-physical-name",
    "comboName": "e2e-selected-provider"
  }
]
```

`GOBROOM_LIVE_HTTP` overrides the public base URL (default
`http://127.0.0.1:2712`); `GOBROOM_LIVE_TOKEN` optionally supplies its bearer token.
They do not change daemon listener or authentication configuration.

## Verification boundary

Full root/independent tests, vet and literal conformance passed at the search
checkpoint. Focused race/count3 passed TUI, daemon, store and netpolicy. After
`make install-all`, the installed CLI network gate passed race/count3 (daemon
9.980s; independent factory fixture 1.621s). The independent network-plan gate
does not prove a custom relay's entire daemon-managed retirement lifecycle.

The real account/provider/credential fingerprint before and after live setup
matched. Existing `free` and `middle` roles were preserved. The test roles and
two new Physicals intentionally remain configured. No real credential was
replaced and no legacy database tables were dropped.

Final production checkpoint `9be10c0` was installed with `make install-all`.
After that restart, the exact-source Orca TUI workflow passed again in 10.61s,
including typed JSON decoding of streamed content and terminal markers. Final
installed CLI status was `ok`, control=serving=547; bundle v10 validated,
usage persistence received=persisted=2 with zero failures/drops, and the
account/provider/credential fingerprint still matched. Both test Physicals
had exactly one source. No further OpenRouter inference was sent.

Tools, multi-turn harness sessions, reasoning/vision compatibility, broad live
OAuth/provider coverage and performance under production traffic remain separate
acceptance work. This slice does not close M2, M6 or M15 as a whole.
