package runtime

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/quota"
)

func TestSharedQuotaLifecycle(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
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

func TestSharedQuotaMatchesOnlyConfiguredBudgetWindow(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared-window", "v1")
	daily := quota.ConstraintRef{Subject: subject, Group: "daily"}
	weekly := quota.ConstraintRef{Subject: subject, Group: "weekly"}
	a := kernel.Route{ID: "a", NodeID: "node", CredentialID: "one", ExternalModel: "m", HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "m"}}
	b := a
	b.ID, b.CredentialID = "b", "two"
	index, err := NewQuotaSubjectIndex([]kernel.Route{a, b}, []QuotaSubjectBinding{{RouteID: "a", Constraint: daily}, {RouteID: "b", Constraint: daily}, {RouteID: "a", Constraint: weekly}, {RouteID: "b", Constraint: weekly}})
	if err != nil {
		t.Fatal(err)
	}
	g := NewPolicyGate()
	g.SetQuotaSubjects(index)
	zero := 0.0
	reset := time.Now().Add(time.Hour)
	g.ObserveOutcome(a, kernel.ClassifiedOutcome{Scope: kernel.ScopeRoute, Limits: []kernel.LimitWindow{{Name: "daily", Remaining: &zero, ResetAt: &reset, Source: kernel.EvidenceResponseHeader}}})
	if g.Usable(b, time.Now()) {
		t.Fatal("matching daily budget did not suppress sibling")
	}
	// A nonmatching window must remain origin-scoped and must not suppress b.
	g = NewPolicyGate()
	g.SetQuotaSubjects(index)
	g.ObserveOutcome(a, kernel.ClassifiedOutcome{Scope: kernel.ScopeRoute, Limits: []kernel.LimitWindow{{Name: "burst", Remaining: &zero, ResetAt: &reset, Source: kernel.EvidenceResponseHeader}}})
	if !g.Usable(b, time.Now()) {
		t.Fatal("nonmatching burst window was promoted to shared budget")
	}
}

func TestSharedQuotaPreservesMeasuredOperationScope(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared-operation", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
	a := kernel.Route{ID: "a", NodeID: "node", CredentialID: "one", ExternalModel: "m", SessionOperationRef: extensions.Ref{Kind: "operation", ID: "generate", ContractVersion: 1}, HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "m"}}
	b := a
	b.ID, b.SessionOperationRef = "b", extensions.Ref{Kind: "operation", ID: "status", ContractVersion: 1}
	index, err := NewQuotaSubjectIndex([]kernel.Route{a, b}, []QuotaSubjectBinding{{RouteID: "a", Constraint: constraint}, {RouteID: "b", Constraint: constraint}})
	if err != nil {
		t.Fatal(err)
	}
	g := NewPolicyGate()
	g.SetQuotaSubjects(index)
	zero := 0.0
	reset := time.Now().Add(time.Hour)
	if !g.RecordQuota(quota.Snapshot{ProviderNodeID: a.NodeID, ConnectionID: a.CredentialID, ModelRef: a.ExternalModel, WindowName: "daily", OperationRef: a.SessionOperationRef, Generation: subject.Generation, Constraint: &constraint, OriginRouteID: a.ID, Remaining: &zero, ResetAt: &reset, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader}, nil) {
		t.Fatal("operation evidence rejected")
	}
	if g.Usable(a, time.Now()) {
		t.Fatal("measured generate operation was not blocked")
	}
	if !g.Usable(b, time.Now()) {
		t.Fatal("unrelated status operation was blocked")
	}
}

func TestObserveOutcomeWithoutSubjectIndexRemainsOriginScoped(t *testing.T) {
	g := NewPolicyGate()
	route := kernel.Route{ID: "route", NodeID: "node", CredentialID: "connection", ExternalModel: "model"}
	zero := 0.0
	g.ObserveOutcome(route, kernel.ClassifiedOutcome{Scope: kernel.ScopeRoute, Limits: []kernel.LimitWindow{{Name: "daily", Remaining: &zero, Source: kernel.EvidenceResponseHeader}}})
	if g.Usable(route, time.Now()) {
		t.Fatal("origin-scoped limit was not recorded without a subject index")
	}
}

func TestSharedQuotaUnknownResetUsesBoundedLocalRetry(t *testing.T) {
	zero := 0.0
	at := time.Now()
	local := at.Add(time.Minute)
	snapshot := quota.Snapshot{Remaining: &zero, ObservedAt: at, LocalRetryAt: &local}
	if !snapshot.Exhausted(at) || snapshot.Exhausted(local.Add(time.Second)) {
		t.Fatal("unknown reset did not use bounded local retry")
	}
	if snapshot.ResetAt != nil {
		t.Fatal("local retry was fabricated as provider reset")
	}
}

func TestSharedQuotaRejectsForeignNewObservationButAcceptsAdmittedReplay(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared-claims", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
	a := kernel.Route{ID: "a", NodeID: "node", CredentialID: "one", ExternalModel: "m", HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "m"}}
	b := a
	b.ID, b.CredentialID = "b", "two"
	index, err := NewQuotaSubjectIndex([]kernel.Route{a, b}, []QuotaSubjectBinding{{RouteID: "a", Constraint: constraint}, {RouteID: "b", Constraint: constraint}})
	if err != nil {
		t.Fatal(err)
	}
	g := NewPolicyGate()
	g.SetQuotaSubjects(index)
	zero := 0.0
	foreign := quota.Snapshot{WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: "foreign", Remaining: &zero, ObservedAt: time.Now()}
	if g.RecordQuota(foreign, nil) {
		t.Fatal("foreign new origin claimed an admitted shared budget")
	}
	if !g.ReplayQuota(foreign, nil) {
		t.Fatal("trusted admitted replay was rejected")
	}
}

func TestSharedQuotaSpoolReplaySurvivesReportingMemberRemoval(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared-spool", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
	a := kernel.Route{ID: "a", NodeID: "node", CredentialID: "one", ExternalModel: "m", HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "m"}}
	b := a
	b.ID, b.CredentialID = "b", "two"
	index, err := NewQuotaSubjectIndexWithAdmittedConstraints([]kernel.Route{a, b}, []QuotaSubjectBinding{{RouteID: "a", Constraint: constraint}, {RouteID: "b", Constraint: constraint}}, []quota.ConstraintRef{constraint})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	reset := time.Now().Add(time.Hour)
	snapshot := quota.Snapshot{ProviderNodeID: a.NodeID, ConnectionID: a.CredentialID, ModelRef: a.ExternalModel, WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: a.ID, Remaining: &zero, ResetAt: &reset, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader}
	path := filepath.Join(t.TempDir(), "quota-spool.json")
	spool, err := OpenDurablePersistenceSpool(path, 1<<20, 8, 3)
	if err != nil {
		t.Fatal(err)
	}
	if dead, err := spool.DeferQuota(snapshot, 1, errors.New("store unavailable")); err != nil || dead {
		t.Fatalf("defer shared quota dead=%v err=%v", dead, err)
	}
	spool, err = OpenDurablePersistenceSpool(path, 1<<20, 8, 3)
	if err != nil {
		t.Fatal(err)
	}
	restored := NewPolicyGate()
	restored.SetQuotaSubjects(index)
	// Remove the reporting route from the active route set while retaining the
	// explicitly admitted constraint and sibling route.
	remainingIndex, err := NewQuotaSubjectIndexWithAdmittedConstraints([]kernel.Route{b}, []QuotaSubjectBinding{{RouteID: "b", Constraint: constraint}}, []quota.ConstraintRef{constraint})
	if err != nil {
		t.Fatal(err)
	}
	restored.SetQuotaSubjects(remainingIndex)
	due := spool.Due(time.Now().Add(time.Hour))
	if len(due) != 1 {
		t.Fatalf("spool due records=%#v", due)
	}
	queued, ok := due[0].QuotaSnapshot()
	if !ok || !restored.ReplayQuota(queued, nil) {
		t.Fatal("trusted shared spool replay was rejected")
	}
	if restored.Usable(b, time.Now()) {
		t.Fatal("retained sibling did not honor replayed shared evidence")
	}
}

func TestSharedQuotaGenerationAndRefreshIsolation(t *testing.T) {
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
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
	reset := time.Now().Add(time.Hour)
	if !g.RecordQuota(quota.Snapshot{ProviderNodeID: a.NodeID, ConnectionID: a.CredentialID, ModelRef: a.ExternalModel, WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: a.ID, Remaining: &remaining, ResetAt: &reset, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader}, nil) {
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
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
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
