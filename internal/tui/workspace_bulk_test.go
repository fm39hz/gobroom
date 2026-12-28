package tui

import (
	"testing"

	"charm.land/bubbles/v2/list"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestAddVisibleWorkspaceCandidatesRequiresAppliedFilter(t *testing.T) {
	m := workspaceFixture(t)
	w := m.newWorkspace(entry{key: "junior", payload: comboModel{Name: "junior"}}, nil)
	m.workspace = w
	w.column = 1
	w.candidates.SetFilterText("route-")
	w.candidates.SetFilterState(list.Filtering)

	m.addVisibleWorkspaceCandidates()
	if w.dirty || len(w.combo.Members) != 0 || w.err == "" {
		t.Fatal("bulk add should require an applied candidate filter")
	}
}

func TestAddVisibleWorkspaceCandidatesAddsFilteredMissingModelsInOrder(t *testing.T) {
	m := workspaceFixture(t)
	w := m.newWorkspace(entry{key: "junior", payload: comboModel{
		Name: "junior", Members: []modelReference{{Kind: "physical", ID: "model-a", Weight: 4}},
		Strategy: strategySpec{Ref: kernel.StrategyRef("weighted-fallback", 1)},
	}}, nil)
	m.workspace = w
	w.column = 1
	w.candidates.SetFilterText("model-")
	w.candidates.SetFilterState(list.FilterApplied)

	m.addVisibleWorkspaceCandidates()
	if !w.dirty || len(w.combo.Members) != 2 || w.combo.Members[0].ID != "model-a" || w.combo.Members[0].Weight != 4 {
		t.Fatalf("bulk model add changed existing member: %#v", w.combo.Members)
	}
	if w.combo.Members[1].Kind != "physical" || w.combo.Members[1].ID != "model-b" || w.combo.Members[1].Weight != 1 {
		t.Fatalf("bulk model add lost identity or weighted default: %#v", w.combo.Members[1])
	}
	if m.status != "added 1 visible candidate(s); Ctrl-S commits, Esc discards" {
		t.Fatalf("unexpected add status: %q", m.status)
	}
}
