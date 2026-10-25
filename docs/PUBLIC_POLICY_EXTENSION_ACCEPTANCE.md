# Public policy and capability extensions

Scope: the [approved design](superpowers/specs/2026-10-25-public-policy-extension-design.md)
and [implementation plan](superpowers/plans/2026-10-25-public-policy-extension.md).
An independently compiled module can name the exact strategy contracts and
append typed feature requirements using only `pkg/provider`.

Verified on 2026-10-25: SDK/proofs `6aa705b`, installed-boundary correction
`c9df461`. After that correction, fresh root/module tests and both vet runs,
literal conformance and focused module race/count3 passed (26.348s). The
CLI-to-IPC regression passed race/count3 (1.503s). Following `make install-all`,
the independent/installed policy gate passed race/count3 in 54.517s. Real daemon
status was `ok`, control=serving=526, persistence faults zero; exported bundle
v9 validated and the existing config/credential fingerprint was unchanged.
No live provider inference was called. The initial installed failure and its
two causes are recorded below rather than treated as a successful first run.

## Implementation boundary

`pkg/provider/policies.go` aliases existing kernel types and delegates existing
helpers. It introduces no scheduler, schema dialect, provider branch, database
column, registration path or dependency. Previously public strategy registration
accepted internal types that an external module could not fully name. The
independent module reproduced that compile failure before these exports.

Arbitrary JSON strategy options use the existing schema descriptor/factory
registration path. The integer-options convenience API is also exercised;
it does not restrict the general strategy contract to integers.

The installed gate additionally reproduced a real CLI binding defect: both
model commands sent an obsolete `id` property instead of the typed strategy
`ref`, causing daemon default selection. They now serialize `store.StrategySpec`
directly. `--strategy-version` and `--policy-version` select exact contracts
(default 1); no ID-only compatibility decoder was added. A CLI-to-Unix-IPC
regression checks both commands and non-default versions. The capability
fixture also decodes options into its typed values rather than comparing JSON
formatting, since installed CLI output is pretty-printed.

## Behavioral evidence

`examples/external-provider-module/policy_extension_test.go` registers public
strategy modules, configures fake sources and Physical/Combo policies through
ordinary control methods, then checks actual HTTP dispatch:

- First/last preference and integer attempt bounds change selected members.
- Confirmed upstream rejection follows the configured continue/stop decision.
- Accepted HTTP 200/202 with invalid output cannot be retried just because
  the strategy requests continuation: the host retains effect/replay authority.
- Invalid options and unsupported versions preserve healthy serving state.
- Catalog discovery, bundle validate/apply, policy edits and daemon restart
  preserve the module's configured behavior.

`capability_extension_test.go` registers a namespaced evaluator and typed
before-requirements transform. Both use registered JSON schemas, not raw wire
mutation. A window requirement excludes the insufficient source; sufficient
numeric evidence with unknown/unsupported state, or absent evidence, remains
ineligible. All-ineligible requests dispatch nowhere. Invalid transform options
leave a working binding and actual successful routing intact. Disabling the
binding and restarting exercise ordinary management semantics.

Installed cases use the real CLI against independently linked temporary
daemon hosts and fake upstreams. They do not imply that an unlinked module is
dynamically loaded by the stock daemon or that a live vendor was tested.

## Repeatable gate

```sh
make install-all
GOBROOM_TEST_CLI=/absolute/path/to/gobroom make test-installed-public-policies
```

The gate runs independent and installed strategy/capability cases three times
with the race detector. Root tests/vet, external-module tests/vet and literal
`make test-conformance` are separate regression gates.

## Remaining scope

This closes the named SDK/public-workflow boundary, not complete M15 or provider
parity. The [requirement audit](M15_CLOSURE_AUDIT_2026-10-25.md) identifies the
next unproved composition: guarded provider-owned follow-up HTTP.
