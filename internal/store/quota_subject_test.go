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

func TestQuotaMetadataPartialMergeIsConsistentAcrossScopesAndReopen(t *testing.T) {
	zero, positive := 0.0, 5.0
	at := time.Now().UTC()
	future := at.Add(time.Hour)
	local := at.Add(time.Minute)
	cases := []struct {
		name       string
		current    quota.Snapshot
		incoming   quota.Snapshot
		wantEffect quota.RoutingEffect
		wantLocal  *time.Time
		wantUsable bool
	}{
		{"enforce to observe", quota.Snapshot{Remaining: &zero, ResetAt: &future}, quota.Snapshot{RoutingEffect: quota.RoutingEffectObserve}, quota.RoutingEffectObserve, nil, true},
		{"observe to default enforce", quota.Snapshot{Remaining: &zero, ResetAt: &future, RoutingEffect: quota.RoutingEffectObserve}, quota.Snapshot{}, quota.RoutingEffect(""), nil, false},
		{"explicit local deadline", quota.Snapshot{Remaining: &positive}, quota.Snapshot{LocalRetryAt: &local}, quota.RoutingEffect(""), &local, true},
		{"absent local deadline preserves old", quota.Snapshot{Remaining: &zero, LocalRetryAt: &local}, quota.Snapshot{}, quota.RoutingEffect(""), &local, false},
		{"positive measurement clears local exhaustion", quota.Snapshot{Remaining: &zero, LocalRetryAt: &local}, quota.Snapshot{Remaining: &positive}, quota.RoutingEffect(""), nil, true},
	}
	scopes := []struct {
		name string
		init func(quota.Snapshot) quota.Snapshot
	}{
		{"origin", func(s quota.Snapshot) quota.Snapshot { return s }},
		{"operation", func(s quota.Snapshot) quota.Snapshot {
			s.OperationRef = extensions.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}
			return s
		}},
		{"shared", func(s quota.Snapshot) quota.Snapshot {
			subject, _ := quota.NewSubject(quota.SubjectNetwork, "test/partial", "v1")
			constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
			s.Constraint, s.OriginRouteID, s.Generation = &constraint, "route-a", subject.Generation
			return s
		}},
	}
	for _, scope := range scopes {
		for _, tc := range cases {
			t.Run(scope.name+"/"+tc.name, func(t *testing.T) {
				path := t.TempDir() + "/quota.db"
				s, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				current := scope.init(tc.current)
				current.ProviderNodeID, current.ConnectionID, current.ModelRef, current.WindowName = "node", "connection", "model", "daily"
				current.ObservedAt = at
				incoming := scope.init(tc.incoming)
				incoming.ProviderNodeID, incoming.ConnectionID, incoming.ModelRef, incoming.WindowName = "node", "connection", "model", "daily"
				incoming.ObservedAt = at.Add(time.Second)
				if err := s.SaveQuotaSnapshot(current); err != nil {
					t.Fatal(err)
				}
				memory := quota.MergeSnapshot(current, incoming)
				if err := s.SaveQuotaSnapshot(incoming); err != nil {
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
				if err != nil || len(rows) != 1 {
					t.Fatalf("rows=%#v err=%v", rows, err)
				}
				got := rows[0]
				if got.RoutingEffect != tc.wantEffect || got.Usable(at) != tc.wantUsable || memory.Usable(at) != tc.wantUsable {
					t.Fatalf("memory=%#v stored=%#v", memory, got)
				}
				if tc.wantLocal == nil && got.LocalRetryAt != nil {
					t.Fatalf("unexpected local retry=%v", got.LocalRetryAt)
				}
				if tc.wantLocal != nil && (got.LocalRetryAt == nil || !got.LocalRetryAt.Equal(*tc.wantLocal)) {
					t.Fatalf("local retry=%v want=%v", got.LocalRetryAt, *tc.wantLocal)
				}
			})
		}
	}
}
