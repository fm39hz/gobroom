# Guarded HTTP follow-ups implementation plan

> **For agentic workers:** Main owns integration and all Go/gofmt/build/test/vet/install/commits. Workers own disjoint root capability and independent module files; tests first, then stop for main RED. One fresh final review. Follow the TDD/verification workflow; user-authorized parallel workers override serial implementer restrictions.

**Goal:** Provider response decoders can perform bounded, origin-approved HTTP reads using the attempt's configured client and live credential authority.
**Architecture:** Optional opaque response capability on HTTPTransport; existing lease guard, exact client and context ownership. Provider state machines remain module code.
**Tech Stack:** Existing Go net/http, net/url, context, sync; no dependency changes.
**Spec:** `docs/superpowers/specs/2026-10-25-guarded-http-followups-design.md`

## Global constraints

- No provider-name kernel branches, generic polling DSL, new model/schema category or compatibility path.
- Nil policy keeps current HTTP path. Typed policy defaults 64 requests/1MiB; maximum1024/8MiB/32 origins/32 headers.
- Main-only Go and installs. Temporary fake accounts/servers; no live inference/config edits.
- Retaining an injected client does not prove unused connection proxy/pool rows are integrated; M15 remains open for that requirement.

## Review focus

1. Cross-origin or downgrade requests must not send any request/credential.
2. Retained capabilities and Background contexts must not outlive lease/owner authority.
3. Concurrent reads share finite budget; bodies/cancellation hooks must be cleaned up.
4. Invalid policy fails before POST; caller mutations cannot change admitted policy/client/header snapshots.
5. Accepted submit followed by polling failure never falls back/resubmits implicitly.

## Task 1: Capability and public module proof

Files: new `internal/kernel/http_followups.go`, `http_followups_test.go`;
new `examples/external-provider-module/http_followup_test.go`;
modify `internal/kernel/contract.go`, `pipeline.go`, `credential_http.go`,
`credential_transport.go`, `kernel.go`, `pkg/provider/provider.go`.

- [ ] Root worker writes behavioral tests for `HTTPFollowupPolicy`, response
  `Followups.Execute`, origin/client/header/lease/context/body/budget ownership;
  external worker writes real public module fixture; both stop before production.
- [ ] Main runs tests and records missing-contract RED.
- [ ] Main wires private authority on inference Execute and GuardTransport,
  adds runtime-only response field, optional transport policy and public aliases.
  Root worker implements opaque capability and constructor against that API;
  external worker completes module fixture. No worker runs Go.
- [ ] Main gofmt and focused GREEN, root/module tests/vet, literal conformance,
  focused race/count3; commit verified implementation.

Interfaces: `newHTTPFollowups(ctx context.Context, client *http.Client,
initial UpstreamRequest, policy HTTPFollowupPolicy) (*HTTPFollowups,error)`;
private `credentialHTTPAuthority{lease *CredentialLease, scope CredentialLeaseScope}`
under `credentialHTTPAuthorityKey{}`. Worker owns constructor/capability only;
main supplies key/authority, transport hook, response field and aliases.
`HTTPFollowupPolicy` JSON keys are allowedOrigins/forwardHeaders/maxRequests/maxResponseBytes.

## Task 2: Review, installation and product status

- [ ] Fresh whole-change review; one bounded reproduced fix pass.
- [ ] Add `test-installed-http-followups`, install-all and execute installed
  workflow against temporary hosts. Read-only real status/export validation/hash.
- [ ] Commit acceptance, update M15 audit/roadmap/product status with exact
  verified boundary and remaining connection-network integration requirement.
