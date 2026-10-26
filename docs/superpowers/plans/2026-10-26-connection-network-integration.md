# Connection network integration implementation plan

> Main coordinates disjoint workers; ALL Go/gofmt/test/vet/build/install/commits belong to main. Workers write tests first, stop for actual RED, then implement. No concurrent writes in compiled scope. One final fresh review and bounded RED/GREEN fixes. User delegated design decisions and requested full integration, not only another primitive.

**Goal:** Stored versioned network profiles control every real outbound consumer.
**Architecture:** Existing catalog factories compile generic owned plans; private typed CAS config feeds one daemon manager and pinned contexts across callers.
**Tech Stack:** Existing Go/net/http/x/net/JSON-schema/SQLite; no new dependency.
**Spec:** `docs/superpowers/specs/2026-10-26-connection-network-integration-design.md`

## Constraints and review focus

- No provider/relay branch, inert legacy fields, old bundle decoder or raw-option disclosure.
- No direct fallback for invalid/disabled profiles; independent connection updates.
- Preserve pools, parent cancellation, private credential CAS and health neutrality.
- Profile/options mutation, network ABA during OAuth, background quota contexts,
  apply/delete/restart ordering and secret-bearing schema errors require tests.

## Task 0: Previously recorded minor

- [ ] Observe NaN-key RED, reject non-reflexive override keys before allocation,
  preserve inherit support; race repeat and full tests/vet; commit cleanup.

## Task 1: Generic plans, private configuration and registry

- [ ] Tests first, main actual missing-contract RED.
- [ ] Main converts netpolicy Assignment to Key/Plan/Enabled, extracts ProxyPlan,
  adds captured Handle and contextual pin validation, updates owned-cache tests.
- [ ] Worker Store owns new `internal/netpolicy/config.go`, `config_test.go`,
  `internal/store/network.go`, `network_test.go`: Config/Profile/Requirements,
  bounded owned validation, private settings CAS, transaction cleanup helpers.
- [ ] Worker Registry owns new `internal/provider/network_transport.go`,
  `network_transport_test.go`: exact schema/ref registration, no private error
  reflection; external module factory witness in its own new fixture file.
- [ ] Main wires registry startup/public aliases and removes dead store network
  structs/save methods/schema declarations; tests use canonical new config.

Shared APIs: `netpolicy.NetworkTransportKind`, `HTTPProxyTransportRef`;
Profile/Config/Requirements as spec; `Config.ValidateShape() error`,
`Config.Owned() Config`, `Config.Requirements() Requirements`.
Store `NetworkConfig(context.Context)(netpolicy.Config,error)` and
`CompareAndSwapNetworkConfig(context.Context,uint64,netpolicy.Config)
(netpolicy.Config,error)`. Registry `registerNetworkTransports(*RuntimeRegistry)
error`, factory produces `netpolicy.Plan` using `netpolicy.ProxyPlan(Policy)`.

## Task 2: Real consumers, lifecycle and controls

- [ ] Worker Consumer owns kernel.go, discovery.go, quota_fetch.go,
  quota_poller.go, quota_enricher.go plus new network tests: callback injection,
  actual selected clients, local-admission health neutrality.
- [ ] Worker Auth owns credential_refresh.go, authorization_setup.go,
  authorization_lifecycle.go and credential-context helper file plus new tests:
  pin/capture/reparent, actual code/device/refresh network calls, stable CAS.
- [ ] Main daemon/network.go compiles profiles, owns manager/update lock,
  safe views and shared RPC handlers; daemon.go supplies fields, startup,
  connection mutations, shutdown and RPC delegation.
- [ ] Main adds secret-free external requirements and assignment semantics to
  bundle v10; reject v9 and preserve private profile inventory.
- [ ] Worker CLI owns new cmd/gobroom/network.go/test.go, main attaches command;
  typed file/stdin and explicit private-read flag, optional HTTP control parity.

Shared callbacks: `NetworkContext func(context.Context,string)
(context.Context,error)`. Daemon helpers `connectionNetworkContext`,
`authNetworkContext`; netpolicy `Capture(ctx) Handle`, `Handle.Context(parent)`
and `Handle.Validate(ctx)`; shared `IsAdmissionError(error) bool`.
Auth credential writes use daemon `commitNetworkCredential(ctx, expected
store.Credential, secret string, transition store.CredentialTransition)
(store.CredentialCommit,error)` under network-update RLock.

RPC methods: network_profiles.list/get/upsert/delete and
network_assignments.list/set/clear. Get takes id/includePrivate; set takes
connectionID/profileID; clear takes connectionID. Upsert takes Profile directly.
Default list/get returns safe identity/ref/name/enabled/hasPrivateOptions only.

## Task 3: Integrated acceptance and handoff

- [ ] Ordinary public fake-endpoint/CLI/restart proof across consumers, generic
  external relay factory and TUI assignment management using same services.
- [ ] Fresh review, reproduced fixes, complete tests/vet/conformance/race;
  commit verified checkpoints regularly.
- [ ] Install-all, installed CLI feature acceptance; readonly actual state/hash,
  exact empty legacy-schema cleanup only after target recheck/private backup.
- [ ] Update product/roadmap/M15 evidence across journeys; full goal stays open
  if any required caller, contract or public workflow remains unproved.
