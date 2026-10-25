# Public strategy and capability extension boundary

Agent-selected after the requirement-level closure audit at `a7de6a8`.
The existing scheduler/catalog strategy contract is implemented internally, but
the public SDK lacks StrategyDefinition/Primitive/State/Member/Failure types.
An independent module cannot name the registration argument or implement its
methods without forbidden internal imports. This is a real SDK gap, not a need
for a new scheduler or graph category.

Expose aliases/constants/ref construction for the existing strategy contract
in `pkg/provider/policies.go`; expose the existing feature kind and requirement
append helper in that same SDK boundary. No wrappers duplicating runtime types,
new provider branches, new database fields, dynamic plugin loader or library.
Existing integer option metadata remains available. Arbitrary typed JSON options
can already use an explicit schema plus registered strategy descriptor/factory;
the public proof must exercise that path rather than imply integer-only policy.

Alternatives rejected: moving kernel packages public, constructing internal
types via reflection, or teaching the kernel each new policy/capability. Aliases
preserve exact method identity and existing owner/failure/configuration semantics.

## Finite proof

One external strategy module registers a new exact strategy ref through the SDK
and controls member order/failure behavior from typed, schema-validated options.
Ordinary Physical/Combo controls, config export/validate/apply and fresh restart
retain it. Invalid options leave the active graph unchanged. Actual fake HTTP
dispatch order—not just registry metadata—must reflect selection and confirmed
rejection fallback. Accepted-effect replay veto remains host-owned, even when
the module requests continuation. No strategy-specific schema/kernel/frontend
workflow modifications may be used. Installed CLI exercises catalog/CRUD paths.

A separate public capability module registers a namespaced evaluator and exact
constraint schema. A declared before-requirements transform adds a typed hard
requirement without editing stock OpenAI wire fields. Two source profiles share
the public role; insufficient/unknown evidence must be excluded before dispatch,
matching evidence succeeds, invalid options cannot replace an active binding,
and disable/restart preserve normal control/serving behavior. Use existing
primitive APIs; no new capability booleans across layers. This probes the public
surface, not every possible feature semantic or UI presentation.

Main-only Go/format/build/test/vet/install/commits; disjoint workers write tests
first then wait for main RED. Fake hosts/credentials only. One fresh whole-feature
review and bounded reproduced fix pass, full regression/conformance/race3,
install-all plus installed CLI acceptance. This adds named evidence for the
architecture closure audit; broad provider/product parity is not inferred.
