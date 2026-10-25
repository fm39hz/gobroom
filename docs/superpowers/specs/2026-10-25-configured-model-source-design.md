# Declarative HTTP JSON model discovery

Agent-selected after the finite gate audit at `6eca306`. The existing source
interfaces suffice; no kernel hook is missing. The implementation gap is that
HTTP discovery has fixed layouts and native extraction requires bespoke Go.
Adjacent Qoder discovery demonstrates the shape: `/chat`, ID `/key`, display
`/display_name`, and the entire entry as config (including hidden entries).
Its COSY request signing is a separate module mechanism, not solved by JSON
extraction or claimed as live Qoder parity here.

## Decisions

Add configured `model_source/http-json-models@1` using the existing factory and
schema binding. Reuse bounded HTTP request/auth/client handling with the OpenAI
source instead of duplicating it. Use maintained go-openapi/jsonpointer v1.0.2
(official latest verified 2026-10-25) for lookup and stdlib jsontext.Pointer for
strict RFC6901 syntax; no handwritten selector walker. Preserve numeric tokens
with JSON number binding, not float64 conversions. Existing fixed family
sources remain legitimate primitives, not compatibility aliases for a removed API.

Typed options `HTTPJSONModelSourceOptions`:

- required `itemsPath`, `idPath`; empty pointer means the whole document/row;
- optional `displayNamePath`; missing display falls back to the ID;
- explicit `metadataPaths` map (max128); no default raw row copy;
- `executionData` (max8) of `{typeRef,valuePath,optional}`; required missing
  extraction fails, optional missing skips, explicit null still validates;
- `completeness` with mode `partial` (default), `single-page` (explicit claim),
  or `has-more` plus required `hasMorePath`; missing flag is incomplete,
  nonboolean flag fails, and `true` never authorizes omission;
- `maxModels` default2048, positive <=65536; response capture max8MiB.

IDs must be nonempty strings <=4096 bytes; duplicate IDs reject atomically,
not silently select one account-specific config. Root arrays/string items,
escaped keys, nested object/array paths and complete/partial lists are finite
supported shapes. No pagination runner, computed-ID DSL, HTTP POST/body signing
or arbitrary JSON transformation engine is introduced.

Add typed `OperationBinding.ModelDataRefs []Ref` on models only (max32 exact,
distinct model-execution-data refs) and include them in existing dependency
closure/schema/module locks. Every source emitting native values must declare
them; missing declarations reject, no legacy bypass. Configured/static sources
declare their possible refs for early binding validation; dynamic sources are
also checked at discovery before any persistence. Exact schemas remain registered
by modules, not new executable manifest definitions.

Static model options also admit bounded `executionData` envelopes. They retain
explicit configuration semantics; per-account observed values remain private
runtime state and excluded from ordinary bundle data. Inline native values must
not silently widen the existing secret-free provider-definition portability
promise; keep data-bearing source options external when necessary.

## Alternatives and proof

Reject per-provider parsers and a new model-discovery engine. A reusable source
with exact output refs uses the already verified storage/scope/probe pipeline.
Provider modules may reuse its decoder with a signed fetch adapter rather than
copying extraction. Header/signing-specific sources still need their mechanism.

Tests first: root/nested/scalar lists, full-row native config, escaped/array
pointers, exact large/exponent numbers, optional/missing/invalid fields, duplicate
IDs, body/model/data bounds, completeness, metadata privacy, HTTP/cancel/auth
handling. Source refs must bind before any network and participate in dependency
locks. Public module manifest uses the generic source instead of bespoke native
parsing; two accounts/import/serving/probes/restart and installed CLI remain real.
No live config/credential changes; one final review, full regression/vet/races,
install-all and installed CLI gate. Broader M15/product acceptance remains separate.
