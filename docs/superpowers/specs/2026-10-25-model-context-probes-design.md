# Shared model execution context for connection probes

Agent-selected next integration under standing delegated implementation authority.
The previous native-model contract reaches normal API routing, but inference
and non-chat operation probes synthesize routes without its context. Complete
those consumers using the same scope/schema/ownership rules, not a provider hook.

## Choice

Reuse a private typed `ModelExecutionObservation {Values; DefinitionFingerprint}`
and one frozen-catalog binding helper. The snapshot loader and probe service use
that same resolver: stale/missing fingerprints yield no values; matching values
must satisfy exact schemas and return owned buffers. The observation is not a
JSON/public-control payload and does not grant authority by itself.

Store provides an indexed, read-only observation lookup by explicitly selected
connection, exact external model ID, provider node and the existing principal/
endpoint scope fingerprint. It must not require model inventory, a Physical,
Combo, exposure, current scheduler eligibility or a positive entitlement. Probes
remain explicit potentially billable user actions against that one account.
The existing credential lease validates the actual dispatched account; there is
no connection fallback, automatic model discovery, background polling or replay.
Explicit probes also revalidate the captured principal/node/endpoint scope
immediately before dispatch; a changed scope is rejected rather than substituted.
This does not change normal serving's immutable pinned-snapshot behavior or add
post-acceptance scope retries. Provider preparation errors expose safe constant
text while retaining causes/cancellation identity to Go callers.

Alternatives rejected: scanning executable routes (misses unselected/entitlements-
only observations and conflates probe/routing policy), re-fetching /models per
probe (extra provider calls), copying validation into each probe (scope drift).
Use existing SQLite/JSON/extension helpers; no new library is justified.

## Behavior

Both chat and operation probes attach the validated data before adapter Prepare.
Absent data is normal for providers that do not require it. A codec requiring
native configuration must reject missing/stale data before any upstream dispatch.
Malformed or unregistered matching data fails safely. Provider/definition scope
edits, account replacement and same-principal renewal retain their existing
meaning; no raw values reach probe output/errors, usage/logs or config export.

Observations and returned byte buffers are independent. Reads respect caller
cancellation. Scope/schema identity is captured with the selected runtime; no
selection from another connection or a newer unrelated model row is allowed.
Existing artifact authorization, request bounds, response capture, cancellation,
accepted-effect/no-retry and credential lease checks remain unchanged. Probes
must not write usage, health, quota, catalog or model-data observations.

## Proof

Independent public-module chat and non-chat probes must send distinct native
values for accounts sharing a model ID; test the entitlements-only/no-inventory
case explicitly. Exact wire, no extra /models requests, no accounting/control
state mutations, buffer mutation safety and ordinary output privacy are checked.
Stale principal/effective definition excludes data until explicit refresh.
Installed CLI invokes existing test-inference/test-operation commands on temporary
fake hosts. Keep full regression, race/count3 and one fresh whole-feature review.
This does not close expiring-state contracts, live-provider or all M15/product
acceptance merely because two further consumers share a resolver.
