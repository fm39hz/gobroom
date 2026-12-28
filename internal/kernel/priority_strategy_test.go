package kernel

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/normalize"
)

func TestPriorityFallbackPlansAscendingWithoutMutatingMembers(t *testing.T) {
	members := []MemberRef{
		{ID: "last", Priority: 20},
		{ID: "first", Priority: 0},
		{ID: "second", Priority: 10},
	}
	original := slices.Clone(members)
	want := []MemberRef{original[1], original[2], original[0]}
	got := (PriorityFallback{}).Plan("model", members, nil)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(members, original) {
		t.Fatalf("planning changed configured members: %#v", members)
	}
}

type prioritySessionGate struct{}

func (prioritySessionGate) Usable(route Route, _ time.Time) bool {
	return route.ID != "blocked"
}

func (prioritySessionGate) RankRoutesForSession(routes []Route, _ time.Time, _ string, session string) []Route {
	for index, route := range routes {
		if route.ID == session && route.SessionOperationRef.ID == string(normalize.OperationChatGenerate) {
			routes[0], routes[index] = routes[index], routes[0]
			break
		}
	}
	return routes
}

func TestPriorityPlanRanksUsablePeersWithinTiers(t *testing.T) {
	k := Kernel{Scheduler: NewScheduler(prioritySessionGate{})}
	node := ModelNode{Strategy: StrategyPriorityFallback, Kind: ModelCombo}
	snapshot := Snapshot{
		Routes: map[string]Route{
			"first":   {ID: "first", Enabled: true, CredentialID: "explicit"},
			"blocked": {ID: "blocked", Enabled: true, CredentialID: "blocked"},
			"sticky":  {ID: "sticky", Enabled: true},
			"later":   {ID: "later", Enabled: true, CredentialID: "later"},
		},
		RouteGroups: map[string][]string{"group": {"sticky"}},
	}
	members := []MemberRef{
		{Kind: MemberRoute, ID: "first"},
		{Kind: MemberModel, ID: "nested"},
		{Kind: MemberRoute, ID: "blocked"},
		{Kind: MemberRouteGroup, ID: "group"},
		{Kind: MemberRoute, ID: "later", Priority: 1},
	}
	original := slices.Clone(members)
	for _, tc := range []struct {
		preferred string
		want      []string
	}{
		{"", []string{"group", "nested", "first", "blocked", "later"}},
		{"blocked", []string{"group", "nested", "first", "blocked", "later"}},
		{"later", []string{"group", "nested", "first", "blocked", "later"}},
		{"explicit", []string{"first", "nested", "group", "blocked", "later"}},
	} {
		req := NormalizedRequest{Operation: normalize.OperationChatGenerate, OperationContractVersion: 1}
		req.Session.ID = "sticky"
		req.Transport.PreferredConnectionID = tc.preferred
		got := k.priorityPlan(snapshot, node, req, members)
		var ids []string
		for _, member := range got {
			ids = append(ids, member.ID)
		}
		if !slices.Equal(ids, tc.want) || !reflect.DeepEqual(members, original) {
			t.Errorf("preferred %q: got %v, want %v, members %v", tc.preferred, ids, tc.want, members)
		}
	}
}

func TestPriorityFallbackPreservesConfiguredOrderWithinTies(t *testing.T) {
	members := []MemberRef{
		{ID: "z", Priority: 2},
		{ID: "b", Priority: 1},
		{ID: "a", Priority: 1},
		{ID: "y", Priority: 2},
	}
	want := []MemberRef{members[1], members[2], members[0], members[3]}
	got := (PriorityFallback{}).Plan("model", members, nil)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %#v, want %#v", got, want)
	}
}
