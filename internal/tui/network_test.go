package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"charm.land/bubbles/v2/cursor"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/daemon"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

// These tests exercise the real Update -> command -> Unix IPC boundary. The
// server supplies only the ordinary safe views, never private profile options.
type networkTestRPC struct {
	mu            sync.Mutex
	requests      []daemon.IPCRequest
	quotaConflict bool
}

func newNetworkTestApp(t *testing.T) (*app, *networkTestRPC) {
	t.Helper()
	directory, err := os.MkdirTemp("", "gb-tui-net-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	socket := filepath.Join(directory, "daemon.sock")
	rpc := &networkTestRPC{}
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		rpc.mu.Lock()
		rpc.requests = append(rpc.requests, request)
		rpc.mu.Unlock()
		var result any
		switch request.Method {
		case "network_profiles.list":
			result = json.RawMessage(`[
				{"id":"profile-a","name":"Alpha egress","transport":{"kind":"network_transport","id":"http-proxy","contractVersion":1},"enabled":true,"hasPrivateOptions":true},
				{"id":"profile-b","name":"Bravo egress","transport":{"kind":"network_transport","id":"module-relay","contractVersion":1},"enabled":true,"hasPrivateOptions":true},
				{"id":"profile-c","name":"Closed egress","transport":{"kind":"network_transport","id":"http-proxy","contractVersion":1},"enabled":false,"hasPrivateOptions":false}
			]`)
		case "network_assignments.list":
			result = map[string]string{"conn-a": "profile-a", "conn-b": "profile-b"}
		case "network_assignments.set", "network_assignments.clear":
			result = map[string]string{"status": "updated"}
		case "network_quota_groups.list":
			result = json.RawMessage(`{"revision":7,"groups":[{"id":"shared","generation":"gen-2","budget":"tokens","connections":["conn-a","conn-b"]}]}`)
		case "connections.list":
			result = json.RawMessage(`[{"id":"conn-a","name":"Account A","enabled":true},{"id":"conn-b","name":"Account B","enabled":true}]`)
		case "network_quota_groups.upsert", "network_quota_groups.delete":
			if rpc.quotaConflict {
				return daemon.IPCResponse{ID: request.ID, Error: "revision conflict"}
			}
			result = json.RawMessage(`{"status":"updated"}`)
		default:
			return daemon.IPCResponse{ID: request.ID, Error: "unexpected RPC: " + request.Method}
		}
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: result}
	})
	ctx, cancel := context.WithCancel(context.Background())
	if err := server.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = server.Close() })
	model := newApp(socket)
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.loading = false
	model.resize()
	model.setPaneItems(model.activeContextIndex(), []entry{
		{key: "conn-a", title: "Account A", payload: connection{ID: "conn-a", Name: "Account A", ProviderNodeID: "provider", Enabled: true}},
		{key: "conn-b", title: "Account B", payload: connection{ID: "conn-b", Name: "Account B", ProviderNodeID: "provider", Enabled: true}},
	})
	model.syncDetail()
	return model, rpc
}

func TestQuotaGroupManagerAddEditRemoveSaveCancelSearchAndStaleReply(t *testing.T) {
	t.Run("deselect last member keeps invalid draft local", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, 'a'))
		for _, key := range []rune{'g', tea.KeyTab, 'v', tea.KeyTab, 'd', tea.KeyTab, tea.KeySpace, tea.KeySpace} {
			networkTestRun(t, model, networkTestKey(t, model, key))
		}
		networkTestRun(t, model, networkTestSave(t, model))
		for _, request := range rpc.calls() {
			if request.Method == "network_quota_groups.upsert" {
				t.Fatal("empty selected membership was submitted to the daemon")
			}
		}
		if model.network.groups.form == nil || model.network.groups.saving || !strings.Contains(model.status, "at least one selected connection") {
			t.Fatal("invalid draft was not retained with actionable validation")
		}
	})
	t.Run("add and save explicit safe members", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		if model.network == nil || model.network.groups == nil || !model.network.groups.ready {
			t.Fatal("g did not open the contextual quota-group list")
		}
		networkTestRun(t, model, networkTestKey(t, model, 'a'))
		for _, key := range []rune{'s', 'h', 'a', 'r', 'e', 'd', '-', 'n', 'e', 'w', tea.KeyTab, 'g', 'e', 'n', '-', '1', tea.KeyTab, 't', 'o', 'k', 'e', 'n', 's', tea.KeyTab} {
			networkTestRun(t, model, networkTestKey(t, model, key))
		}
		view := model.View().Content
		if !strings.Contains(view, "Account A") || !strings.Contains(view, "Account B") {
			t.Fatalf("member selection does not show safe connection names:\n%s", view)
		}
		networkTestRun(t, model, networkTestKey(t, model, tea.KeySpace))
		networkTestRun(t, model, networkTestSave(t, model))
		var saved *daemon.IPCRequest
		for _, request := range rpc.calls() {
			if request.Method == "network_quota_groups.upsert" {
				copy := request
				saved = &copy
			}
		}
		if saved == nil {
			t.Fatal("Ctrl-S did not save through quota-group IPC")
		}
		var input netpolicy.QuotaGroupMutation
		encoded, _ := json.Marshal(saved.Params)
		if err := json.Unmarshal(encoded, &input); err != nil {
			t.Fatal(err)
		}
		if input.ExpectedRevision == nil || *input.ExpectedRevision != 7 || input.ID != "shared-new" || input.Generation != "gen-1" || input.Budget != "tokens" {
			t.Fatalf("save omitted fetched revision: %#v", saved.Params)
		}
		if saved.Params["expectedGeneration"] != nil {
			t.Fatalf("create sent an expected generation: %#v", saved.Params)
		}
	})
	t.Run("edit preserves current generation and every existing member", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, 'e'))
		if model.network.groups.form == nil || !strings.Contains(strings.Join(model.network.groups.form.values[:], " "), "gen-2") || !model.network.groups.form.members["conn-a"] || !model.network.groups.form.members["conn-b"] {
			t.Fatal("edit did not prefill the current generation")
		}
		networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
		for _, request := range rpc.calls() {
			if strings.HasPrefix(request.Method, "network_quota_groups.") && (request.Method == "network_quota_groups.upsert" || request.Method == "network_quota_groups.delete") {
				t.Fatal("cancel mutated quota groups")
			}
		}
	})
	t.Run("edit can remove one member without dropping the others", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, 'e'))
		for range 3 {
			networkTestRun(t, model, networkTestKey(t, model, tea.KeyTab))
		}
		networkTestRun(t, model, networkTestKey(t, model, tea.KeySpace))
		networkTestRun(t, model, networkTestSave(t, model))
		var saved *daemon.IPCRequest
		for _, request := range rpc.calls() {
			if request.Method == "network_quota_groups.upsert" {
				copy := request
				saved = &copy
			}
		}
		if saved == nil || saved.Params["expectedGeneration"] != "gen-2" {
			t.Fatalf("edit omitted ownership generation: %#v", saved)
		}
		members, _ := saved.Params["connections"].([]any)
		if len(members) != 1 || members[0] != "conn-b" {
			t.Fatalf("edit failed to preserve remaining member after removal: %#v", saved.Params["connections"])
		}
	})
	t.Run("confirmed deletion uses captured revision and generation", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, 'd'))
		if model.mode != modeConfirm {
			t.Fatal("delete did not require confirmation")
		}
		networkTestRun(t, model, networkTestKey(t, model, 'y'))
		found := false
		for _, request := range rpc.calls() {
			if request.Method == "network_quota_groups.delete" {
				var input netpolicy.QuotaGroupDelete
				encoded, _ := json.Marshal(request.Params)
				if err := json.Unmarshal(encoded, &input); err != nil {
					t.Fatal(err)
				}
				found = input.ExpectedRevision != nil && *input.ExpectedRevision == 7 && input.ExpectedGeneration != nil && *input.ExpectedGeneration == "gen-2"
			}
		}
		if !found {
			t.Fatal("confirmed delete omitted revision or generation")
		}
	})
	t.Run("delete confirmation can be cancelled", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, 'd'))
		networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
		if model.mode != modeNetworkPicker || model.network.groups == nil {
			t.Fatal("cancel did not return to quota-group list")
		}
		for _, request := range rpc.calls() {
			if request.Method == "network_quota_groups.delete" {
				t.Fatal("cancelled delete reached IPC")
			}
		}
	})
	t.Run("search filters contextual groups", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, '/'))
		for _, key := range []rune{'s', 'h', 'a', 'r', 'e', 'd', tea.KeyEnter} {
			networkTestRun(t, model, networkTestKey(t, model, key))
		}
		if !strings.Contains(model.View().Content, "shared") {
			t.Fatal("search did not retain matching group")
		}
	})
	t.Run("late list response after owner change is ignored", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		command := networkTestKey(t, model, 'g')
		late := networkTestMessages(t, command)
		model.networkEpoch++
		for _, message := range late {
			_, _ = model.Update(message)
		}
		if model.network.groups != nil && model.network.groups.ready {
			t.Fatal("stale group-list response was accepted")
		}
	})
	t.Run("stale save reports conflict and retains draft without refreshing over it", func(t *testing.T) {
		model, rpc := newNetworkTestApp(t)
		networkTestOpen(t, model, rpc)
		networkTestRun(t, model, networkTestKey(t, model, 'g'))
		networkTestRun(t, model, networkTestKey(t, model, 'e'))
		form := model.network.groups.form
		callsBefore := len(rpc.calls())
		rpc.quotaConflict = true
		networkTestRun(t, model, networkTestSave(t, model))
		if model.network.groups.form != form || !strings.Contains(strings.ToLower(model.status), "conflict") {
			t.Fatalf("stale save did not preserve draft and surface conflict: status=%q form=%p", model.status, model.network.groups.form)
		}
		if len(rpc.calls()) != callsBefore+1 {
			t.Fatal("conflict caused an automatic list refresh")
		}
	})
}

func (rpc *networkTestRPC) calls() []daemon.IPCRequest {
	rpc.mu.Lock()
	defer rpc.mu.Unlock()
	return append([]daemon.IPCRequest(nil), rpc.requests...)
}

func (rpc *networkTestRPC) mutations() []daemon.IPCRequest {
	var mutations []daemon.IPCRequest
	for _, request := range rpc.calls() {
		if request.Method == "network_assignments.set" || request.Method == "network_assignments.clear" {
			mutations = append(mutations, request)
		}
	}
	return mutations
}

func networkTestSave(t *testing.T, model *app) tea.Cmd {
	t.Helper()
	_, command := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	return command
}

func TestQuotaGroupBackAndReopenFencesOlderReply(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	networkTestOpen(t, model, rpc)
	oldCommand := networkTestKey(t, model, 'g')
	oldReplies := networkTestMessages(t, oldCommand)
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
	if model.network == nil || model.network.groups != nil || model.mode != modeNetworkPicker {
		t.Fatal("Esc did not return to the profile picker")
	}
	if _, ok := model.picker.SelectedItem().(entry).payload.(networkProfile); !ok {
		t.Fatal("back left quota entries in the profile picker")
	}
	newCommand := networkTestKey(t, model, 'g')
	current := model.network.groups
	for _, reply := range oldReplies {
		_, _ = model.Update(reply)
	}
	if model.network.groups != current || current.ready {
		t.Fatal("earlier group request populated the reopened manager")
	}
	networkTestRun(t, model, newCommand)
	if !current.ready {
		t.Fatal("current group reply did not populate manager")
	}
}

func TestQuotaGroupMutationPreservesExactRevision(t *testing.T) {
	revision := uint64(9007199254740993)
	params := quotaGroupParams(netpolicy.QuotaGroupMutation{QuotaGroup: netpolicy.QuotaGroup{ID: "office", Generation: "v1", Budget: "daily", Connections: []string{"one"}}, ExpectedRevision: &revision})
	encoded, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var decoded netpolicy.QuotaGroupMutation
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ExpectedRevision == nil || *decoded.ExpectedRevision != revision {
		t.Fatal("revision was rounded through a floating-point RPC map")
	}
}

func networkTestKey(t *testing.T, model *app, code rune) tea.Cmd {
	t.Helper()
	key := tea.KeyPressMsg{Code: code}
	if code >= ' ' && code <= '~' {
		key.Text = string(code)
	}
	_, command := model.Update(key)
	return command
}

// Commands are executed deterministically; holding their messages simulates a
// completed IPC reply delivered after the user has changed contexts.
func networkTestMessages(t *testing.T, command tea.Cmd) []tea.Msg {
	t.Helper()
	if command == nil {
		return nil
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		var messages []tea.Msg
		for _, child := range batch {
			messages = append(messages, networkTestMessages(t, child)...)
		}
		return messages
	}
	if message == nil {
		return nil
	}
	if _, blink := message.(cursor.BlinkMsg); blink {
		return nil
	}
	return []tea.Msg{message}
}

func networkTestRun(t *testing.T, model *app, command tea.Cmd) {
	t.Helper()
	queue := networkTestMessages(t, command)
	for steps := 0; len(queue) > 0; steps++ {
		if steps >= 32 {
			t.Fatal("network command chain did not settle")
		}
		message := queue[0]
		queue = queue[1:]
		_, next := model.Update(message)
		queue = append(queue, networkTestMessages(t, next)...)
	}
}

func networkTestOpen(t *testing.T, model *app, rpc *networkTestRPC) {
	t.Helper()
	before := len(rpc.calls())
	command := runMenu(model, "network profile")
	if command == nil {
		t.Fatal("selected Connection N did not request safe network profiles and assignments")
	}
	networkTestRun(t, model, command)
	seen := map[string]bool{}
	for _, request := range rpc.calls()[before:] {
		seen[request.Method] = true
		if request.Method != "network_profiles.list" && request.Method != "network_assignments.list" {
			t.Fatalf("opening network picker sent non-list RPC: %#v", request)
		}
		if len(request.Params) != 0 {
			t.Fatalf("safe list requested extra/private parameters: %#v", request)
		}
	}
	if !seen["network_profiles.list"] || !seen["network_assignments.list"] {
		t.Fatalf("picker did not fetch both safe views: %#v", seen)
	}
	if model.mode == modeBrowse || model.form != nil {
		t.Fatalf("N did not open nested assignment picker: mode=%v form=%v", model.mode, model.form)
	}
}

func networkTestWantMutation(t *testing.T, rpc *networkTestRPC, method string, params map[string]any) {
	t.Helper()
	got := rpc.mutations()
	if len(got) != 1 || got[0].Method != method || !reflect.DeepEqual(got[0].Params, params) {
		t.Fatalf("mutations=%#v, want one %s %#v", got, method, params)
	}
}

func TestNetworkPickerNavigationDoesNotSaveAndEnterAppliesExactIDs(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	pane, contextIndex, panelCount := model.activePanel, model.activeContextIndex(), len(model.panels)
	networkTestOpen(t, model, rpc)
	if model.activePanel != pane || model.activeContextIndex() != contextIndex || len(model.panels) != panelCount {
		t.Fatal("network picker changed global pane structure")
	}
	view := model.View().Content
	if !strings.Contains(view, "Alpha egress") || !strings.Contains(view, "Bravo egress") || !strings.Contains(view, "profile-a") {
		t.Fatalf("picker omitted profile names or current assigned ID:\n%s", view)
	}
	if selected, ok := model.picker.SelectedItem().(entry); !ok || selected.key != "profile-a" {
		t.Fatalf("picker did not initially select current assignment: %#v", model.picker.SelectedItem())
	}
	for _, key := range []rune{'j', 'k', 'h', 'l', 'j'} {
		networkTestRun(t, model, networkTestKey(t, model, key))
	}
	if len(rpc.mutations()) != 0 || model.activePanel != pane || model.selectedEntry().key != "conn-a" {
		t.Fatal("picker navigation mutated assignments or escaped the connection pane")
	}
	if selected, ok := model.picker.SelectedItem().(entry); !ok || selected.key != "profile-b" {
		t.Fatalf("j/k did not move profile cursor: %#v", model.picker.SelectedItem())
	}
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEnter))
	networkTestWantMutation(t, rpc, "network_assignments.set", map[string]any{"connectionId": "conn-a", "profileId": "profile-b"})
}

func TestNetworkPickerDisabledProfileCannotApply(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	networkTestOpen(t, model, rpc)
	for _, key := range []rune{'j', 'j', tea.KeyEnter} {
		networkTestRun(t, model, networkTestKey(t, model, key))
	}
	if len(rpc.mutations()) != 0 {
		t.Fatalf("disabled profile was assignable: %#v", rpc.mutations())
	}
	if model.mode == modeBrowse || !strings.Contains(strings.ToLower(model.View().Content+model.status), "disabled") {
		t.Fatal("disabled profile did not remain unavailable in picker with visible feedback")
	}
}

func TestNetworkPickerEscapeNeverClearsOrApplies(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	parentFocus := model.focus
	networkTestOpen(t, model, rpc)
	networkTestRun(t, model, networkTestKey(t, model, 'j'))
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
	if len(rpc.mutations()) != 0 || model.mode != modeBrowse || model.focus != parentFocus || model.selectedEntry().key != "conn-a" {
		t.Fatalf("Esc mutated assignment or failed to return to parent: mode=%v focus=%v calls=%#v", model.mode, model.focus, rpc.calls())
	}
}

func TestNetworkActionOpensFromConnectionInspectorAndReturnsToIt(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEnter))
	if model.focus != focusMain {
		t.Fatal("Enter did not open connection inspector")
	}
	networkTestOpen(t, model, rpc)
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
	if model.focus != focusMain || model.mode != modeBrowse || len(rpc.mutations()) != 0 {
		t.Fatal("network picker did not return to its parent connection inspector")
	}
}

func TestNetworkPickerClearRequiresConfirmation(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "confirm"}[confirm], func(t *testing.T) {
			model, rpc := newNetworkTestApp(t)
			networkTestOpen(t, model, rpc)
			networkTestRun(t, model, networkTestKey(t, model, 'd'))
			if model.mode != modeConfirm || len(rpc.mutations()) != 0 {
				t.Fatalf("clear did not stop for confirmation: mode=%v calls=%#v", model.mode, rpc.calls())
			}
			if !strings.Contains(model.confirmTitle, "Account A") && !strings.Contains(model.confirmTitle, "conn-a") {
				t.Fatalf("clear confirmation omitted connection identity: %q", model.confirmTitle)
			}
			key := rune(tea.KeyEsc)
			if confirm {
				key = 'y'
			}
			networkTestRun(t, model, networkTestKey(t, model, key))
			if confirm {
				networkTestWantMutation(t, rpc, "network_assignments.clear", map[string]any{"connectionId": "conn-a"})
			} else if len(rpc.mutations()) != 0 {
				t.Fatalf("cancelled clear mutated assignment: %#v", rpc.mutations())
			}
		})
	}
}

func TestNetworkPickerLateReplyCannotRetargetAnotherConnection(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	command := runMenu(model, "network profile")
	if command == nil {
		t.Fatal("N did not start asynchronous picker fetch")
	}
	late := networkTestMessages(t, command)
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
	networkTestRun(t, model, networkTestKey(t, model, 'j'))
	if model.selectedEntry().key != "conn-b" {
		t.Fatal("did not switch to Account B")
	}
	networkTestOpen(t, model, rpc)
	// B starts at profile-b. Choose profile-a explicitly before old A arrives.
	networkTestRun(t, model, networkTestKey(t, model, 'k'))
	for _, message := range late {
		_, follow := model.Update(message)
		networkTestRun(t, model, follow)
	}
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEnter))
	networkTestWantMutation(t, rpc, "network_assignments.set", map[string]any{"connectionId": "conn-b", "profileId": "profile-a"})
}

func TestNetworkPickerLateReplyCannotReopenAfterEscape(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	command := runMenu(model, "network profile")
	if command == nil {
		t.Fatal("N did not start asynchronous picker fetch")
	}
	late := networkTestMessages(t, command)
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
	for _, message := range late {
		_, follow := model.Update(message)
		networkTestRun(t, model, follow)
	}
	if model.mode != modeBrowse || len(rpc.mutations()) != 0 {
		t.Fatalf("late reply restored dismissed picker: mode=%v calls=%#v", model.mode, rpc.calls())
	}
}

func TestNetworkActionRespectsContextAndFormPopupFocus(t *testing.T) {
	for _, context := range []string{"other-pane", "form", "help", "confirm", "connection-filter"} {
		t.Run(context, func(t *testing.T) {
			model, rpc := newNetworkTestApp(t)
			switch context {
			case "other-pane":
				model.activePanel = int(dashboardModels)
			case "form":
				model.form = newConnectionForm(providerNode{ID: "provider", AuthMode: "api_key"})
				model.mode = modeForm
			case "help":
				model.mode = modeHelp
			case "confirm":
				model.mode = modeConfirm
				model.confirmMethod = "connections.delete"
				model.confirmParams = map[string]any{"id": "conn-a"}
			case "connection-filter":
				model.active().list.SetFilterState(list.Filtering)
			}
			// Execute the command so an accidentally scheduled RPC is observable,
			// but do not feed cursor blink messages back into the input loop.
			if context == "connection-filter" {
				_ = networkTestMessages(t, networkTestKey(t, model, ':'))
			} else {
				_ = networkTestMessages(t, runMenu(model, "network profile"))
			}
			if len(rpc.calls()) != 0 || model.pickerTarget != "" {
				t.Fatal("N escaped focused context and started network picker")
			}
			if context == "form" && (model.mode != modeForm || model.form == nil) {
				t.Fatal("N replaced active connection editor")
			}
			if context == "connection-filter" && model.active().list.FilterInput.Value() != ":" {
				t.Fatal(": was hijacked while entering a connection filter")
			}
		})
	}
}

func TestNetworkPickerFilterDoesNotSave(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	networkTestOpen(t, model, rpc)
	_ = networkTestMessages(t, networkTestKey(t, model, '/'))
	if model.picker.FilterState() != list.Filtering {
		t.Fatal("/ did not enter existing picker filter")
	}
	for _, key := range "Bravo" {
		// Apply list filtering results, without running text-input blink timers.
		for _, message := range networkTestMessages(t, networkTestKey(t, model, key)) {
			if _, ok := message.(list.FilterMatchesMsg); ok {
				_, _ = model.Update(message)
			}
		}
	}
	if len(model.picker.VisibleItems()) != 1 {
		t.Fatalf("profile filter did not narrow to Bravo: %#v", model.picker.VisibleItems())
	}
	// Enter accepts the filter text first; applying the profile is a separate key.
	_ = networkTestMessages(t, networkTestKey(t, model, tea.KeyEnter))
	if len(rpc.mutations()) != 0 {
		t.Fatal("accepting filter text saved network assignment")
	}
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEnter))
	networkTestWantMutation(t, rpc, "network_assignments.set", map[string]any{"connectionId": "conn-a", "profileId": "profile-b"})
}
