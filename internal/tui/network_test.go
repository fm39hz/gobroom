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

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/daemon"
)

// These tests exercise the real Update -> command -> Unix IPC boundary. The
// server supplies only the ordinary safe views, never private profile options.
type networkTestRPC struct {
	mu       sync.Mutex
	requests []daemon.IPCRequest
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
	command := networkTestKey(t, model, 'N')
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
	networkTestWantMutation(t, rpc, "network_assignments.set", map[string]any{"connectionID": "conn-a", "profileID": "profile-b"})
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
	if model.focus != focusInspector {
		t.Fatal("Enter did not open connection inspector")
	}
	networkTestOpen(t, model, rpc)
	networkTestRun(t, model, networkTestKey(t, model, tea.KeyEsc))
	if model.focus != focusInspector || model.mode != modeBrowse || len(rpc.mutations()) != 0 {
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
				networkTestWantMutation(t, rpc, "network_assignments.clear", map[string]any{"connectionID": "conn-a"})
			} else if len(rpc.mutations()) != 0 {
				t.Fatalf("cancelled clear mutated assignment: %#v", rpc.mutations())
			}
		})
	}
}

func TestNetworkPickerLateReplyCannotRetargetAnotherConnection(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	command := networkTestKey(t, model, 'N')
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
	networkTestWantMutation(t, rpc, "network_assignments.set", map[string]any{"connectionID": "conn-b", "profileID": "profile-a"})
}

func TestNetworkPickerLateReplyCannotReopenAfterEscape(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	command := networkTestKey(t, model, 'N')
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
			_ = networkTestMessages(t, networkTestKey(t, model, 'N'))
			if len(rpc.calls()) != 0 || model.pickerTarget != "" {
				t.Fatal("N escaped focused context and started network picker")
			}
			if context == "form" && (model.mode != modeForm || model.form == nil) {
				t.Fatal("N replaced active connection editor")
			}
			if context == "connection-filter" && model.active().list.FilterInput.Value() != "N" {
				t.Fatal("N was hijacked while entering a connection filter")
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
	networkTestWantMutation(t, rpc, "network_assignments.set", map[string]any{"connectionID": "conn-a", "profileID": "profile-b"})
}
