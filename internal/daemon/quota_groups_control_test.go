package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/quota"
)

func quotaControlFixture(t *testing.T) (*Daemon, string) {
	t.Helper()
	d := newNetworkControlDaemon(t)
	create := func(method string, params any) string {
		t.Helper()
		response := networkControlCall(t, d, method, params)
		if !response.OK {
			t.Fatalf("%s: %s", method, response.Error)
		}
		var record struct{ ID string }
		if err := json.Unmarshal(mustJSON(t, response.Result), &record); err != nil || record.ID == "" {
			t.Fatalf("missing fixture ID: %v", err)
		}
		return record.ID
	}
	node := create("providers.create", map[string]any{"name": "quota-fixture", "prefix": "qf", "definitionID": "openai-compatible-chat", "protocol": "openai_chat", "baseUrl": "http://unused.invalid/v1"})
	connection := create("connections.create", map[string]any{"providerNodeID": node, "name": "fixture-account", "credentialType": "api_key", "secret": "fixture-only-key"})
	return d, connection
}

func TestInstalledCLIQuotaGroupRevisionWorkflow(t *testing.T) {
	if os.Getenv("GOBROOM_TEST_CLI") == "" {
		t.Skip("requires absolute installed CLI path")
	}
	TestQuotaGroupRevisionAndGenerationFences(t)
}

func TestQuotaGroupReadmissionRestoresAcceptedOwnershipEvidence(t *testing.T) {
	d, connection := quotaControlFixture(t)
	initial := quotaControlView(t, d)
	group := netpolicy.QuotaGroup{ID: "office", Generation: "v1", Budget: "daily", Connections: []string{connection}}
	create := func(revision uint64) {
		t.Helper()
		if result := networkControlCall(t, d, "network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &revision}); !result.OK {
			t.Fatalf("admit: %s", result.Error)
		}
	}
	create(initial.Revision)
	subject, err := quota.NewSubject(quota.SubjectNetwork, "db:"+d.config.DBPath+"/office", "v1")
	if err != nil {
		t.Fatal(err)
	}
	constraint := quota.ConstraintRef{Subject: subject, Group: "daily"}
	zero := 0.0
	reset := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	// This is already accepted durable evidence from a former reporting member;
	// it is deliberately not a new provider-origin claim.
	snapshot := quota.Snapshot{ProviderNodeID: "historical-provider", ConnectionID: "historical-member", OriginRouteID: "historical-route", WindowName: "daily", Constraint: &constraint, Generation: "v1", Remaining: &zero, ResetAt: &reset, ObservedAt: time.Now().UTC(), Source: "response_header", Authority: quota.AuthorityResponseHeader}
	if err := d.store.SaveQuotaSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	if !d.policy.ReplayQuota(snapshot, nil) {
		t.Fatal("accepted same-owner evidence was not admitted")
	}
	before := quotaControlView(t, d)
	if result := networkControlCall(t, d, "network_quota_groups.delete", netpolicy.QuotaGroupDelete{ID: group.ID, ExpectedRevision: &before.Revision, ExpectedGeneration: &group.Generation}); !result.OK {
		t.Fatalf("remove binding: %s", result.Error)
	}
	if len(d.policy.Quotas()) != 0 {
		t.Fatal("removed binding remained active")
	}
	removed := quotaControlView(t, d)
	create(removed.Revision)
	rows := d.policy.Quotas()
	if len(rows) != 1 {
		t.Fatal("same-owner readmission forgot durable quota until restart")
	}
	for _, row := range rows {
		if row.ResetAt == nil || !row.ResetAt.Equal(reset) || row.Remaining == nil || *row.Remaining != 0 {
			t.Fatal("readmission changed the upstream budget evidence")
		}
	}
}

func TestQuotaGroupControlAuthenticationAndPortableOmission(t *testing.T) {
	d, connection := quotaControlFixture(t)
	initial := quotaControlView(t, d)
	input := netpolicy.QuotaGroupMutation{QuotaGroup: netpolicy.QuotaGroup{ID: "private-quota-owner-marker", Generation: "v1", Budget: "daily", Connections: []string{connection}}, ExpectedRevision: &initial.Revision}
	raw := mustJSON(t, input)
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatal(err)
	}
	body := mustJSON(t, IPCRequest{Method: "network_quota_groups.upsert", Params: params})
	for _, token := range []string{"", "network-fixture-client"} {
		req := httptest.NewRequest(http.MethodPost, "/api/network/control", bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		d.controlHTTPHandler().ServeHTTP(response, req)
		if response.Code != http.StatusUnauthorized && response.Code != http.StatusForbidden {
			t.Fatalf("unprivileged control status %d", response.Code)
		}
	}
	if got := quotaControlView(t, d); !reflect.DeepEqual(got, initial) {
		t.Fatal("rejected HTTP management call changed configuration")
	}
	if response := networkControlCall(t, d, "network_quota_groups.upsert", input); !response.OK {
		t.Fatalf("group setup: %s", response.Error)
	}
	bundle := networkControlCall(t, d, "config.export", nil)
	if !bundle.OK {
		t.Fatalf("bundle export: %s", bundle.Error)
	}
	if strings.Contains(string(mustJSON(t, bundle.Result)), "private-quota-owner-marker") {
		t.Fatal("host-local budget group leaked into portable bundle")
	}
}

func TestQuotaGroupConcurrentWritersUseOneObservedRevision(t *testing.T) {
	d, connection := quotaControlFixture(t)
	before := quotaControlView(t, d)
	results := make(chan IPCResponse, 2)
	for _, id := range []string{"office-a", "office-b"} {
		input := netpolicy.QuotaGroupMutation{QuotaGroup: netpolicy.QuotaGroup{ID: id, Generation: "v1", Budget: "daily", Connections: []string{connection}}, ExpectedRevision: &before.Revision}
		var params map[string]any
		if err := json.Unmarshal(mustJSON(t, input), &params); err != nil {
			t.Fatal(err)
		}
		go func() {
			results <- d.handleIPC(t.Context(), IPCRequest{Method: "network_quota_groups.upsert", Params: params})
		}()
	}
	successes := 0
	for range 2 {
		if (<-results).OK {
			successes++
		}
	}
	after := quotaControlView(t, d)
	if successes != 1 || after.Revision != before.Revision+1 || len(after.Groups) != 1 {
		t.Fatalf("concurrent stale writes did not fence: success=%d revision=%d groups=%d", successes, after.Revision, len(after.Groups))
	}
}

func quotaControlView(t *testing.T, d *Daemon) netpolicy.QuotaGroupsView {
	t.Helper()
	response := networkControlCall(t, d, "network_quota_groups.list", nil)
	if !response.OK {
		t.Fatalf("quota group list: %s", response.Error)
	}
	var view netpolicy.QuotaGroupsView
	if err := json.Unmarshal(mustJSON(t, response.Result), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestQuotaGroupRevisionAndGenerationFences(t *testing.T) {
	d, connection := quotaControlFixture(t)
	initial := quotaControlView(t, d)
	group := netpolicy.QuotaGroup{ID: "office", Generation: "v1", Budget: "daily", Connections: []string{connection}}
	assertRejected := func(method string, input any, before netpolicy.QuotaGroupsView) {
		t.Helper()
		if response := networkControlCall(t, d, method, input); response.OK {
			t.Fatal("unfenced/stale mutation accepted")
		}
		after := quotaControlView(t, d)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("rejected mutation changed durable revision or groups")
		}
	}
	assertRejected("network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group}, initial)
	wrongRevision := initial.Revision + 1
	assertRejected("network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &wrongRevision}, initial)
	oldGeneration := "v0"
	assertRejected("network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &initial.Revision, ExpectedGeneration: &oldGeneration}, initial)
	response := networkControlCall(t, d, "network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &initial.Revision})
	if !response.OK {
		t.Fatalf("create with explicit revision: %s", response.Error)
	}
	created := quotaControlView(t, d)
	if created.Revision != initial.Revision+1 || len(created.Groups) != 1 || !reflect.DeepEqual(created.Groups[0], group) {
		t.Fatalf("wrong created state: %#v", created)
	}
	assertRejected("network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &initial.Revision, ExpectedGeneration: &group.Generation}, created)
	assertRejected("network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: group, ExpectedRevision: &created.Revision}, created)
	assertRejected("network_quota_groups.delete", netpolicy.QuotaGroupDelete{ID: group.ID, ExpectedRevision: &created.Revision, ExpectedGeneration: &oldGeneration}, created)
	transition := group
	transition.Generation = "v2"
	response = networkControlCall(t, d, "network_quota_groups.upsert", netpolicy.QuotaGroupMutation{QuotaGroup: transition, ExpectedRevision: &created.Revision, ExpectedGeneration: &group.Generation})
	if !response.OK {
		t.Fatalf("explicit ownership transition: %s", response.Error)
	}
	updated := quotaControlView(t, d)
	if updated.Revision != created.Revision+1 || updated.Groups[0].Generation != "v2" {
		t.Fatal("transition did not publish the new epoch")
	}
	assertRejected("network_quota_groups.delete", netpolicy.QuotaGroupDelete{ID: group.ID, ExpectedRevision: &updated.Revision, ExpectedGeneration: &group.Generation}, updated)
	response = networkControlCall(t, d, "network_quota_groups.delete", netpolicy.QuotaGroupDelete{ID: group.ID, ExpectedRevision: &updated.Revision, ExpectedGeneration: &transition.Generation})
	if !response.OK {
		t.Fatalf("fenced delete: %s", response.Error)
	}
	if final := quotaControlView(t, d); final.Revision != updated.Revision+1 || len(final.Groups) != 0 {
		t.Fatal("delete did not publish empty group state")
	}
}
