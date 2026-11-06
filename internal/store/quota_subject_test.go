package store

import (
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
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

func TestQuotaUpsertsDoNotResurrectExpiredResetAfterReopen(t *testing.T) {
	path := t.TempDir() + "/quota-reset.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	observedAt := time.Now()
	expired := observedAt.Add(-time.Minute)
	first := quota.Snapshot{ProviderNodeID: "node", ConnectionID: "connection", ModelRef: "model", WindowName: "daily", Generation: "g", Remaining: &zero, ResetAt: &expired, ObservedAt: observedAt.Add(-time.Second), Authority: quota.AuthorityResponseHeader, Source: "response_header"}
	if err := s.SaveQuotaSnapshot(first); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ObservedAt = observedAt
	second.ResetAt = nil
	second.LocalRetryAt = quota.LocalRetryAtFor(observedAt)
	if err := s.SaveQuotaSnapshot(second); err != nil {
		t.Fatal(err)
	}
	partial := second
	partial.ObservedAt = observedAt.Add(2 * time.Second)
	partial.Remaining = nil
	partial.ResetAt = nil
	partial.LocalRetryAt = nil
	if err := s.SaveQuotaSnapshot(partial); err != nil {
		t.Fatal(err)
	}
	op := extensions.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}
	operation := first
	operation.ProviderNodeID, operation.ConnectionID, operation.ModelRef, operation.OperationRef = "op-node", "op-connection", "op-model", op
	if err := s.SaveQuotaSnapshot(operation); err != nil {
		t.Fatal(err)
	}
	operationMeasured := operation
	operationMeasured.ObservedAt = observedAt
	operationMeasured.ResetAt = nil
	operationMeasured.LocalRetryAt = quota.LocalRetryAtFor(observedAt)
	if err := s.SaveQuotaSnapshot(operationMeasured); err != nil {
		t.Fatal(err)
	}
	operationPartial := operationMeasured
	operationPartial.ObservedAt = observedAt.Add(2 * time.Second)
	operationPartial.Remaining = nil
	operationPartial.ResetAt = nil
	operationPartial.LocalRetryAt = nil
	if err := s.SaveQuotaSnapshot(operationPartial); err != nil {
		t.Fatal(err)
	}
	sharedSubject, _ := quota.NewSubject(quota.SubjectNetwork, "test/reset", "v1")
	constraint := quota.ConstraintRef{Subject: sharedSubject, Group: "daily"}
	sharedFirst := first
	sharedFirst.ProviderNodeID, sharedFirst.ConnectionID, sharedFirst.ModelRef = "shared-node", "one", "m"
	sharedFirst.Constraint, sharedFirst.OriginRouteID, sharedFirst.Generation = &constraint, "route-a", sharedSubject.Generation
	if err := s.SaveQuotaSnapshot(sharedFirst); err != nil {
		t.Fatal(err)
	}
	sharedSecond := sharedFirst
	sharedSecond.ObservedAt = observedAt
	sharedSecond.ResetAt = nil
	sharedSecond.LocalRetryAt = quota.LocalRetryAtFor(observedAt)
	sharedSecond.OriginRouteID = "route-b"
	if err := s.SaveQuotaSnapshot(sharedSecond); err != nil {
		t.Fatal(err)
	}
	sharedPartial := sharedSecond
	sharedPartial.ObservedAt = observedAt.Add(2 * time.Second)
	sharedPartial.Remaining = nil
	sharedPartial.ResetAt = nil
	sharedPartial.LocalRetryAt = nil
	if err := s.SaveQuotaSnapshot(sharedPartial); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.QuotaSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("quota rows=%#v", rows)
	}
	for _, row := range rows {
		if row.ResetAt != nil || row.LocalRetryAt == nil || !row.Exhausted(observedAt) {
			t.Fatalf("stale reset/local retry persistence=%#v", row)
		}
		if row.OperationRef != (extensions.Ref{}) && row.OperationRef != op {
			t.Fatalf("operation identity changed: %#v", row.OperationRef)
		}
	}
}
