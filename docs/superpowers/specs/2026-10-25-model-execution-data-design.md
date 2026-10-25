# Account-scoped discovered model execution data

Agent-selected under standing delegated architecture/implementation authority.
Native model-list configuration is execution input, not display metadata, auth
state or a capability. A provider must consume it without adding a kernel branch
or maintaining a private catalog cache. Existing Qoder configured options are
not a substitute for this discovered-data flow.

## Choice and contract

Keep Metadata as display/evidence. Add exact registered `model-execution-data`
contracts to the existing extension catalog (descriptor-only, no factory), with
InputSchemaRef and positive MaxInputBytes <=64KiB. Reuse frozen schema validation,
module ownership/dependency locks and descriptor bounds; no parallel registry.
MaxInputBytes bounds owned JSON input; host limits additionally bound the
encoded type-ref/value envelope and aggregate records.
`ModelExecutionValue {TypeRef Ref; Value json.RawMessage}` carries a provider-owned
value. Maximum 8 distinct exact refs/model, 64 KiB per encoded value, 256 KiB/model;
one imported catalog has at most 2,048 data entries and 8 MiB total encoded data.
RawMessage encoding preserves numeric tokens. Errors never include payloads.

`ModelDescriptor.ExecutionData` is explicit; raw Metadata is not auto-promoted.
Discovery validates exact schemas before mutation. Persistence atomically records
data for every observed external model ID, including models not selected for
new inventory import. A positive observation replaces that model's entire data
set (empty clears it); incomplete snapshots retain unobserved values, complete
snapshots remove omitted IDs. Static catalog assignments use the same scoped
storage but do not invent account entitlement evidence.

The host owns the storage key and scope: connection ID, provider node, external
model ID, credential type/principal generation, exact provider definition and
endpoint/models-path/protocol configuration. Import reuses the existing full
CredentialBinding+provider transaction fence. The effective definition JSON
fingerprint is captured from the same immutable runtime binding as discovery
and retained with its values; snapshot loading
matches it against current bindings, including same-ref manifest option edits.
Token refresh for the same principal may retain model data; replacing account,
provider ownership/type or
endpoint/definition scope makes old values unavailable. No connection-ID-only
native-value lookup. A return to the exact same endpoint configuration is the
same scope, not a separately revocable endpoint epoch.

Store route loading joins matching account data into `Route.ExecutionData`
(`json:"-"`): no public lists, explain, usage/logs or bundle output may disclose
values. Revalidate against the current frozen catalog at snapshot load. Exact
data bytes participate in model generation; snapshot and per-request copies own
their buffers. A module mutation must not affect other requests or stored data.
The codec's normal compatibility/Prepare contracts decide which type it needs;
missing/stale data must fail honestly before provider dispatch. Existing scoped
credential leases still gate actual dispatch under pinned snapshots.

Observed data persists locally across restart but is excluded from configuration
bundles, like account entitlement observations. Explicit user-written static
source/codec options remain configuration; they are not secretly rewritten.
No periodic health/discovery polling, automatic network fetch during Prepare or
TTL promise is introduced. Data is valid for its owner/scope until refreshed or
invalidated; provider-specific expiring data needs a separately declared lifetime
contract, not an implicit forever-valid interpretation.

## Alternatives

Passing unrestricted Raw metadata loses schema/privacy/account ownership.
Keeping a codec-local provider cache bypasses shared discovery/proxy/persistence
and fails restart/management consistency. Selected design adds one typed data
boundary and extends the existing import/snapshot path, with no second engine.

## Proof and limits

Independent module: same upstream model ID, two accounts returning distinct
native configs. Public discovery/import → Physical/Combo → real inference must
send the correct account value; restart preserves it. Refresh/replacement,
endpoint changes, incomplete/complete absence, malformed/schema/oversized data,
module mutation and ordinary control/export privacy have finite tests. Installed
CLI exercises discovery controls against temporary hosts; actual config unchanged.
This closes the declared stable model-config flow, not live Qoder login/media,
arbitrary expiring execution state or full M15/product acceptance.
