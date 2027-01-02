# Physical model contract

Management/lifecycle direction is governed by the
[Physical-first spec](superpowers/specs/2026-11-16-physical-first-management.md).
Its automatic membership and task-oriented UI are planned, not implied by the
implemented semantic/eligibility contract below. Older user-grouping steps in
this document are superseded as routine onboarding; identity correction remains
a user action over automatically maintained Physical models.

Status: implemented core contract with bounded execution semantics. Typed
Physical and Combo persistence, request-requirement compilation, TokenLimits,
identity revision, source fidelity/evidence and declared/guaranteed/available
projections are wired through control plane, immutable snapshot, kernel and
TUI. The kernel routes Physical sources only when fidelity is exact, or
evidence-backed alias, or explicitly opted-in compatible/dynamic. Missing,
conditional and emulated capability evidence does not pass hard request
eligibility; unsupported conditions are not guessed. Route-level typed profile
and limits remain separate from Physical identity. Reasoning dialect behavior
is tracked in M6. Operation-neutral Invocation, compatibility fidelity and
codec/renderer ownership are governed by the
[solution architecture contract](SOLUTION_ARCHITECTURE.md). See
[the roadmap](IMPLEMENTATION_PLAN.md) for milestone status and remaining work.

## Purpose

A Physical Model is the stable semantic identity between provider inventory
and policy-bearing Combo models:

```text
provider + connection
  -> discovered route
  -> physical model
  -> combo / role model
  -> exposed client model
```

For example, these may be source bindings of one Physical Model:

```text
xkiro/qwen/qwen3.7-max:free
ocg/qwen3.7-max
g4f/Qwen:qwen3.7-max
                 │
                 └──> Physical: qwen3.7-max
```

The Physical Model answers “which model is this and what is it intrinsically
capable of?” A source route answers “how does this provider expose it now?” A
runtime profile answers “how is this route/connection behaving now?” Those
truths must not be collapsed into one metadata map.

## Layer ownership

| Fact | Physical identity/profile | Route/provider profile | Runtime profile |
|---|---:|---:|---:|
| Canonical family and revision | yes | | |
| Knowledge cutoff | yes | may override | |
| Intrinsic modalities/reasoning behavior | yes | may restrict | |
| Effective input/output limits | reference only | yes | |
| Accepted parameter and reasoning dialect | | yes | |
| Price, retention, region and moderation | | yes | |
| RPM/TPM/account quota | | advertised | current state |
| TTFT, output tokens/s and reliability | | | yes |
| Health and cooldown | | | yes |

Physical metadata must never claim a route-specific or transient fact as an
immutable model property.

## Identity and source fidelity

Name similarity is not proof that two routes serve the same weights or model
revision. Each source edge therefore records fidelity:

```text
exact       same model and revision
alias       different upstream name with evidence of identity
compatible  same family, but revision/preset/quantization may differ
dynamic     upstream route chooses a model dynamically
unknown     inferred only from incomplete evidence
```

```text
PhysicalSource {
  routeId
  fidelity
  enabled
  profileOverrides
  evidence
}
```

Default Physical routing uses `exact` and evidence-backed `alias` sources.
`compatible` and `dynamic` sources require explicit Physical policy opt-in;
`unknown` sources are retained for review but excluded from routing. Dynamic
routes such as `auto`, `free` or an upstream router are not exact Physical
implementations; they belong in a Combo or an explicitly dynamic model node.

### From upstream ID to model name

An upstream ID is what a provider wants to receive. It is not always a name: an
aggregator's ID is an address, `server:model`, and the model part can again be a
path, `reseller/vendor/model:tier`. The exact ID stays on the route for dispatch;
only its model part names a Physical. `modelgraph.CatalogNames` is the one place
that decides this, and routes carry its answer as `modelName`, `server` and
`serverName`. It reads IDs with the evidence of the whole catalog:

| Question | Evidence |
|---|---|
| Is the head a server? | The catalog row declares its own `model`, and the ID is that name behind a `head:`. One such row shows how all IDs of that provider are built. Elsewhere a colon before a slash is a server, since a tag ends an ID. |
| Is `:120b` a tag? | Yes, when no server was found before it. |
| Whose model is a bare name? | The only vendor that lists this name directly. |
| Is `gpt-6-1-sol` another model than `gpt-6.1-sol`? | No, when exactly one directly listed name has the same words and numbers. |
| Is the namespace a vendor? | Only if a provider lists that vendor directly. Otherwise it is a reseller or an uploader: the name is shown without it, but claims no identity. |

Routes behind servers are read with this knowledge and never add to it, so a
relabelled copy cannot make a vendor ambiguous. They become sources after the
direct ones. `auto`, `free` and an ID without a model do not become Physical
models. Reconciliation renames what an earlier version of the rule named, except
models that were edited or exposed.

## Typed support state

Capabilities are not booleans. Every feature uses a support state:

```text
unknown
unsupported
native
emulated
conditional
```

`unknown` is not false, `emulated` is not native, and `conditional` requires
machine-readable constraints. Explicit negative evidence must be able to
override a prior positive heuristic.

```text
ModelProfile
├── input modalities
│   ├── text
│   ├── image
│   ├── audio
│   ├── video
│   └── document / PDF
├── output modalities
│   ├── text
│   ├── image
│   ├── audio
│   └── embeddings
├── features
│   ├── function calling
│   ├── parallel tool calls
│   ├── structured output
│   ├── strict JSON schema
│   └── log probabilities
├── token limits
├── reasoning behavior
└── lifecycle
```

Modality details include accepted formats and route constraints where known:

```text
image input:
  support: native
  formats: [image/png, image/jpeg, image/webp]
  maxItems: 20

PDF input:
  support: emulated
  mode: extracted_text
```

Built-in web search, file search, code execution and computer use are normally
provider/endpoint services, not intrinsic Physical capabilities.

## Token and context limits

Do not use one ambiguous `contextWindow` field:

```text
TokenLimits {
  maxInputTokens?
  maxOutputTokens?
  maxTotalTokens?
  tokenizer?
  countingMode?
  reasoningAccounting?
}
```

Unknown limits remain unknown; they are not replaced with a guessed global
default. A route-specific token budget evaluator checks the provider's actual
constraint model:

```text
estimated input
  + reserved output
  + protocol overhead
  + reasoning reserve when applicable
  <= effective route limits
```

Some providers publish independent input/output limits, while others enforce a
shared total window or context tiers. The route/adapter owns that evaluation.
Gemini, for example, exposes separate input and output limits and documents
that thought tokens consume output capacity:
<https://ai.google.dev/gemini-api/docs/tokens> and
<https://ai.google.dev/gemini-api/docs/thinking>.

Physical projections show both safety and opportunity:

```text
Context
  guaranteed   200K   all active sources
  available      1M   at least one source
  unknown       1/6   insufficient evidence
```

The kernel gates on the effective source limit, never on the largest Physical
aggregate.

## Declared, guaranteed and available projections

A Physical Model exposes three views:

```text
declared    intrinsic profile supported by evidence/user override
guaranteed  intersection across eligible active sources
available   union across eligible active sources
```

Example:

```text
qwen-3.7-max

Vision
  declared     native
  guaranteed   no
  available    3/6 sources

Reasoning levels
  guaranteed   [high]
  available    [none, low, medium, high, xhigh]
```

Request-time filtering produces a fourth, transient projection: the routes
that satisfy the current request.

## Reasoning contract

Reasoning has three independent layers.

### Physical behavior

```text
unsupported
optional
required
adaptive
```

### Route control surface

```text
ReasoningControlProfile {
  dialect:
    openai_responses
    openai_chat
    anthropic_adaptive
    anthropic_budget
    gemini_level
    gemini_budget
    fixed_variant

  supportedLevels[]
  defaultLevel?
  canDisable
  minBudget?
  maxBudget?
  supportsSummary
  supportsEncryptedContinuity
}
```

### Normalized client intent

```text
ReasoningIntent {
  mode: inherit | auto | disabled | level | budget
  level?: string
  budgetTokens?: int
  summary: inherit | none | auto | concise | detailed
  strictness: exact | allow_clamp | best_effort
  source: request_field | model_preset | combo_default | physical_default
}
```

The distinction among `inherit`, `auto` and `disabled` is mandatory:

- `inherit`: the client sent no opinion; do not insert or remove fields.
- `auto`: the client explicitly chose provider/model default behavior.
- `disabled`: the client explicitly requested no reasoning.

Effort levels are open strings with known common values, not a closed enum;
model catalogs can add future levels. Level labels are ordinal intent, not
guaranteed cross-vendor equivalence.

### Harness consumption

| Harness | User-facing selection | Harness abstraction | Typical wire form |
|---|---|---|---|
| Codex | model picker, config/profile, Plan override | model plus independent thread/turn effort | Responses `reasoning.effort` |
| OpenCode | `provider/model#variant`, variant cycle, agent override | named request patch | provider-specific expansion |
| Antigravity | compound model/effort selector, `/effort`, `--effort` | displayed model variant | Gemini `thinkingLevel` or backend-specific mapping |
| Claude Code | `/effort`, `effortLevel`, environment override | session adaptive-effort setting | `thinking` plus `output_config.effort` |

References:

- Codex configuration: <https://developers.openai.com/docs/config-file/config-sample>
- OpenAI reasoning: <https://developers.openai.com/api/docs/guides/reasoning>
- OpenCode variants: <https://opencode.ai/v2/docs/models>
- Antigravity model selection: <https://antigravity.google/docs/models>
- Antigravity `/effort`: <https://www.antigravity.google/changelog>
- Claude Code `/effort`: <https://code.claude.com/docs/commands>
- Claude Code environment precedence: <https://code.claude.com/docs/env-vars>
- Anthropic adaptive thinking: <https://docs.anthropic.com/en/docs/build-with-claude/prompt-engineering/prompt-templates-and-variables>

Gobroom accepts native wire shapes rather than guessing from user-agent:

```text
OpenAI Responses      reasoning.effort
OpenAI Chat           reasoning_effort
Anthropic             thinking + output_config.effort
Gemini                generationConfig.thinkingConfig
Antigravity envelope  request.generationConfig.thinkingConfig
```

Provider-manifest-declared variant syntax may additionally map model selectors
such as `#high` or a fixed upstream suffix. It must not be guessed globally.

### Presets are not Physical Models

Effort variants do not create duplicate Physical identities:

```text
gpt-5.6-sol-low     invalid Physical duplication
gpt-5.6-sol-high    invalid Physical duplication
```

Use a request preset:

```text
ModelPreset {
  name: deep
  target: PhysicalRef("gpt-5.6-sol")
  requestDefaults.reasoning:
    mode: level
    level: high
}
```

Precedence is explicit:

```text
explicit client intent
  > selected preset
  > combo default
  > physical default
  > provider/model default
```

An administrative force is a separate policy mode; it must not masquerade as
a default.

### Strictness and translation

`exact` excludes any route that cannot represent the requested intent. If no
route remains, return a descriptive client error rather than silently changing
effort. `allow_clamp` may select the nearest supported level, but usage records
the requested value, effective value and mapping loss. `best_effort` may fall
back to provider defaults.

Cross-protocol adapters own dialect translation. Metadata fields do not control
reasoning and cannot substitute for real Anthropic/Gemini thinking fields.

Physical and Combo model nodes also carry a generic named-loss policy. The
headless CLI exposes repeatable `--allow-loss` and `--deny-loss` flags; grants
flow down the selected model path while denials are inherited and take
precedence. This is distinct from reasoning strictness: a codec must declare a
named degradation before any policy can permit it. Admitted fidelity and loss
records (requested/effective values, semantic paths and granting model nodes)
are retained in usage. The daemon can additionally impose a server-wide allow
ceiling or denials with `gobroom compatibility loss-ceiling`; model nodes
cannot grant past that ceiling, and it travels in config bundle v9.

## Performance and capacity

Physical Models do not have fixed throughput. Runtime observations are scoped
to route and connection, and bucketed where material by context size, effort,
modality and streaming mode:

```text
RuntimeProfile {
  routeId
  connectionId
  sampleCount
  observedAt
  window
  ttftP50/P95
  outputTokensPerSecondP50/P95
  latencyP50/P95
  successRate
  rateLimitRate
  concurrency
  quota
}
```

Selection uses runtime performance only after minimum sample and freshness
requirements are met. Low-confidence observations fall back to static order.
OpenRouter similarly separates model properties, pricing, supported parameters
and recent throughput/latency sorting:
<https://openrouter.ai/docs/api/api-reference/models/get-models>.

## Quality and evaluation

Coding, mathematics, agentic ability, long-context recall, tool reliability,
JSON adherence and language quality are not hard boolean capabilities. They
belong in versioned evaluation records or user preferences:

```text
EvaluationProfile {
  modelRevision
  task
  source
  score
  sampleCount
  observedAt
}
```

Hard eligibility uses capability/limit contracts. Soft ranking may consume
evaluation scores when their provenance is known.

### Model ranking in lists

`internal/ranking` orders Physical models for people. It decides how lists and
member suggestions are sorted and nothing else: routing, Combo order and
exposure never read it, and a refresh publishes no routing snapshot.

Ability and cost are two separate orders. Neither is computed from the other.

```text
public leaderboards -> dated snapshot per source (SQLite)
  -> match by model name -> closeness per board -> score per task
provider prices + account billing -> cost per route -> cheapest usable route
```

- **Order**: pinned models in the order they were pinned, then rated ones by
  score, then unrated ones by their vendor's strongest rated model, then models
  that do not chat. An unrated model is called unrated; it never gets an
  invented score.
- **Tasks**: code, agents, web design, writing, reasoning, languages, vision,
  business, law, medicine and general. `Needs` lists the boards behind each.
- **Scores** run from 0 to 100. Boards have unrelated scales, so raw scores are
  never combined: each becomes its distance from that board's leader, divided by
  a fixed span per board, and the median over the task's boards counts. The
  spans live in `boardDefinitions`; they need another look when a board changes
  its scale.
- **Matching** accepts certain matches only. Effort notes such as "(Max)" are
  settings of one model and the best one counts. Another harness, precision,
  vendor or an unclear release date leaves the model unrated on that board.
  Free offers use the base model's score; `-latest` follows OpenRouter's alias.
- **Sources** need no key: OpenRouter's model list, which republishes Artificial
  Analysis and Design Arena, and Arena's dataset on Hugging Face (CC BY 4.0).
  Whole boards are downloaded and the user's model list is never sent. A source
  that fails keeps its earlier snapshot and date.
- **Renewal** runs in the daemon. After the first download it replaces boards
  older than a day and reads account balances every hour. A failing source is
  tried again after six hours. Nothing is downloaded until a person asks once.

### Cost in lists

Ability belongs to a model. What a request costs belongs to a route and the
account behind it, so `internal/access` classifies each published route and a
Physical model takes its cheapest usable one:

| Class | Meaning |
|---|---|
| `free` | priced at zero, or an account nobody can charge |
| `plan` | covered by a subscription |
| `metered` | paid per token; the account can pay or its balance is unknown |
| `unknown` | the provider publishes no price |
| `locked` | paid, and the account cannot pay or its owner does not want to |

The strongest evidence wins: the connection's declared `billing`, then what the
provider says about the account, then the price in the provider's own model
list. Only OpenRouter accounts can be asked so far; they are recognised by host,
and a key is sent to no other host. Two price shapes are read: USD per token
under `prompt` and `completion`, and `input` and `output` with the unit
`per_1m_tokens`. A model's name is never taken as evidence of its price.

A model is hidden when no account can use it, now or after a quota reset, and
only reconciliation has ever written it. Running out of quota changes neither
its class nor its place; the row says when to try again. Hiding changes no data:
Combos, exposed, pinned and hand-made models always stay visible, and requests
are routed as before.

Pins are user decisions. Ranking never moves them, and reconciliation keeps a
pinned model instead of deleting and deriving it again.

## Economics, governance and lifecycle

These are route/provider facts unless evidence says otherwise:

```text
Economics
  input/output/reasoning/cache/media prices
  per-request fee and free tier

Governance
  retention, ZDR, region, moderation and training policy

Lifecycle
  stable/preview/deprecated
  release/deprecation/EOL dates
  pinned revision versus floating alias
```

Floating aliases are not equivalent to pinned model revisions.

## Evidence and overrides

Profile values and evidence are stored separately so typed contracts remain
usable:

```text
ProfileEvidence {
  "/limits/maxInputTokens": [Evidence...]
  "/modalities/input/image": [Evidence...]
}
```

Evidence records source, confidence, observation time and optional expiry.
Field-level resolution generally considers:

```text
user override
authoritative live provider metadata
provider manifest / official documentation
trusted external catalog
cross-provider consensus
name heuristic
unknown
```

There is no universal precedence for every field: provider metadata is usually
best for effective gateway limits, official model evidence for intrinsic
modalities, and observations for performance.

## Durable model shape

```text
PhysicalModel {
  id
  displayName
  identity {
    family
    revision
    aliases[]
    knowledgeCutoff?
  }
  declaredProfile ModelProfile
  userOverrides ProfilePatch
  sources[] PhysicalSource
  sourcePolicy StrategySpec
  discoverable
  enabled
}
```

```text
DiscoveredRoute {
  providerNodeId
  upstreamModelId
  rawMetadata
  advertisedProfile
}
```

RouteProfile contains effective limits, accepted controls, reasoning dialect,
economics and governance. RuntimeProfile is separate ephemeral/operational
state. The immutable kernel snapshot contains resolved effective profiles; the
request path does not query storage or external catalogs.

Runtime health, limit and adaptive-order semantics are defined in
[Passive health and adaptive routing](PASSIVE_HEALTH_ROUTING.md).

## Routing pipeline

```text
normalized request
  -> compile modality/token/tool/reasoning/governance requirements
  -> expand Physical source bindings
  -> hard-filter protocol, capability, limits, reasoning and policy
  -> hard-filter health, cooldown and quota
  -> soft-rank order, affinity, latency, throughput, cost and reliability
  -> apply source strategy
  -> translate intent through the selected route dialect
  -> execute
  -> record requested/effective controls and runtime observations
```

Hard filtering always runs before a source strategy. A strategy never chooses
an ineligible route and asks the adapter to repair the mismatch afterward.

## Management UX

An opened account manages its discovered routes and turns those without a model
into a Physical model. The Physical tab manages stable identity, profile
evidence, ordered sources with their fidelity, and source policy. The Combo tab sees Physical/Combo members,
not provider routes unless the user drills down.

Physical list row:

```text
qwen-3.7-max  $1.4/4.4 · 5/6 routes · exposed
```

Physical Main view:

```text
Identity and evidence
Declared / guaranteed / available capabilities
Token limits
Reasoning behavior and available controls
Ordered source comparison
Observed performance and quota
Reverse Combo references
```

Useful filters include:

```text
provider:g4f
vision
ctx:>=200k
reasoning:high
fidelity:exact
unknown
slow
```

## Consumption contract

`/v1/models` returns exposed IDs without multiplying entries by effort level.
It may attach an ignorable `gobroom` extension containing safe aggregate
metadata. Full profiles and evidence are available through typed control IPC,
not reconstructed from the OpenAI-compatible catalog.

Example extension:

```json
{
  "id": "junior",
  "object": "model",
  "owned_by": "gobroom",
  "gobroom": {
    "reasoning": {
      "available": ["low", "medium", "high"],
      "default": "inherit"
    },
    "context": {
      "guaranteed": 200000,
      "available": 1000000
    }
  }
}
```

## Architectural invariants

1. Physical identity is independent of provider and connection.
2. Discovered, Physical and Combo remain separate management layers.
3. Effort variants and request presets do not duplicate Physical identities.
4. Effective route profiles determine eligibility.
5. Unknown facts remain unknown; there is no fake global capability floor.
6. Hard capability filtering happens before strategy selection.
7. Explicit client intent wins over defaults unless an explicit force policy
   is configured.
8. Lossy reasoning mapping is never silent.
9. Runtime performance is not persisted as an intrinsic model fact.
10. `/v1/models` is an exposure projection, not the internal metadata source.

## Delivery sequence

1. Replace boolean capability maps with versioned typed profiles and evidence.
2. Add identity/revision and source fidelity.
3. Build route-effective profiles and aggregate projections.
4. Compile normalized request requirements and hard-filter routes.
5. Complete OpenAI, Anthropic, Gemini and Antigravity reasoning
   parsing/translation.
6. Record requested/effective reasoning and mapping loss in usage events.
7. Add runtime performance observations with confidence/freshness gates.
8. Add adaptive source policies only after eligibility is correct.
9. Complete Physical profile, comparison, filter and reverse-reference UX.

## Image MIME admission

The versioned `feature-evaluator:input.image@1` primitive owns image MIME
constraints. Chat operation preparation derives typed `mediaTypes` and
`unknown` facts from canonical image parts and typed ingress bindings. MIME
declarations and data-URL headers are parsed with Go's standard MIME/URL
libraries; payloads are not decoded and remote URLs are not fetched. File
extensions, query strings and provider/model names never supply MIME evidence.
Plain text and tool documentation containing `data:image/...` do not become
image inputs. Vision detection and MIME compilation share the same typed image
parts, including canonical prompt parts.

A nonempty source `Formats` list is a finite allowlist of concrete image MIME
types. Every known requested type must fit; a request containing unknown image
formats cannot satisfy a finite list. Empty `Formats` declares no additional
format constraint, so ordinary native-support admission remains in effect.
That is an admission policy, not evidence that every image format was tested.
Unknown/unsupported/conditional/emulated image support still fails hard
eligibility. MIME parameters, aliases such as `jpg`, wildcard formats and
image-size/count/quality negotiation are not inferred. MIME comparison uses
the canonical type; MIME parameter negotiation remains outside this version.

Operation preparation owns private requirement provenance. Recompilation after
a transform replaces previously derived facts while preserving requirements
explicitly declared by callers or modules, including transforms. A compiler
does not need to echo explicit requirements to preserve them. Provenance
survives canonical cloning and is not a client JSON field. This applies to
all operation compilers and artifact-derived features, not just image input.

The scheduler consumes the existing feature registry, exact evaluator version
and route evidence. Providers contribute evidence through their ordinary model
profiles; no provider-specific branch or parallel routing controller is added.
Custom operation modules can reuse `provider.CompileImageInputRequirements`,
`provider.ImageInputConstraints` and `provider.ImageInputFeatureRef` from the
public SDK instead of repeating MIME/ingress parsing.

## Remaining boundaries

- A capability marked `conditional` has no general condition evaluator yet;
  emulated transformations are not planned by the kernel. Both are therefore
  excluded from hard eligibility rather than treated as native.
- Image MIME allowlists have a versioned feature evaluator. Other modality,
  item-count, size, quality and provider-specific parameter constraints remain
  evidence until their corresponding evaluator/codec contract is implemented.
- A user assertion is explicit evidence for a manually grouped alias, not an
  independently verified claim. The TUI exposes fidelity so the user can
  correct that assertion; compatible/dynamic sources require explicit policy.
- Aggregate profile projections are available through the management view;
  extending `/v1/models` with a stable metadata schema remains a separate API
  decision and is not required for OpenAI-compatible model discovery.
- Reasoning mapping, requested/effective effort accounting and adaptive
  runtime ranking have their own M6/M8 contracts; they must not be represented
  as immutable Physical facts.
