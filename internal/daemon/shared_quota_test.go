package daemon

import (
	"errors"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/quota"
	runtimehealth "github.com/fm39hz/gobroom/internal/runtime"
	"github.com/fm39hz/gobroom/internal/store"
)

func TestConfiguredQuotaGroupSurvivesTemporaryNoRoutes(t *testing.T) {
	cfg := netpolicy.Config{QuotaGroups: []netpolicy.QuotaGroup{{ID: "office", Generation: "v1", Budget: "daily", Connections: []string{"connection"}}}}
	connections := []store.ConnectionRecord{{ID: "connection"}}
	index, err := quotaSubjectIndexForConfig(cfg, nil, connections, "db:test")
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "db:test/office", "v1")
	if !index.Contains(quota.ConstraintRef{Subject: subject, Group: "daily"}) {
		t.Fatal("configured shared constraint was lost while its connection had no routable model")
	}
}

func TestQuotaReloadRollbackRestoresIndexAndEvidence(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	oldRoute := kernel.Route{ID: "old", NodeID: "node", CredentialID: "one", ExternalModel: "m", HealthGeneration: kernel.RouteHealthGeneration{Provider: "p", Connection: "one", Model: "m"}}
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "db:test/office", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
	oldIndex, err := runtimehealth.NewQuotaSubjectIndexWithAdmittedConstraints([]kernel.Route{oldRoute}, []runtimehealth.QuotaSubjectBinding{{RouteID: oldRoute.ID, Constraint: constraint}}, []quota.ConstraintRef{constraint})
	if err != nil {
		t.Fatal(err)
	}
	policy := runtimehealth.NewPolicyGate()
	policy.SetQuotaSubjects(oldIndex)
	policy.SetGenerations(map[string]kernel.Route{oldRoute.ID: oldRoute})
	zero := 0.0
	reset := time.Now().Add(time.Hour)
	if !policy.RecordQuota(quota.Snapshot{WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: oldRoute.ID, Remaining: &zero, ResetAt: &reset, ObservedAt: time.Now()}, nil) {
		t.Fatal("old evidence rejected")
	}
	d := &Daemon{store: s, policy: policy}
	newRoute := oldRoute
	newRoute.ID = "new"
	newSubject, _ := quota.NewSubject(quota.SubjectNetwork, "db:test/office", "v2")
	newConstraint := constraint
	newConstraint.Subject = newSubject
	newIndex, err := runtimehealth.NewQuotaSubjectIndexWithAdmittedConstraints([]kernel.Route{newRoute}, []runtimehealth.QuotaSubjectBinding{{RouteID: newRoute.ID, Constraint: newConstraint}}, []quota.ConstraintRef{newConstraint})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.applyQuotaServingTransition(kernel.Snapshot{Routes: map[string]kernel.Route{oldRoute.ID: oldRoute}}, kernel.Snapshot{Routes: map[string]kernel.Route{newRoute.ID: newRoute}}, newIndex, func() error { return errors.New("publish failed") }); err == nil {
		t.Fatal("publish failure was not returned")
	}
	state := policy.CaptureQuotaState()
	if state.Subjects != oldIndex || len(state.Quotas) != 1 || policy.Usable(oldRoute, time.Now()) {
		t.Fatal("failed reload did not restore prior quota policy state")
	}
}
