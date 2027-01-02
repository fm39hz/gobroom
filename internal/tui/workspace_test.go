package tui

import (
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func workspaceFixture(t *testing.T) *app {
	t.Helper()
	m := newApp("/tmp/workspace-test.sock")
	m.width, m.height = 140, 42
	m.activePanel = int(dashboardModels)
	m.activeTabs[dashboardModels] = comboTab
	m.providers = []providerNode{{ID: "provider", Prefix: "vendor"}}
	m.raw[sectionConnections] = json.RawMessage(`[{"ID":"account-a","ProviderNodeID":"provider","Name":"Account A","CredentialType":"api_key","Enabled":true},{"ID":"account-b","ProviderNodeID":"provider","Name":"Account B","CredentialType":"api_key","Enabled":true}]`)
	m.raw[sectionDiscovered] = json.RawMessage(`[{"ID":"route-a","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"model-a","Enabled":true,"connectionAvailability":[{"connectionId":"account-a","status":"available","enabled":true}]},{"ID":"route-b","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"model-b","Enabled":true,"connectionAvailability":[{"connectionId":"account-b","status":"available","enabled":true}]}]`)
	m.raw[sectionPhysical] = json.RawMessage(`[{"name":"model-a","sources":[{"routeId":"route-a","fidelity":"exact"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true},{"name":"model-b","sources":[{"routeId":"route-b","fidelity":"exact"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}]`)
	m.raw[sectionComboModels] = json.RawMessage(`[{"name":"junior","members":[{"kind":"physical","id":"model-a"},{"kind":"physical","id":"model-b"}],"strategy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"lossPolicy":{"deny":["thinking.signature.drop"]},"enabled":true}]`)
	m.rebuildDashboardPane(m.activeContextIndex())
	m.resize()
	m.syncDetail()
	return m
}

func TestWorkspaceEnterOwnsRowsInsteadOfMetadataForm(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mode != modeBrowse || m.form != nil || m.workspace == nil || len(m.workspace.rows.Items()) != 2 {
		t.Fatal("Enter must focus ordered members, not open metadata")
	}
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.workspace.rows.Index() != 1 || m.active().list.Index() != 0 {
		t.Fatal("main navigation moved the sidebar or did not move member cursor")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if len(m.workspace.selected) != 1 || m.selectedCount() != 1 || len(m.active().selected) != 0 {
		t.Fatal("main selection leaked into sidebar")
	}
}

func TestWorkspaceDraftReorderDoesNotPersistUntilSave(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	if cmd != nil || !m.workspace.dirty || m.workspace.combo.Members[0].ID != "model-b" {
		t.Fatal("member reorder must be a local draft")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if cmd == nil || !m.workspace.busy {
		t.Fatal("save must explicitly issue the owner mutation")
	}
}

func TestWorkspaceDirtyEscapeRequiresDiscardConfirmation(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.workspace.leaving || m.focus != focusMain {
		t.Fatal("dirty exit discarded the workspace without confirmation")
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if !m.workspace.dirty || m.workspace.leaving {
		t.Fatal("declining discard lost draft")
	}
}

func TestWorkspaceDrillDownAndBackPreserveParent(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, ok := m.workspace.owner.payload.(physicalModel); !ok {
		t.Fatal("Enter did not drill into Physical")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if _, ok := m.workspace.owner.payload.(comboModel); !ok || m.workspace.rows.Index() != 1 {
		t.Fatal("back lost parent context/cursor")
	}
}

func TestWorkspaceSavePayloadPreservesPolicies(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	params, err := m.workspace.saveParams()
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(params)
	var saved struct {
		LossPolicy kernel.LossPolicy `json:"lossPolicy"`
		Name       string            `json:"name"`
	}
	if json.Unmarshal(encoded, &saved) != nil || saved.Name != "junior" || len(saved.LossPolicy.Deny) != 1 {
		t.Fatal("workspace save lost exact owner/policy")
	}
}
