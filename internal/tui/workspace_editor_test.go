package tui

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestWorkspaceSettingsJoinMemberDraft(t *testing.T) {
	m := workspaceFixture(t)
	m.focusWorkspace()
	m.Update(tea.KeyPressMsg{Code: 'J', Text: "J"})
	m.Update(tea.KeyPressMsg{Code: 'E', Text: "E"})
	if m.form == nil {
		t.Fatal("settings unavailable with pending member edits")
	}
	m.form.focus(formFieldIndex(m.form, "discoverable"))
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	w := m.workspace
	if cmd != nil || m.form != nil || !w.dirty || !w.combo.Discoverable || w.combo.Members[0].ID != "model-b" {
		t.Fatal("settings must join the reordered draft without sending an upsert")
	}
	if w.owner.payload.(comboModel).Discoverable {
		t.Fatal("draft leaked into committed owner")
	}
}

func TestWorkspaceRouteExplanationIsScopedAndReadable(t *testing.T) {
	m := workspaceFixture(t)
	m.focusWorkspace()
	w := m.workspace
	w.owner.exposed = true
	w.combo.Discoverable = true
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if cmd == nil {
		t.Fatal("exposed model must allow route inspection")
	}
	reply := workspaceCommandMsg{workspace: w, mode: m.mode, result: actionMsg{method: "routes.explain", result: json.RawMessage(`[{"rank":1,"route":{"DisplayPrefix":"vendor","ExternalModel":"model-a"},"usable":false,"reason":"blocked by health/quota"}]`)}}
	w.dirty = true
	m.Update(reply)
	if w.details {
		t.Fatal("late route result replaced the draft")
	}
	w.dirty = false
	m.Update(reply)
	view := m.renderWorkspace()
	if !w.details || !strings.Contains(view, "vendor/model-a") || !strings.Contains(view, "blocked by health/quota") {
		t.Fatalf("missing route explanation: %s", view)
	}
}

func TestWorkspaceStableReferencesRemainReadableAfterRename(t *testing.T) {
	m := workspaceFixture(t)
	m.raw[sectionPhysical] = json.RawMessage(`[{"id":"phy_a","name":"renamed","enabled":true}]`)
	m.raw[sectionComboModels] = json.RawMessage(`[{"id":"cmb_a","name":"junior","members":[{"kind":"physical","id":"phy_a"}],"enabled":true}]`)
	m.rebuildDashboardPane(m.activeContextIndex())
	m.focusWorkspace()
	w := m.workspace
	if len(w.items) != 1 || !strings.Contains(w.items[0].title, "renamed") || len(w.candidateItems) != 1 {
		t.Fatalf("unresolved member or self candidate: %#v", w.items)
	}
	m.toggleWorkspaceMember(w.candidateItems[0])
	if len(w.combo.Members) != 0 {
		t.Fatal("renamed model was duplicated instead of removed")
	}
}

func TestPhysicalSettingsToggleAndRoundRobinCount(t *testing.T) {
	m := workspaceFixture(t)
	m.focusWorkspace()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: 'E', Text: "E"})
	f := m.form
	f.focus(formFieldIndex(f, "allowCompatibleSources"))
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	f.extra["strategyRef"] = kernel.StrategyRef("round-robin-fallback", 1)
	f.inputs[formFieldIndex(f, "policy")].SetValue("round-robin-fallback")
	count := &f.inputs[formFieldIndex(f, "policyOptions")]
	count.SetValue("0")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if m.form == nil {
		t.Fatal("invalid count closed the form")
	}
	count.SetValue("3")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if !m.workspace.physical.AllowCompatibleSources || m.workspace.physical.Policy.Config["stickyLimit"] != float64(3) {
		t.Fatal("settings missing from draft")
	}
}
