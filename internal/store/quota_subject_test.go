package store

import (
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/quota"
)

func TestSharedQuotaPersistenceUsesTypedOwnership(t *testing.T) {
	path := t.TempDir() + "/shared-quota.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/shared", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
	remaining := 0.0
	localRetry := time.Now().Add(time.Minute)
	want := quota.Snapshot{ProviderNodeID: "node", ConnectionID: "one", ModelRef: "m", WindowName: "daily", Generation: subject.Generation, Constraint: &constraint, OriginRouteID: "route-a", Remaining: &remaining, LocalRetryAt: &localRetry, ObservedAt: time.Now(), Authority: quota.AuthorityResponseHeader, Source: "response_header"}
	if err := s.SaveQuotaSnapshot(want); err != nil {
		t.Fatal(err)
	}
	newer := want
	newer.ProviderNodeID, newer.ConnectionID, newer.ModelRef, newer.OriginRouteID = "node-new", "two", "model-new", "route-b"
	newer.ObservedAt = want.ObservedAt.Add(time.Second)
	if err := s.SaveQuotaSnapshot(newer); err != nil {
		t.Fatal(err)
	}
	got, err := s.QuotaSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Constraint == nil || *got[0].Constraint != constraint || got[0].OriginRouteID != newer.OriginRouteID || got[0].ProviderNodeID != newer.ProviderNodeID || got[0].ConnectionID != newer.ConnectionID || got[0].ModelRef != newer.ModelRef {
		t.Fatalf("shared snapshot round trip: %#v", got)
	}
	if got[0].LocalRetryAt == nil || !got[0].LocalRetryAt.Equal(localRetry) {
		t.Fatalf("local retry provenance lost: %#v", got[0])
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err = s.QuotaSnapshots()
	if err != nil || len(got) != 1 || got[0].OriginRouteID != newer.OriginRouteID || got[0].LocalRetryAt == nil {
		t.Fatalf("shared snapshot did not survive reopen: %#v err=%v", got, err)
	}
}
