# Account-scoped model execution data

This implements the stable model-config flow from the
[design](superpowers/specs/2026-10-25-model-execution-data-design.md) and
[plan](superpowers/plans/2026-10-25-model-execution-data.md). It separates native
execution input from display metadata, credentials and capabilities. Provider
modules use the same frozen catalog, discovery transaction and route contract;
there is no provider-name kernel branch or codec-local catalog cache.

Verified 2026-10-25: initial flow checkpoint `6fd5294`, review scope/bound fixes
`cd6a61d`. Fresh full root/module tests and both vet runs passed after fixes.
Focused race/count3 passed (store 49.816s, external public proof 18.488s).
Following `make install-all`, the installed CLI gate passed race/count3 in
27.837s. Actual daemon status was healthy control=serving=522, persistence faults
zero, export→validate valid at bundle v9. Existing scoped configuration and
credential fingerprint was unchanged; no live upstream was called.

## Contract

`ModelDescriptor.ExecutionData` contains `ModelExecutionValue` objects, each
with an exact `model-execution-data` type ref and owned JSON bytes. Data-only
descriptors have an input schema and input byte bound, not an implementation
factory. Validation reuses the existing JSON Schema library. Numeric lexemes
survive ownership, storage and snapshot publication.

Host bounds: 8 distinct refs/model; 64 KiB per encoded ref/value envelope;
256 KiB per encoded model array, including brackets/separators; 2,048 data
entries and 8 MiB per imported catalog map. Descriptor `MaxInputBytes` separately
bounds owned JSON input. These import bounds are not a global database-retention
or arbitrary dynamic-state lifetime promise.

The host assigns connection/principal, definition and endpoint scope. Full
credential binding and node configuration are checked in the existing atomic
import transaction. The effective definition's deterministic fingerprint is
captured from the immutable runtime binding used for discovery and persisted
with the observation. Loader requires the current binding fingerprint before
attaching values, then revalidates exact schemas. A same-ref manifest edit can
therefore invalidate values even when their JSON still satisfies the schema.

Unchanged restart and same-principal token renewal retain data. Account,
credential type, provider ownership, node endpoint/models path/protocol or
effective definition changes exclude stale values. Returning to exactly the
same endpoint/configuration is the same scope, not a new revocation epoch.
Provider definition registration rejects conflicting same-ref in-process
configuration; the fingerprint also covers manifest-only edits across restart.

Observed empty replaces with empty; incomplete omission retains unobserved
values; complete omission removes them. Data for an observed but unselected
model is preserved without creating its inventory row. Source records stay
separate from account entitlement evidence and user-configured assignments.

`Route.ExecutionData` is private to execution, excluded from JSON. Publication
owns buffers, candidate routes receive independent copies, and ordinary lists,
preview/explain, logs, usage and config export do not gain raw data fields.
Persisted observations survive local restart but are not configuration bundle
content. Explicit source/codec options remain explicit user configuration.

## Named evidence

| Boundary | Evidence |
|---|---|
| Exact contracts, bounds and ownership | `internal/extensions/model_execution_test.go`: schema/version/factory denial, nil catalog, invalid/duplicate refs, large exact numbers, exact array boundary and framing-only overflow |
| Atomic account storage | `internal/store/model_execution_test.go`: same shared model across accounts, selected/unselected observations, empty/incomplete/complete/static handling, renewal/replacement, endpoint/type/definition changes, stale imports, rollback, reopen and one-connection SQL pool |
| Immutable execution views | `TestModelExecutionDataSnapshotAndRequestOwnership`: publication and route/group candidate mutation cannot change active buffers; route JSON has no native values |
| Public serving and management | `TestIndependentModuleModelExecutionTwoAccountsRestartAndPrivacy`: real discovery/import, same-node account variants selected by the existing connection hint, actual HTTP native-config/auth pairing and fresh daemon restart |
| Module mutation and honest admission | The external codec deliberately mutates borrowed native bytes after encoding; subsequent requests remain correct. Missing/invalid/wrong-ref values reject wire admission; inference never fetches models implicitly |
| Effective manifest scope | `TestIndependentModuleModelExecutionManifestScopeChangedAtSameRef`: A discovery and unchanged restart succeed; same-ref endpoint-options edit to B permits zero inference dispatch until B refresh, then B serving/restart succeeds |
| Missing contract | The manifest fixture removes only the registered data contract, verifies restart fails before inference without private error reflection, then restores the module and serves retained data |
| Installed CLI | `TestInstalledCLIModelExecutionTwoAccountsRestartAndPrivacy`: installed preview/refresh controls target a temporary independently linked test daemon, followed by actual HTTP/restart/privacy assertions |

Run the installed gate after installation:

```sh
make test-installed-model-data GOBROOM_TEST_CLI=/absolute/path/to/gobroom
```

It validates the executable path and runs public/installed cases three times
under the race detector. This is installed-client interoperability with a
separately linked in-process test daemon, not installation of a custom provider
daemon binary. All accounts/upstreams/databases/sockets are fake/temporary.

## Remaining scope

This provides stable native-model configuration to normal routed API serving.
The subsequent [probe integration](MODEL_CONTEXT_PROBE_ACCEPTANCE.md) at
`dd8e9f3` also attaches it to synthesized inference/operation probe routes through
a shared scope/schema/ownership resolver. Its independent public and installed
CLI evidence is separate from the original normal API/discovery proof above.

There is no TTL promise for arbitrary expiring state, automatic discovery during
inference, live Qoder integration/login/media, broad harness parity or complete
M15/product claim. Context-window/capability/ranking facts still belong in their
typed public projections; private execution JSON does not become capability
truth or scheduler input merely because it is registered.
