package tui

import (
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestWorkspaceExposureStagesWithExistingEditsUntilSave(t *testing.T) {
	for _, kind := range []string{"physical", "combo"} {
		t.Run(kind, func(t *testing.T) {
			m := workspaceFixture(t)
			physical := physicalModel{Name: "model-a", Sources: []routeReference{{RouteID: "route-a", Fidelity: "exact"}}, Policy: strategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Enabled: true}
			combo := comboModel{Name: "junior", Members: []modelReference{{Kind: "physical", ID: "model-a"}}, Strategy: strategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Enabled: true}
			if kind == "physical" {
				m.workspace = m.newWorkspace(entry{key: "model-a", payload: physical}, nil)
			} else {
				m.workspace = m.newWorkspace(entry{key: "junior", payload: combo}, nil)
			}
			m.focus = focusMain
			w := m.workspace
			w.dirty = true
			initial := false
			if w.physical != nil {
				initial = w.physical.Discoverable
			} else {
				initial = w.combo.Discoverable
			}

			_, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
			if cmd != nil || !w.dirty {
				t.Fatal("exposure should join the draft without submitting it")
			}
			params, err := w.saveParams()
			if err != nil {
				t.Fatal(err)
			}
			var saved struct {
				Discoverable bool `json:"discoverable"`
			}
			encoded, _ := json.Marshal(params)
			if json.Unmarshal(encoded, &saved) != nil || saved.Discoverable == initial {
				t.Fatal("staged exposure was not included in the owner save payload")
			}

			_, cmd = m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if cmd == nil || !w.busy {
				t.Fatal("Ctrl-S should submit the combined workspace draft")
			}
		})
	}
}
