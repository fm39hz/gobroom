package store

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fm39hz/gobroom/internal/netpolicy"
)

func privateNetworkFixture(connectionID string) netpolicy.Config {
	return netpolicy.Config{
		Profiles: []netpolicy.Profile{
			{ID: "private-proxy", Name: "Private", Transport: netpolicy.HTTPProxyTransportRef, Options: json.RawMessage(`{"credential":"store-private-marker"}`), Enabled: true},
			{ID: "spare", Name: "Unassigned private profile", Transport: netpolicy.HTTPProxyTransportRef, Options: json.RawMessage(`{"token":"spare-private-marker"}`)},
		},
		Assignments: map[string]string{connectionID: "private-proxy"},
	}
}

func TestDeleteProviderRemovesCascadingNetworkAssignments(t *testing.T) {
	s, connection := newCredentialRevisionFixture(t)
	defer s.Close()
	second, err := s.CreateConnection(CreateConnectionInput{ProviderNodeID: connection.ProviderNodeID, Name: "second", CredentialType: "api_key", Secret: "second-key"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := privateNetworkFixture(connection.ID)
	cfg.Assignments[second.ID] = "private-proxy"
	saved, err := s.CompareAndSwapNetworkConfig(t.Context(), 0, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProviderNode(connection.ProviderNodeID); err != nil {
		t.Fatal(err)
	}
	after, err := s.NetworkConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Assignments) != 0 || !reflect.DeepEqual(after.Profiles, saved.Profiles) || after.Revision != saved.Revision+1 {
		t.Fatal("provider deletion must atomically clear all child assignments and preserve private profiles")
	}
	if _, err := s.CompareAndSwapNetworkConfig(t.Context(), after.Revision, after); err != nil {
		t.Fatalf("provider deletion left unusable network configuration: %v", err)
	}
}

func requireNetworkConfig(t *testing.T, s *Store, want netpolicy.Config) {
	t.Helper()
	got, err := s.NetworkConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("private network config differs at revision %d (wanted %d)", got.Revision, want.Revision)
	}
}

func TestNetworkConfigDefaultRoundTripReopenAndOwnership(t *testing.T) {
	path := t.TempDir() + "/network.db"
	s, connection := openCredentialRevisionFixture(t, path)
	t.Cleanup(func() { _ = s.Close() })
	initial, err := s.NetworkConfig(context.Background())
	if err != nil || initial.Revision != 0 || len(initial.Profiles) != 0 || len(initial.Assignments) != 0 {
		t.Fatalf("default config revision=%d error=%v", initial.Revision, err)
	}
	cfg := privateNetworkFixture(connection.ID)
	// Only expected controls CAS; an imported private revision cannot rewind or jump it.
	cfg.Revision = 99
	saved, err := s.CompareAndSwapNetworkConfig(context.Background(), 0, cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := privateNetworkFixture(connection.ID)
	want.Revision = 1
	if !reflect.DeepEqual(saved, want) {
		t.Fatal("CAS did not return owned configuration at revision 1")
	}
	cfg.Profiles[0].Options[0] = '['
	cfg.Assignments[connection.ID] = "spare"
	saved.Profiles[0].Options[0] = '['
	saved.Assignments[connection.ID] = "spare"
	requireNetworkConfig(t, s, want)
	read, err := s.NetworkConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	read.Profiles[0].Options[0] = '['
	read.Assignments[connection.ID] = "spare"
	requireNetworkConfig(t, s, want)
	raw, ok, err := s.Setting("network_config")
	if err != nil || !ok || !strings.Contains(raw, "store-private-marker") {
		t.Fatal("private config was not persisted under network_config")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	requireNetworkConfig(t, reopened, want)
	public, err := json.Marshal(want.Requirements())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "private-marker") || strings.Contains(string(public), "spare") || strings.Contains(string(public), `"options"`) {
		t.Fatal("portable requirements contain private or unreferenced profile data")
	}
}

func TestNetworkConfigCASRejectsStaleMissingRefsAndInvalidOptionsWithoutWrites(t *testing.T) {
	s, connection := newCredentialRevisionFixture(t)
	defer s.Close()
	ctx := context.Background()
	saved, err := s.CompareAndSwapNetworkConfig(ctx, 0, privateNetworkFixture(connection.ID))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		expected uint64
		edit     func(*netpolicy.Config)
	}{
		{"stale", 0, func(c *netpolicy.Config) { c.Profiles[0].Name = "stale write" }},
		{"missing connection", 1, func(c *netpolicy.Config) { c.Assignments["absent-connection"] = "private-proxy" }},
		{"missing profile", 1, func(c *netpolicy.Config) { c.Assignments[connection.ID] = "absent-profile" }},
		{"delete assigned profile", 1, func(c *netpolicy.Config) { c.Profiles = c.Profiles[1:] }},
		{"invalid options", 1, func(c *netpolicy.Config) {
			c.Profiles[0].Options = json.RawMessage(`{"token":"store-private-marker","token":2}`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidate := saved.Owned()
			tc.edit(&candidate)
			_, err := s.CompareAndSwapNetworkConfig(ctx, tc.expected, candidate)
			if err == nil {
				t.Fatal("invalid or stale network CAS accepted")
			}
			if strings.Contains(err.Error(), "store-private-marker") {
				t.Fatal("CAS error disclosed private options")
			}
			requireNetworkConfig(t, s, saved)
		})
	}
	updated := saved.Owned()
	updated.Profiles[0].Enabled = false
	next, err := s.CompareAndSwapNetworkConfig(ctx, 1, updated)
	if err != nil || next.Revision != 2 || next.Profiles[0].Enabled {
		t.Fatalf("valid disabled profile CAS revision=%d error=%v", next.Revision, err)
	}
}

func TestNetworkConfigCASConcurrentWritersHaveOneWinner(t *testing.T) {
	s, connection := newCredentialRevisionFixture(t)
	defer s.Close()
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"writer-a", "writer-b"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			cfg := privateNetworkFixture(connection.ID)
			cfg.Profiles[0].Name = name
			<-start
			_, err := s.CompareAndSwapNetworkConfig(context.Background(), 0, cfg)
			results <- err
		}(name)
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("concurrent CAS winners = %d, want 1", winners)
	}
	got, err := s.NetworkConfig(context.Background())
	if err != nil || got.Revision != 1 || len(got.Assignments) != 1 || len(got.Profiles) != 2 {
		t.Fatal("concurrent CAS left a partial configuration or incorrect revision")
	}
}

func TestNetworkConfigCASOverflowAndCancellationPreserveState(t *testing.T) {
	s, connection := newCredentialRevisionFixture(t)
	defer s.Close()
	want := privateNetworkFixture(connection.ID)
	want.Revision = math.MaxUint64
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("network_config", string(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompareAndSwapNetworkConfig(context.Background(), math.MaxUint64, privateNetworkFixture(connection.ID)); err == nil {
		t.Fatal("revision overflow accepted")
	}
	requireNetworkConfig(t, s, want)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.CompareAndSwapNetworkConfig(ctx, math.MaxUint64, want); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled CAS error = %v", err)
	}
	requireNetworkConfig(t, s, want)
}

func TestNetworkConfigRejectsCorruptPrivateSettingsSafely(t *testing.T) {
	s, _ := newCredentialRevisionFixture(t)
	defer s.Close()
	for _, raw := range []string{
		`{"profiles":["store-private-marker"]}`,
		`{"revision":0,"revision":1,"profiles":[],"assignments":{}}`,
		`{"revision":0,"profiles":[],"assignments":{}} trailing-store-private-marker`,
	} {
		if err := s.SetSetting("network_config", raw); err != nil {
			t.Fatal(err)
		}
		_, err := s.NetworkConfig(context.Background())
		if err == nil {
			t.Fatal("corrupt private configuration silently accepted")
		}
		if strings.Contains(err.Error(), "store-private-marker") {
			t.Fatal("stored configuration error disclosed private input")
		}
	}
}

func TestNetworkAssignmentReplacementInTxPreservesPrivateInventoryAndRollsBack(t *testing.T) {
	s, connection := newCredentialRevisionFixture(t)
	defer s.Close()
	ctx := context.Background()
	saved, err := s.CompareAndSwapNetworkConfig(ctx, 0, privateNetworkFixture(connection.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range []bool{false, true} {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := ReplaceNetworkAssignmentsInTx(ctx, tx, map[string]string{connection.ID: "spare"}); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			saved.Assignments[connection.ID] = "spare"
			saved.Revision++
		} else if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		requireNetworkConfig(t, s, saved)
	}
	for _, assignments := range []map[string]string{{"absent": "spare"}, {connection.ID: "absent"}} {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := ReplaceNetworkAssignmentsInTx(ctx, tx, assignments); err == nil {
			_ = tx.Rollback()
			t.Fatal("replacement accepted missing references")
		}
		// A helper failure must not leave a write even if its caller commits.
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		requireNetworkConfig(t, s, saved)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceNetworkAssignmentsInTx(ctx, tx, nil); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got, err := s.NetworkConfig(ctx)
	if err != nil || got.Revision != saved.Revision+1 || len(got.Assignments) != 0 || !reflect.DeepEqual(got.Profiles, saved.Profiles) {
		t.Fatal("assignment clear did not preserve private profiles and advance revision")
	}
}

func TestRemoveConnectionNetworkAssignmentInTxIsAtomicWithDeletion(t *testing.T) {
	s, connection := newCredentialRevisionFixture(t)
	defer s.Close()
	ctx := context.Background()
	other, err := s.CreateConnection(CreateConnectionInput{ProviderNodeID: connection.ProviderNodeID, Name: "other", CredentialType: "api_key", Secret: "other-secret"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := privateNetworkFixture(connection.ID)
	cfg.Assignments[other.ID] = "spare"
	saved, err := s.CompareAndSwapNetworkConfig(ctx, 0, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range []bool{false, true} {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := RemoveConnectionNetworkAssignmentInTx(ctx, tx, connection.ID); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id=?`, connection.ID); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			delete(saved.Assignments, connection.ID)
			saved.Revision++
		} else if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		requireNetworkConfig(t, s, saved)
		var count int
		if err := s.DB.QueryRow(`SELECT count(*) FROM connections WHERE id=?`, connection.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if (!commit && count != 1) || (commit && count != 0) {
			t.Fatal("connection deletion and network cleanup were not atomic")
		}
	}
}
