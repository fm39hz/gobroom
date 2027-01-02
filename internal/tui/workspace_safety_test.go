package tui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	tea "charm.land/bubbletea/v2"
)

func TestWorkspaceRefreshFencesDirtyOwnerAndRetainsDraft(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: 'J', Text: "J"})
	draft := m.workspace.combo.Members[0].ID
	changed := strings.Replace(string(m.raw[sectionComboModels]), `"enabled":true`, `"enabled":false`, 1)
	m.Update(fetchMsg{section: sectionComboModels, result: json.RawMessage(changed)})
	if !m.workspace.conflict || !m.workspace.dirty || m.workspace.combo.Members[0].ID != draft {
		t.Fatal("refresh overwrote unsaved draft or failed to flag conflict")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if cmd != nil {
		t.Fatal("conflicted workspace still dispatched a save")
	}
}

func TestWorkspaceDeletedOwnerDoesNotRetargetSidebar(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(fetchMsg{section: sectionComboModels, result: json.RawMessage(`[]`)})
	if !m.workspace.unavailable {
		t.Fatal("deleted owner remained actionable")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	if cmd != nil {
		t.Fatal("deleted owner exposure retargeted another entity")
	}
}

func TestWorkspaceSaveErrorKeepsDraftAndLateProbeKeepsNewForm(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: 'J', Text: "J"})
	w := m.workspace
	w.busy = true
	w.epoch = 7
	m.Update(workspaceActionMsg{workspace: w, epoch: 7, method: "combo_models.upsert", err: errors.New("fake rejection")})
	if !w.dirty || w.busy || w.combo.Members[0].ID != "model-b" {
		t.Fatal("save rejection discarded staged order")
	}
	cmd := m.scopeWorkspaceCommand(func() tea.Msg {
		return actionMsg{method: "connections.preview_models", result: json.RawMessage(`{"models":[]}`)}
	}, w)
	form := newComboModelForm(nil)
	m.form = form
	m.mode = modeForm
	m.Update(cmd())
	if m.mode != modeForm || m.form != form {
		t.Fatal("late probe reply replaced another interaction")
	}
}

func TestWorkspaceProviderMainEditsSelectedConnection(t *testing.T) {
	m := workspaceFixture(t)
	owner := entry{key: "provider", title: "Provider", payload: providerNode{ID: "provider", Name: "Provider"}}
	m.workspace = m.newWorkspace(owner, nil)
	m.focus = focusMain
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	if m.form == nil || m.form.method != "connections.update" {
		t.Fatal("connection row did not open its own editor")
	}
	params, err := m.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["id"] != "account-b" {
		t.Fatal("main connection editor targeted the sidebar entity")
	}
}

func TestWorkspaceNarrowLayoutStaysInsideTerminal(t *testing.T) {
	for _, width := range []int{40, 60, 88, 140} {
		m := workspaceFixture(t)
		m.width = width
		m.resize()
		m.focusWorkspace()
		if got := lipgloss.Width(m.render()); got > width {
			t.Fatalf("workspace width=%d exceeds terminal=%d", got, width)
		}
	}
}

func TestWorkspaceConnectionActionsUseExactOwnerAndRoute(t *testing.T) {
	for _, action := range []string{"probe", "group", "auth"} {
		t.Run(action, func(t *testing.T) {
			m := workspaceFixture(t)
			m.workspace = m.newWorkspace(entry{key: "account-b", title: "Account B", payload: connection{ID: "account-b", ProviderNodeID: "provider", Enabled: true}}, nil)
			m.focus = focusMain
			switch action {
			case "probe":
				m.Update(tea.KeyPressMsg{Code: 'T', Text: "T"})
				if m.form == nil {
					t.Fatal("probe form unavailable")
				}
				params, err := m.form.Params()
				if err != nil || params["connectionId"] != "account-b" || params["modelId"] != "model-b" {
					t.Fatal("probe lost account/upstream scope")
				}
			case "group":
				m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
				if m.form == nil || len(m.form.typedSources) != 1 || m.form.typedSources[0].RouteID != "route-b" {
					t.Fatal("grouping used sidebar/global selection instead of main route")
				}
			case "auth":
				_, cmd := m.Update(tea.KeyPressMsg{Code: 'D', Text: "D"})
				if cmd == nil || !m.setupStartPending {
					t.Fatal("connection workspace cannot start/resume its setup")
				}
			}
		})
	}
}

func TestWorkspaceNavigationFencesOldAuthAutoOpen(t *testing.T) {
	m := workspaceFixture(t)
	m.focusWorkspace()
	m.setupAutoOpen = true
	m.pendingSetupInput = true
	nonce := m.setupInputNonce
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.setupAutoOpen || m.pendingSetupInput || m.setupInputNonce <= nonce {
		t.Fatal("drilling to another owner retained old auth auto-open authority")
	}
}

func TestWorkspaceEnablementTargetsMainAccountNotSidebar(t *testing.T) {
	m, rpc := newNetworkTestApp(t)
	m.workspace = m.newWorkspace(entry{key: "conn-b", payload: connection{ID: "conn-b", ProviderNodeID: "provider", Enabled: true}}, nil)
	m.focus = focusMain
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if cmd == nil {
		t.Fatal("account enable/disable action is missing")
	}
	cmd()
	requests := rpc.calls()
	if len(requests) != 1 || requests[0].Method != "connections.update" || requests[0].Params["id"] != "conn-b" || requests[0].Params["enabled"] != false {
		t.Fatal("account toggle targeted the sidebar or lost its boolean contract")
	}
}
