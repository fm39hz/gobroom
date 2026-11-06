package runtime

import (
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/quota"
)

func TestSharedQuotaLifecycle(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily.v1"}
	a := kernel.Route{ID: "a", NodeID: "node", CredentialID: "one", ExternalModel: "m", HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "a"}}
	b := a
	b.ID, b.CredentialID = "b", "two"
	other := a
	other.ID, other.NodeID = "other", "other-node"
	index, err := NewQuotaSubjectIndex([]kernel.Route{a, b, other}, []QuotaSubjectBinding{{RouteID: "a", Constraint: constraint}, {RouteID: "b", Constraint: constraint}})
	if err != nil {
		t.Fatal(err)
	}
	g := NewPolicyGate()
	g.SetQuotaSubjects(index)
	g.SetGenerations(map[string]kernel.Route{"a": a, "b": b, "other": other})
	remaining := 0.0
	reset := time.Now().Add(time.Hour)
	g.ObserveOutcome(a, kernel.ClassifiedOutcome{Scope: kernel.ScopeRoute, Limits: []kernel.LimitWindow{{Name: "daily", Remaining: &remaining, ResetAt: &reset, Source: kernel.EvidenceResponseHeader}}})
	if g.Usable(b, time.Now()) {
		t.Fatal("admitted sibling remained eligible")
	}
	if !g.Usable(other, time.Now()) {
		t.Fatal("unrelated route was suppressed")
	}
	if !g.Usable(b, reset.Add(time.Second)) {
		t.Fatal("expired shared reset did not release sibling")
	}
}

func TestSharedQuotaGenerationAndRefreshIsolation(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily.v1"}
	a := kernel.Route{ID: "a", NodeID: "node", CredentialID: "one", ExternalModel: "m", HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "a"}}
	b := a
	b.ID, b.CredentialID = "b", "two"
	index, err := NewQuotaSubjectIndex([]kernel.Route{a, b}, []QuotaSubjectBinding{{RouteID: "a", Constraint: constraint}, {RouteID: "b", Constraint: constraint}})
	if err != nil {
		t.Fatal(err)
	}
	g := NewPolicyGate()
	g.SetQuotaSubjects(index)
	g.SetGenerations(map[string]kernel.Route{"a": a, "b": b})
	remaining := 0.0
	if !g.RecordQuota(quota.Snapshot{ProviderNodeID: a.NodeID, ConnectionID: a.CredentialID, ModelRef: a.ExternalModel, WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: a.ID, Remaining: &remaining, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader}, nil) {
		t.Fatal("snapshot rejected")
	}
	if g.Usable(b, time.Now()) {
		t.Fatal("shared operation quota did not apply")
	}
	newSubject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v2")
	newConstraint := constraint
	newConstraint.Subject = newSubject
	newIndex, err := NewQuotaSubjectIndex([]kernel.Route{a, b}, []QuotaSubjectBinding{{RouteID: "a", Constraint: newConstraint}, {RouteID: "b", Constraint: newConstraint}})
	if err != nil {
		t.Fatal(err)
	}
	g.SetQuotaSubjects(newIndex)
	if !g.Usable(b, time.Now()) {
		t.Fatal("new subject generation inherited old shared evidence")
	}
}

func TestSharedQuotaPersistenceFailure(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily.v1"}
	remaining := 0.0
	snapshot := quota.Snapshot{ProviderNodeID: "node", ConnectionID: "one", ModelRef: "m", WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: "route-a", Remaining: &remaining, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader}
	sink := &quotaSnapshotMemorySink{saved: map[string]quota.Snapshot{}, updates: make(chan quota.Snapshot, 1)}
	queue := NewQuotaSnapshotQueue(sink, 1, nil)
	if !queue.Enqueue(snapshot) {
		t.Fatal("shared snapshot was not queued")
	}
	if err := queue.ResetConnection("one", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	queue.mu.Lock()
	_, retained := queue.pending[snapshot.Identity()]
	queue.mu.Unlock()
	if !retained {
		t.Fatal("member refresh discarded the independent shared budget")
	}
	queue.Close()
}
