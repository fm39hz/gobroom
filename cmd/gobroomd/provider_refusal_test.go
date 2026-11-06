package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/quota"
	runtimehealth "github.com/fm39hz/gobroom/internal/runtime"
)

func TestProviderRefusalProjection(t *testing.T) {
	policy := runtimehealth.NewPolicyGate()
	now := time.Now().UTC()
	route := kernel.Route{ID: "route-a", NodeID: "node", CredentialID: "connection", ExternalModel: "model", Enabled: true, SessionOperationRef: extensions.Ref{Kind: "operation", ID: "generate", ContractVersion: 1}, HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "c", Credential: "credential", Model: "m"}}
	policy.SetGenerations(map[string]kernel.Route{route.ID: route})
	zero := float64(0)
	reset := now.Add(time.Hour)
	snapshot := quota.Snapshot{ProviderNodeID: route.NodeID, ConnectionID: route.CredentialID, ModelRef: route.ExternalModel, WindowName: "daily", Generation: route.HealthGeneration.ForQuota(route.CredentialID, route.ExternalModel), Authority: quota.AuthorityResponseHeader, ObservedAt: now, Remaining: &zero, ResetAt: &reset, Source: "response_header"}
	if _, accepted := policy.UpsertQuota(snapshot); !accepted {
		t.Fatal("quota snapshot was not admitted")
	}
	got := policy.ExplainRoutes([]kernel.Route{route}, now, "", "")
	if len(got) != 1 || got[0].Usable || got[0].Refusal == nil {
		t.Fatalf("suppressed route did not retain aggregate refusal: %#v", got)
	}
	refusal := got[0].Refusal
	if refusal.Cause != kernel.CauseQuotaExhausted || refusal.EffectiveScope != "credential" || !refusal.ScopeKnown || refusal.ResetAuthority != "response_header" || refusal.UpstreamResetAt == nil || refusal.LocalRetryAt != nil || refusal.NextAction != "wait" {
		t.Fatalf("unexpected refusal projection: %#v", refusal)
	}
	publicError := runtimehealth.WrapRouteRefusal(kernel.ErrNoRoute, refusal)
	publicDiagnostics := kernel.ClientFailureDiagnosticsForError(publicError)
	if !publicDiagnostics.Valid() || !strings.Contains(strings.Join(publicDiagnostics.Reasons, ","), "cause_quota_exhausted") || strings.Contains(strings.Join(publicDiagnostics.Reasons, ","), "retry_now") {
		t.Fatalf("public failure boundary lost or unsafe refusal diagnostics: %#v", publicDiagnostics)
	}

	unknown := runtimehealth.NewPolicyGate()
	unknown.SetGenerations(map[string]kernel.Route{route.ID: route})
	local := now.Add(time.Minute)
	unknownSnapshot := snapshot
	unknownSnapshot.Authority = quota.AuthorityUnknown
	unknownSnapshot.Source = ""
	unknownSnapshot.ResetAt = nil
	unknownSnapshot.LocalRetryAt = &local
	if _, accepted := unknown.UpsertQuota(unknownSnapshot); !accepted {
		t.Fatal("unknown quota snapshot was not admitted")
	}
	unknownResult := unknown.ExplainRoutes([]kernel.Route{route}, now, "", "")
	if unknownResult[0].Refusal.ResetAuthority != "local" || unknownResult[0].Refusal.UpstreamResetAt != nil || unknownResult[0].Refusal.LocalRetryAt == nil {
		t.Fatalf("local retry was conflated with upstream reset: %#v", unknownResult[0].Refusal)
	}

	if noRouteGraph := policy.ExplainRoutes(nil, now, "", ""); len(noRouteGraph) != 0 {
		t.Fatalf("empty no-route graph unexpectedly gained candidates: %#v", noRouteGraph)
	}
	private := runtimehealth.NewPolicyGate()
	private.SetGenerations(map[string]kernel.Route{route.ID: route})
	private.MarkFailure(route, kernel.ErrorRetryable, errors.New("provider-body-secret-should-not-cross-control-boundary"))
	encoded, err := json.Marshal(private.ExplainRoutes([]kernel.Route{route}, now, "", ""))
	if err != nil || strings.Contains(string(encoded), "provider-body-secret") {
		t.Fatalf("route explanation leaked private failure evidence: %s", encoded)
	}
}
