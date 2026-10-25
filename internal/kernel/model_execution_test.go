package kernel

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestModelExecutionDataSnapshotAndRequestOwnership(t *testing.T) {
	route := Route{ID: "private-route", ExecutionData: []extensions.ModelExecutionValue{{TypeRef: extensions.Ref{Kind: extensions.ModelExecutionKind, ID: "native-config", ContractVersion: 1}, Value: json.RawMessage(`{"private":"native-marker"}`)}}}
	snapshot, err := BuildSnapshot(SnapshotInput{Routes: []Route{route}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	route.ExecutionData[0].Value[0] = '!'
	if !json.Valid(snapshot.Routes[route.ID].ExecutionData[0].Value) {
		t.Fatal("builder retained caller native bytes")
	}
	store, err := NewSnapshotStore(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	value := snapshot.Routes[route.ID]
	value.ExecutionData[0].Value[0] = '!'
	active := store.Load()
	if !json.Valid(active.Routes[route.ID].ExecutionData[0].Value) {
		t.Fatal("published snapshot retained caller native bytes")
	}
	for _, member := range []MemberRef{{Kind: MemberRoute, ID: route.ID}, {Kind: MemberRouteGroup, ID: route.ID}} {
		resolved := resolveRouteMember(active, member)
		if len(resolved) != 1 {
			t.Fatalf("route resolution failed: %#v", resolved)
		}
		resolved[0].ExecutionData[0].Value[0] = '!'
		if !json.Valid(store.Load().Routes[route.ID].ExecutionData[0].Value) {
			t.Fatal("module candidate aliases active snapshot")
		}
	}
	encoded, err := json.Marshal(active.Routes[route.ID])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("native-marker")) || bytes.Contains(encoded, []byte("native-config")) {
		t.Fatal("private native data leaked in route JSON")
	}
	next, err := BuildSnapshot(SnapshotInput{Routes: []Route{active.Routes[route.ID]}}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(next); err != nil {
		t.Fatal(err)
	}
	nextRoute := next.Routes[route.ID]
	nextRoute.ExecutionData[0].Value[0] = '!'
	if !json.Valid(store.Load().Routes[route.ID].ExecutionData[0].Value) {
		t.Fatal("reload retained mutable caller native bytes")
	}
}
