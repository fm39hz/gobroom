# Connection network integration

## Goal

Make stored connection network settings control actual inference, discovery,
quota, probes and every OAuth action/refresh. Complete the previous foundation,
not another injected-client-only proof. Preserve daemon ownership, secret-free
portability and module extensibility. No live vendor calls are needed to prove it.

## Decisions

1. Profiles bind an exact `network_transport` ref and typed schema options.
   The proxy policy is one registered implementation, not the universe of
   egress protocols. Module-owned relay implementations return the same owned
   client plan and need no manager/provider branches.
2. Replace Assignment.Policy with a generic runtime Plan and a host-computed
   identity. The manager remains responsible for cache, revocation and cleanup.
   Remove the old field rather than retaining a compatibility path.
3. Persist one bounded, typed private network configuration in settings under
   `network_config`, with CAS revision. Profiles have ID/name/transport/options/
   enabled; assignments map connection IDs to profile IDs. No assignment means
   the builtin inherited profile, but the manager receives every known connection.
4. Raw options remain private. Ordinary views expose profile identity/ref/name/
   enabled and presence of options. Explicit privileged get/export may return
   private configuration. Bundle v10 carries only external profile requirements
   (ID + exact transport ref) and assignments; private profiles are installed
   independently and may have host-local credentials. Apply preserves private
   profile inventory, verifies referenced IDs/refs locally, and replaces desired
   assignments. No v9 decoder/compatibility path.
5. Network updates validate every profile/schema and connection reference before
   CAS/publication, then atomically replace manager assignments. Disabled profiles
   disable only their assigned connections; no direct/inherited fallback.
   Unchanged profiles preserve bindings/pools when unrelated profiles change.
6. Context pinning cannot overwrite an existing different/stale network binding.
   A captured internal Handle can attach the same binding to a new parent for
   daemon-owned authorization steps; it cannot revive retired bindings. The
   original frontend context lifetime is not retained by the handle.
7. OAuth HTTP clients are composed at actual driver calls, never only daemon
   Start. Recheck network authority before credential CAS under a short shared
   network-update lock; no lock covers provider I/O. Credential leases retain
   the original network handle for dispatch checks, even if a caller supplies
   Background. In-flight semantics remain those of the foundation.
8. Local network admission failures are neutral to provider health/quota and do
   not authorize replay after accepted work. Binding revocation cannot become
   a vendor rate-limit/auth observation.

## Runtime contracts

`netpolicy.Plan{BorrowBase bool, Build func(http.RoundTripper)
(ManagedRoundTripper,error)}` is a compiled factory result. Exactly one of
BorrowBase or Build is present. A builder returns a newly owned resource.
`Assignment{Key string, Plan Plan, Enabled bool}` is private runtime data. Key
is computed by the host from the profile's exact ref/options, not chosen by a
module. Same key + enabled state reuses the old binding; ABA still retires old
handles. `ProxyPlan(Policy) (Plan,error)` implements existing proxy behavior.
All owned plans share cache limits, reflexive-key checks and per-dispatch guards.

`Profile{ID,Name string, Transport extensions.Ref, Options json.RawMessage,
Enabled bool}`; `Config{Revision uint64, Profiles []Profile, Assignments
map[string]string}`. Bounds: 1024 profiles, 65536 assignments, 64KiB per options
object, 1MiB total config; distinct trimmed IDs at most128 bytes. Strict bounded
JSON object binding uses existing JSON facilities, no delimiter parsing.
`ValidateShape` checks shape only; the host's frozen catalog binds exact schemas.
`Owned` clones mutable options/maps. Errors/views never reflect raw option values.

Store ports: NetworkConfig(ctx) and CompareAndSwapNetworkConfig(ctx, expected,
config), plus transaction helper for bundle assignment replacement and connection
deletion cleanup. CAS rejects stale revision, missing profile/connection refs
and overflow without partial writes. Raw private options never enter status,
models, logs, usage, public catalogs or ordinary profile views.

Provider registry registers `network_transport/http-proxy@1` with existing Policy
JSON schema, returning ProxyPlan. Public SDK exports Plan and the kind/ref so a
module can use the existing generic RegisterExtension factory path. Do not add
a parallel registry or hardcoded relay switch.

## Host and consumer ports

- Daemon owns one manager, loads compiled assignments after catalog freeze,
  reloads them after connection/network/config mutations, and closes owned
  pools after shutdown cancellation/drain. Unknown/missing profiles fail closed.
- `connectionNetworkContext(ctx,id)` pins manager context. `authNetworkContext`
  additionally composes oauth2.HTTPClient while preserving supplied client
  fields; only auth callers need that composition.
- Kernel, discovery.Service, QuotaPoller and QuotaEnricher have a shared
  `NetworkContext` callback `(context.Context,string)(context.Context,error)`.
  Standalone embedders may omit it. Each production caller receives it from
  daemon composition; the HTTP getter already consumes the selected binding.
- Authorization sessions retain a network Handle, attach it at each step and
  validate before private-state/credential commit. Resolve/refresh use the same
  helper and existing credential single-flight/CAS machinery.
- Optional HTTP control and Unix IPC use the same network handlers. CLI has
  `network profiles list/get/upsert/delete` and `network assignments list/set/
  clear`. Upsert accepts typed JSON file/stdin; private reads require an explicit
  flag. Connection/profile editing in TUI must use these daemon methods.

## Required proof before closing the integration

Two connections using different real fake proxies, direct/NoProxy, profile edit
isolation and persistence/restart; model discovery plus both probes; quota
poll/opportunistic reads; code exchange, device begin/await and refresh through
the configured proxy; profile change during await/CAS; no local-failure health
poisoning; CLI and optional HTTP control; private export/reference validation;
a separately linked relay plan using the same lifecycle, not a proxy disguise.

Remove unused ProxyPool/ConnectionTransport code/schema declarations. Existing
local rows were checked read-only and both tables were empty. Before actual
cleanup, recheck exact targets and preserve a private backup if removing schema;
do not delete providers, credentials, models or user data. No automatic importer
or old-format fallback is introduced.

This plan is not complete until those consumers and public workflows are proved.
UI polish and live provider breadth are not inferred from fake endpoint tests.
