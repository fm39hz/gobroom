package store

import (
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/quota"
)

func TestSharedQuotaPersistenceUsesTypedOwnership(t *testing.T) {
	s, err := Open(t.TempDir() + "/shared-quota.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily.v1"}
	remaining := 0.0
	want := quota.Snapshot{ProviderNodeID: "node", ConnectionID: "one", ModelRef: "m", WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: "route-a", Remaining: &remaining, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader, Source: "response_header"}
	if err := s.SaveQuotaSnapshot(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.QuotaSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Constraint == nil || *got[0].Constraint != constraint || got[0].OriginRouteID != want.OriginRouteID {
		t.Fatalf("shared snapshot round trip: %#v", got)
	}
}
