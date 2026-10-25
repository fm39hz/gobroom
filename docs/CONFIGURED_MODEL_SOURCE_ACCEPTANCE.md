# Manifest-configured model catalogs

This implements the [design](superpowers/specs/2026-10-25-configured-model-source-design.md)
and [plan](superpowers/plans/2026-10-25-configured-model-source.md). One reusable
`model_source/http-json-models@1` primitive handles heterogeneous HTTP GET JSON
catalogs and private native extraction. Existing kernel, observation storage,
credential guards and probe contracts are unchanged.

Verified source `5473f86` on 2026-10-25: fresh full root/module tests, both vet
runs, literal conformance and focused race/count3 passed after review fixes
(provider 7.359s, public adoption 57.499s). Following `make install-all`, the
installed configured/native/probe gate passed race/count3 in 97.614s. Actual
daemon control=serving=524, persistence faults zero, bundle v9 valid; existing
config/credential fingerprint unchanged. No configured live upstream was called.

Full regression also exposed a pre-existing real-timer ordering assumption in
`TestTransformsEnforcePayloadAndDeadlineBounds`. Separate test-only commit
`4dd6fee` uses stdlib virtual time; 100 race runs passed. Production transform
logic was not changed or its assertions weakened to get this feature green.

## Configuration

Options select `itemsPath` and per-row `idPath`, optional `displayNamePath`,
explicit `metadataPaths`, and `executionData` rules (`typeRef`, `valuePath`,
`optional`). Empty JSON Pointer selects the whole document/row. The Qoder-shaped
mapping is `/chat`, `/key`, `/display_name`, whole-row extraction. Hidden entries
are not silently filtered. This is an extraction shape, not a live Qoder source:
its request signing remains a separate provider mechanism.

Native output types must be declared in the models binding's `modelDataRefs`.
Those exact refs join schema/module dependency closure; configured source refs
are checked at binding and returned dynamic values at discovery before mutation.
No missing-declaration bypass is retained. Data schemas are still registered by
modules; provider JSON does not define arbitrary new executable/schema contracts.

Static-model options now accept execution-data envelopes too. Inline native
values keep their provider definition outside secret-free bundle export; this
does not prevent installing that explicit configuration as a local manifest.
Observed per-account values retain the existing private runtime-state policy.

## Safety and semantics

- JSON parsing and lookup use the maintained
  [go-openapi/jsonpointer v1.0.2](https://github.com/go-openapi/jsonpointer/releases/tag/v1.0.2)
  library and stdlib JSON binding. Number lexemes remain exact; duplicate JSON
  names, IDs and invalid required extraction reject the whole catalog.
- The library's array indexing accepts noncanonical `00`, `+0`, `-0`; a narrow
  `JSONPointable` adapter checks canonical integer spelling, then delegates
  lookup/traversal to the library. Ordinary object keys with those names remain
  valid. Original values are not rewritten into wrapper trees.
- Completeness defaults to partial. `single-page` is an explicit unpaged-endpoint
  assertion. `has-more` requires a boolean selector: true/missing/unresolvable
  means incomplete; false permits authoritative omission; wrong type rejects.
  No pagination runner or row-count guess declares completeness.
- HTTP capture is bounded to 8 MiB and closes bodies on failures. Redirects do
  not silently forward credentials. Header maps are owned, supplied guarded
  transports and cancellation are retained, and response/error bodies are not
  reflected in error strings. OpenAI discovery reuses this fetch helper.
- Row limits default to 2,048, configurable up to 65,536. IDs are strings of
  1–4,096 bytes. Native envelope/model/catalog limits remain independently
  enforced by the existing execution-data contract.
- No raw row becomes default display metadata: only explicitly selected
  metadata fields do. Required missing native fields fail; optional missing
  fields skip; explicit null remains a schema-validated value.

## Evidence anchors

`internal/provider/http_json_model_source_test.go` covers root/nested/scalar
catalogs, escaped/array paths, exact large/exponent numbers, optional/malformed
fields, whole-row extraction, completeness, bounds, HTTP/auth/cancel/cleanup and
configuration ownership. `http_json_model_pointer_test.go` reproduces and fences
noncanonical array references across every selector, with object-key positives.

`model_data_refs_test.go` covers declaration/dependency closure, undeclared or
wrong-kind/duplicate output refs, and private static-option portability.
`http_json_model_source_schema_test.go` checks actual closed schemas and limits.

The independent native-model module no longer implements a bespoke model-list
parser: manifests select the built-in source. Existing same-node account,
private serving, probe, mutation and restart fixtures therefore consume it.
`TestIndependentModuleConfiguredModelSource` adds a different nested manifest
layout and whole-row decoder coverage; its installed counterpart exercises
existing preview/refresh controls. All upstreams/accounts/state are fake.

After installation:

```sh
make test-installed-configured-models GOBROOM_TEST_CLI=/absolute/path/to/gobroom
```

The target includes configured-source and adopted native serving/probe cases,
three times under the race detector. It uses an independently linked in-process
test daemon, not an installed custom-provider daemon binary.

This is a reusable primitive implementation, not a new kernel extension point.
It does not implement signed fetches, HTTP POST catalogs, arbitrary computed IDs,
pagination execution, live Qoder login/media or complete product/provider parity.
