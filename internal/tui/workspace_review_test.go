package tui

import (
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestWorkspaceChildRefreshIndependentOfSidebarSubscription(t *testing.T) {
	m := workspaceFixture(t)
	m.activePanel = int(dashboardConnections)
	m.activeTabs[dashboardConnections] = 0
	m.workspace = m.newWorkspace(entry{key: "provider", payload: providerNode{ID: "provider"}}, nil)
	m.focus = focusMain
	if len(m.workspace.items) != 2 {
		t.Fatal("bad fixture")
	}
	m.Update(fetchMsg{section: sectionConnections, result: json.RawMessage(`[{"id":"account-c","providerNodeId":"provider","enabled":true}]`)})
	if len(m.workspace.items) != 1 || m.workspace.items[0].key != "account-c" {
		t.Fatal("connection refresh left Provider main collection stale")
	}
}

func TestWorkspaceLateImportApplyCannotDismissNewForm(t *testing.T) {
	m, _ := newNetworkTestApp(t)
	m.focusWorkspace()
	m.mode = modeModelImport
	m.importPreview.ConnectionID = "conn-a"
	m.importPreview.ProviderNodeID = "provider"
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("import did not dispatch")
	}
	reply := cmd()
	form := newComboModelForm(nil)
	m.form = form
	m.mode = modeForm
	m.Update(reply)
	if m.form != form || m.mode != modeForm {
		t.Fatal("late import response replaced a new form")
	}
}

func TestWorkspaceCannotCancelAnotherAccountsAuthorization(t *testing.T) {
	m := workspaceFixture(t)
	m.workspace = m.newWorkspace(entry{key: "account-b", payload: connection{ID: "account-b", Enabled: true}}, nil)
	m.focus = focusMain
	m.setupSessionID = "session-a"
	m.setupView = daemon.AuthorizationSetupView{SessionID: "session-a", ConnectionID: "account-a", Status: "awaiting_user", Revision: 1}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'O', Text: "O"})
	if cmd != nil || m.setupCancelPending {
		t.Fatal("account B cancelled account A's authorization")
	}
}

func TestWorkspaceLateAuthorizationAdvanceCannotReopenRevokedInput(t *testing.T) {
	m := workspaceFixture(t)
	m.focusWorkspace()
	m.raw[sectionExtensionCatalog] = setupActionCatalog(t)
	m.setupEpoch = 7
	m.setupSessionID = "session-a"
	m.setupInputPane = m.activeContextIndex()
	initial := setupActionView("session-a", 1, map[string]any{"id": "input-one", "kind": "input", "inputSchemaRef": setupActionSchemaRef})
	if err := json.Unmarshal(initial, &m.setupView); err != nil {
		t.Fatal(err)
	}
	m.setupSubmitting = true
	m.setupAutoOpen = true
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	advanced := setupActionView("session-a", 2, map[string]any{"id": "input-two", "kind": "input", "inputSchemaRef": setupActionSchemaRef})
	m.Update(setupResultMsg{epoch: 7, sessionID: "session-a", method: "auth.setup.advance", revision: 1, result: advanced})
	if m.setupFormPending || m.pendingSetupInput || m.form != nil {
		t.Fatal("late advance revived old authorization input in another workspace")
	}
	if m.setupView.Revision != 2 {
		t.Fatal("GUI fence must not discard daemon session progress")
	}
}

func TestWorkspaceQuitChecksUnsavedParents(t *testing.T) {
	m := workspaceFixture(t)
	m.focusWorkspace()
	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.workspace.dirty || m.workspace.parent == nil || !m.workspace.parent.dirty {
		t.Fatal("bad dirty parent fixture")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd != nil || !m.workspace.leaving || !m.workspace.quitAfterLeave {
		t.Fatal("quit discarded a dirty parent without confirmation")
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.workspace.quitAfterLeave || !m.workspace.dirty {
		t.Fatal("declining quit retained exit authority or discarded parent")
	}
}

func TestSidebarAuthorizationAlsoRespectsSelectedAccount(t *testing.T) {
	for _, action := range []rune{'D', 'O'} {
		t.Run(string(action), func(t *testing.T) {
			m := newApp("/tmp/auth-scope.sock")
			m.activeTabs[dashboardConnections] = connectionsTab
			m.setPaneItems(m.activeContextIndex(), []entry{{key: "account-b", payload: connection{ID: "account-b", Enabled: true}}})
			m.setupSessionID = "session-a"
			m.setupView = daemon.AuthorizationSetupView{SessionID: "session-a", ConnectionID: "account-a", Status: "awaiting_user", Revision: 1}
			_, cmd := m.Update(tea.KeyPressMsg{Code: action, Text: string(action)})
			if action == 'O' && (cmd != nil || m.setupCancelPending) {
				t.Fatal("sidebar cancelled another account's authorization")
			}
			if action == 'D' && (cmd == nil || !m.setupStartPending) {
				t.Fatal("sidebar resumed another account instead of starting selected account")
			}
		})
	}
}
