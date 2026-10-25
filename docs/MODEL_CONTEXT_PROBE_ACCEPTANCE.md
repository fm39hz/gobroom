# Shared model context in connection probes

This implements the [design](superpowers/specs/2026-10-25-model-context-probes-design.md)
and [plan](superpowers/plans/2026-10-25-model-context-probes.md). Native model
observations now reach both normal routed serving and explicit connection
inference/non-chat operation probes through the same frozen-catalog resolver.
No provider branch, dependency, automatic discovery or codec cache was added.

Verified source checkpoint `dd8e9f3`: full root/module regression and both vet
runs passed after the bounded review fixes. Focused race/count3 passed (store
53.171s, external public probes 23.711s). After `make install-all`, the dedicated
installed-client gate passed race/count3 in 49.725s. These are temporary fake
hosts/accounts, not live-provider compatibility tests.

The actual installed daemon reported healthy control=serving=523, zero
persistence fault counters and valid exported bundle v9. Existing scoped
configuration/credential fingerprint was unchanged; no configured live provider
was called by this acceptance run.

## What changed

- `ModelExecutionObservation` is private to execution. The shared catalog binder
  checks effective-definition identity, exact schemas and ownership; snapshot
  loading and probes use it rather than separate validation rules.
- The indexed store lookup uses the selected connection, external model ID,
  live principal and current node/endpoint scope. It does not require model
  inventory, entitlement eligibility, a Physical, Combo or public exposure.
- Probes attach owned values before adapter preparation and keep existing
  credential/artifact authorization and response bounds. They do not retry,
  select another account, fetch models implicitly or write accounting/health/
  quota/catalog/native observations.
- A read-only live scope check immediately before probe dispatch rejects late
  node/endpoint changes. Same-principal token renewal preserves model scope;
  the credential lease still owns token validity. Normal serving's pinned
  snapshot behavior and post-acceptance checks are unchanged.
- Provider preparation failures expose constant text, while Go callers retain
  the cause and cancellation/deadline identity. Existing partial-body cleanup
  still runs exactly once. This is not a sandbox for arbitrary module code.

## Named evidence

| Boundary | Evidence |
|---|---|
| Shared scope/schema/ownership | `TestModelExecutionBindingSharesScopeSchemaAndOwnershipRules` checks matching/stale/nil-catalog behavior, private JSON projection and independent returned buffers |
| Inventory-independent account read | `TestModelExecutionObservationLookupWithoutInventoryAndSelectedAccount` covers absent inventory, account/model isolation, canceled reads, late endpoint/disabled account and stale principal |
| Dispatch fence | `TestModelExecutionDispatchScopeRechecksNodeAndRetainsPrincipalRenewal` preserves renewal and rejects changed node scope with cancellation identity |
| Public chat probe | `TestIndependentModuleModelContextChatProbe`: two accounts share a node/model, entitlements-only import creates no inventory, one-token wire includes exact account data, repeat/restart remains safe after codec buffer mutation |
| Public operation probe | `TestIndependentModuleModelContextOperationProbe`: exact raw operation/payload/account/native configuration, input-schema rejection, bounded response metadata, endpoint/principal rejection and no implicit model fetch |
| Held preparation and privacy | `TestIndependentModuleModelContextProbeDispatchScopeAndPreparationPrivacy` holds a codec after context lookup, changes the node, then proves zero dispatch; both probe families also suppress a native-marker preparation error and close its body once |
| Error identity | `TestProbePreparationErrorKeepsCauseButHidesPrivateText` retains Go cause/cancellation/deadline identity without reflecting private text |
| Installed controls | Installed chat/operation variants invoke existing CLI commands against a temporary independently linked daemon, including JSON stdin for operation payloads |

The public fixtures check ordinary results/errors, no unexpected model-list
requests, unchanged usage/health/quota/catalog/config state and absence of model
inventory. Explicit setup/refresh/account/node mutations are not counted as
probe writes. Non-chat probes retain their existing bounded HTTP/status/media/
JSON summary behavior; this does not claim full serving-result projection.

Reproduce after installation:

```sh
make test-installed-model-probes GOBROOM_TEST_CLI=/absolute/path/to/gobroom
```

The target checks the installed executable and includes public fault cases,
running three times with the race detector. The fixture daemon is independently
linked and in-process; this is not installation of a custom-module daemon binary.

## Product boundary

The stable discovery→stored observation→normal API/probe consumer gap is closed
for the named contract. It does not prove arbitrary expiring state, live provider
login/media/harness parity, every remote transport error vocabulary, or all
C1–C6/M15/product obligations. Preparation privacy and dispatch admission checks
above have finite executed evidence; they are not universal module containment
or a linearizable transaction across database changes and remote network I/O.
