# GoBroom documentation

## Start here

- [Product use cases and acceptance](USE_CASES.md) — end-to-end journeys,
  observable outcomes, current gaps and usability gates.
- [Vision](VISION.md) — product intent, core workflow, portability boundaries
  and explicit non-goals.
- [Implementation roadmap](IMPLEMENTATION_PLAN.md) — milestone status, next
  work, invariants and replacement gate. This is the status source of truth.
- [Architecture](ARCHITECTURE.md) — runtime topology, model layers, concurrency
  and package responsibilities.
- [Solution architecture contract](SOLUTION_ARCHITECTURE.md) — normative
  operation/IR/codec/policy extension points and architecture-readiness tests.
- [Semantic extension contracts](EXTENSION_CONTRACTS.md) — decided descriptor,
  payload/artifact, compatibility, transform, auth session and replay contracts.
- [M15 conformance evidence](M15_CONFORMANCE.md) — current composition coverage
  and the stronger semantic closure acceptance cases.
- [Requirement closure audit](M15_CLOSURE_AUDIT_2026-10-25.md) — finite verified
  boundaries and the remaining per-connection networking integration.
- [Guarded provider HTTP follow-ups](HTTP_FOLLOWUP_ACCEPTANCE.md) — executed
  submit/poll/result boundary and the remaining connection-network integration.
- [Managed network client foundation](NETWORK_CLIENT_PRIMITIVE_ACCEPTANCE.md) —
  client/pool ownership and the still-unwired per-connection configuration paths.
- [Dependency policy](DEPENDENCIES.md) — pinned runtime libraries and the
  extension schema validator.
- [Physical model contract](PHYSICAL_MODELS.md) — identity and source fidelity,
  capability/limit/reasoning profiles, harness consumption and routing rules.
- [TUI interaction and model management](TUI_UX.md) — LazyGit-style context
  navigation, separate Discovered/Physical/Combos layers and filtering rules.
- [Behavior comparison](COMPATIBILITY_MATRIX.md) — source-grounded behavior
  comparison and known compatibility gaps.
- [Operations](OPERATIONS.md) — paths, journald, data-plane auth and
  reverse-proxy boundary.

## Contracts

- [Daemon and transports](DAEMON_ARCHITECTURE.md) — daemon lifecycle, IPC,
  data-plane/control-plane separation and deployment modes.
- [Frontend boundary](DAEMON_FRONTEND_BOUNDARY.md) — CLI/TUI ownership and
  daemon independence.
- [Kernel contract](KERNEL_CONTRACT.md) — snapshot, route selection, adapter,
  fallback and event responsibilities.
- [Normalization](NORMALIZATION.md) — inbound semantic request and protocol
  translation constraints.
- [Provider definitions](PROVIDERS.md) — typed manifest and primitive model.
- [Core policies](CORE_POLICIES.md) — concurrency, quota/usage, security and
  hot-path invariants.
- [Passive health and adaptive routing](PASSIVE_HEALTH_ROUTING.md) — real-call
  outcomes, limit windows, scoped breakers, status and route ranking.

## Engineering reference

- [Dependencies](DEPENDENCIES.md) — selected libraries, pinned versions and
  upgrade policy.

Documents labeled **Status** distinguish current implementation from target
contracts. Do not infer milestone completion from an architecture sketch; check
the roadmap and compatibility matrix.
