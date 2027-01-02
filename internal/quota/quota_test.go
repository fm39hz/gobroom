package quota

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestSnapshotValidatesSharedConstraintBeforeOperationScope(t *testing.T) {
	valid, _ := NewSubject(SubjectNetwork, "host/group", "v1")
	zero := float64(0)
	cases := []Snapshot{
		{Constraint: &ConstraintRef{Group: "daily"}, OriginRouteID: "route", Remaining: &zero},
		{Constraint: &ConstraintRef{Subject: valid, Group: "daily"}, Remaining: &zero},
		{Constraint: &ConstraintRef{Subject: valid, Group: "daily"}, OriginRouteID: "route", Generation: "v2", Remaining: &zero},
		{OperationRef: extensions.Ref{Kind: "wrong", ID: "op", ContractVersion: 1}, Remaining: &zero},
	}
	for index, snapshot := range cases {
		if snapshot.ValidateOperation() == nil {
			t.Fatalf("case %d bypassed snapshot validation", index)
		}
	}
}

func TestExpiredQuotaResetIsUsable(t *testing.T) {
	remaining := float64(0)
	reset := time.Now().Add(-time.Minute)
	s := Snapshot{Remaining: &remaining, ResetAt: &reset}
	if !s.Usable(time.Now()) {
		t.Fatal("quota should be usable after reset")
	}
}

func TestSnapshotMarshalsEvidenceWithoutConfigFingerprint(t *testing.T) {
	snapshot := Snapshot{ProviderNodeID: "provider", ConnectionID: "connection", ModelRef: "model", Generation: "private-generation", Authority: AuthorityResponseHeader, ObservedAt: time.Now().UTC()}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"authority":"response_header"`) || !strings.Contains(string(encoded), `"observedAt"`) || strings.Contains(string(encoded), "private-generation") {
		t.Fatalf("quota evidence serialization=%s", encoded)
	}
	var decoded Snapshot
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Authority != AuthorityResponseHeader || decoded.ObservedAt.IsZero() {
		t.Fatalf("quota evidence did not round-trip: %#v err=%v", decoded, err)
	}
}

func TestActiveExhaustedQuotaIsBlocked(t *testing.T) {
	remaining := float64(0)
	reset := time.Now().Add(time.Minute)
	s := Snapshot{Remaining: &remaining, ResetAt: &reset}
	if s.Usable(time.Now()) {
		t.Fatal("active exhausted quota should be blocked")
	}
}

func TestObservedZeroBalanceDoesNotActAsRoutingEntitlement(t *testing.T) {
	remaining := float64(0)
	reset := time.Now().Add(time.Hour)
	snapshot := Snapshot{Remaining: &remaining, ResetAt: &reset, RoutingEffect: RoutingEffectObserve}
	if snapshot.Exhausted(time.Now()) || !snapshot.Usable(time.Now()) {
		t.Fatal("an observed billing balance must not be treated as an exhausted hard quota")
	}
}

func TestEnforcedAttemptEvidenceOverridesAdvisoryQuotaSource(t *testing.T) {
	zero := float64(0)
	at := time.Now()
	observed := Snapshot{Remaining: &zero, RoutingEffect: RoutingEffectObserve, Authority: AuthorityQuotaAPI, ObservedAt: at.Add(-time.Second)}
	attempt := Snapshot{Remaining: &zero, Authority: AuthorityResponseHeader, ObservedAt: at}
	merged := MergeSnapshot(observed, attempt)
	if merged.RoutingEffect == RoutingEffectObserve || !merged.Exhausted(time.Now()) {
		t.Fatalf("advisory report suppressed an exhausted limit observed on a real attempt: %#v", merged)
	}
}

func TestMergeSnapshotPrefersNewerObservationBeforeAuthority(t *testing.T) {
	newer := time.Now()
	older := newer.Add(-time.Second)
	remainingZero := float64(0)
	remainingFull := float64(10)
	current := Snapshot{Remaining: &remainingFull, Authority: AuthorityQuotaAPI, ObservedAt: older, Source: "http-json-quota"}
	incoming := Snapshot{Remaining: &remainingZero, Authority: AuthorityResponseHeader, ObservedAt: newer, Source: "response_header"}
	merged := MergeSnapshot(current, incoming)
	if merged.Remaining == nil || *merged.Remaining != 0 || merged.Source != "response_header" {
		t.Fatalf("newer response evidence lost to stale quota API snapshot: %#v", merged)
	}

	stale := Snapshot{Remaining: &remainingFull, Authority: AuthorityQuotaAPI, ObservedAt: older, Source: "http-json-quota"}
	if got := MergeSnapshot(merged, stale); got.Remaining == nil || *got.Remaining != 0 || got.Source != "response_header" {
		t.Fatalf("older quota API evidence overwrote newer response: %#v", got)
	}
}

func TestMergeSnapshotUsesAuthorityForEqualObservationTime(t *testing.T) {
	at := time.Now()
	remainingZero := float64(0)
	remainingFull := float64(10)
	api := Snapshot{Remaining: &remainingFull, Authority: AuthorityQuotaAPI, ObservedAt: at, Source: "http-json-quota"}
	header := Snapshot{Remaining: &remainingZero, Authority: AuthorityResponseHeader, ObservedAt: at, Source: "response_header"}
	if got := MergeSnapshot(api, header); got.Remaining == nil || *got.Remaining != 0 {
		t.Fatalf("response-header authority did not win equal-time conflict: %#v", got)
	}
	if got := MergeSnapshot(header, api); got.Remaining == nil || *got.Remaining != 0 {
		t.Fatalf("low-authority quota API overwrote equal-time response: %#v", got)
	}
}

func TestMergeSnapshotPreservesKnownFieldsWhenNewerEvidenceOmitsThem(t *testing.T) {
	zero := float64(0)
	firstReset := time.Now().Add(time.Minute)
	secondReset := firstReset.Add(time.Minute)
	current := Snapshot{Remaining: &zero, ResetAt: &firstReset, Authority: AuthorityQuotaAPI, ObservedAt: firstReset.Add(-time.Minute)}
	incoming := Snapshot{ResetAt: &secondReset, Authority: AuthorityResponseHeader, ObservedAt: firstReset}
	merged := MergeSnapshot(current, incoming)
	if merged.Remaining == nil || *merged.Remaining != 0 || merged.ResetAt == nil || !merged.ResetAt.Equal(secondReset) {
		t.Fatalf("newer partial evidence erased a known blocking field: %#v", merged)
	}
}

func TestMergeSnapshotClearsExpiredResetForMeasuredUnknownExhaustion(t *testing.T) {
	zero := 0.0
	observedAt := time.Now()
	expired := observedAt.Add(-time.Minute)
	current := Snapshot{Remaining: &zero, ResetAt: &expired, ObservedAt: observedAt.Add(-time.Second), Authority: AuthorityResponseHeader}
	incoming := Snapshot{Remaining: &zero, ObservedAt: observedAt, Authority: AuthorityResponseHeader}
	merged := MergeSnapshot(current, incoming)
	if merged.ResetAt != nil || merged.LocalRetryAt == nil || !merged.LocalRetryAt.After(observedAt) || !merged.Exhausted(observedAt) {
		t.Fatalf("expired upstream reset was retained or local retry missing: %#v", merged)
	}
}

func TestMergeSnapshotPreservesFutureResetForPartialEvidence(t *testing.T) {
	observedAt := time.Now()
	future := observedAt.Add(time.Hour)
	zero := 0.0
	current := Snapshot{Remaining: &zero, ResetAt: &future, ObservedAt: observedAt.Add(-time.Second), Authority: AuthorityResponseHeader}
	incoming := Snapshot{ObservedAt: observedAt, Authority: AuthorityResponseHeader}
	merged := MergeSnapshot(current, incoming)
	if merged.ResetAt == nil || !merged.ResetAt.Equal(future) || merged.LocalRetryAt != nil {
		t.Fatalf("future authoritative reset was shortened by partial evidence: %#v", merged)
	}
}

func TestMergeSnapshotPreservesFieldPresenceAndLocalDeadline(t *testing.T) {
	zero, positive := 0.0, 5.0
	at := time.Now()
	local := at.Add(time.Minute)
	cases := []struct {
		name              string
		current, incoming Snapshot
		wantRemaining     float64
		wantLocal         *time.Time
	}{
		{name: "partial does not extend local retry", current: Snapshot{Remaining: &zero, LocalRetryAt: &local, ObservedAt: at.Add(-time.Second)}, incoming: Snapshot{ObservedAt: at}, wantRemaining: 0, wantLocal: &local},
		{name: "positive measurement clears local exhaustion", current: Snapshot{Remaining: &zero, LocalRetryAt: &local, ObservedAt: at.Add(-time.Second)}, incoming: Snapshot{Remaining: &positive, ObservedAt: at}, wantRemaining: 5, wantLocal: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			merged := MergeSnapshot(tc.current, tc.incoming)
			if merged.Remaining == nil || *merged.Remaining != tc.wantRemaining {
				t.Fatalf("remaining=%#v", merged)
			}
			if tc.wantLocal == nil && merged.LocalRetryAt != nil {
				t.Fatalf("unexpected local retry=%v", merged.LocalRetryAt)
			}
			if tc.wantLocal != nil && (merged.LocalRetryAt == nil || !merged.LocalRetryAt.Equal(*tc.wantLocal)) {
				t.Fatalf("local retry=%#v want=%v", merged.LocalRetryAt, *tc.wantLocal)
			}
		})
	}
}

func TestMergeSnapshotPreservesPartialPolicyFieldsIndependently(t *testing.T) {
	zero, positive := 0.0, 5.0
	at := time.Now()
	future := at.Add(time.Hour)
	local := at.Add(time.Minute)
	cases := []struct {
		name       string
		current    Snapshot
		incoming   Snapshot
		wantEffect RoutingEffect
		wantLocal  *time.Time
		wantUsable bool
	}{
		{"enforce to observe", Snapshot{Remaining: &zero, ResetAt: &future}, Snapshot{ObservedAt: at, RoutingEffect: RoutingEffectObserve}, RoutingEffectObserve, nil, true},
		{"observe to default enforce", Snapshot{Remaining: &zero, ResetAt: &future, RoutingEffect: RoutingEffectObserve}, Snapshot{ObservedAt: at}, RoutingEffect(""), nil, false},
		{"explicit local deadline", Snapshot{Remaining: &positive}, Snapshot{ObservedAt: at, LocalRetryAt: &local}, RoutingEffect(""), &local, true},
		{"absent local deadline preserves old", Snapshot{Remaining: &zero, LocalRetryAt: &local}, Snapshot{ObservedAt: at}, RoutingEffect(""), &local, false},
		{"positive measurement clears local exhaustion", Snapshot{Remaining: &zero, LocalRetryAt: &local}, Snapshot{ObservedAt: at, Remaining: &positive}, RoutingEffect(""), nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeSnapshot(tc.current, tc.incoming)
			if got.RoutingEffect != tc.wantEffect || got.Usable(at) != tc.wantUsable {
				t.Fatalf("effect=%q usable=%v snapshot=%#v", got.RoutingEffect, got.Usable(at), got)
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
