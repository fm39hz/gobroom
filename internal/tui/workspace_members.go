package tui

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/list"
	"github.com/fm39hz/gobroom/internal/control"
)

func (m *app) addVisibleWorkspaceCandidates() {
	w := m.workspace
	if w == nil {
		return
	}
	if w.combo == nil {
		w.err = "bulk adding visible candidates is available only for Combo models"
		return
	}
	if w.column != 1 {
		w.err = "focus the candidates pane before adding visible candidates"
		return
	}
	if w.busy || w.conflict || w.unavailable {
		w.err = "workspace is saving, changed or unavailable; reload/discard before editing"
		return
	}
	if w.candidates.FilterState() != list.FilterApplied || strings.TrimSpace(w.candidates.FilterValue()) == "" {
		w.err = "apply a nonempty candidate filter before bulk adding"
		return
	}

	visible := w.candidates.VisibleItems()
	added := 0
	existing := make(map[string]bool, len(w.combo.Members))
	for _, member := range w.combo.Members {
		existing[modelReferenceKey(member)] = true
	}
	for _, item := range visible {
		row, ok := item.(entry)
		if !ok || (row.modelKind != "physical" && row.modelKind != "combo") || row.modelRef == "" {
			continue
		}
		ref := row.memberReference()
		key := modelReferenceKey(ref)
		if existing[key] {
			continue
		}
		if comboUsesWeights(*w.combo) {
			ref.Weight = 1
		}
		w.combo.Members = append(w.combo.Members, ref)
		existing[key] = true
		added++
	}
	if added == 0 {
		w.err = ""
		m.status = "no new visible candidates to add"
		return
	}
	w.dirty = true
	w.err = ""
	m.buildWorkspace(w)
	m.status = "added " + strconv.Itoa(added) + " visible candidate(s); Ctrl-S commits, Esc discards"
}

func (m *app) toggleWorkspaceMember(row entry) {
	w := m.workspace
	if _, missing := row.payload.(workspaceMissingReference); missing {
		return
	}
	if w.physical != nil {
		route, ok := row.payload.(discoveredRoute)
		if !ok {
			return
		}
		for i, ref := range w.physical.Sources {
			if ref.RouteID == route.ID {
				w.physical.Sources = append(w.physical.Sources[:i], w.physical.Sources[i+1:]...)
				w.dirty = true
				m.buildWorkspace(w)
				return
			}
		}
		w.physical.Sources = append(w.physical.Sources, userAssertedAlias(route.ID))
	} else if w.combo != nil {
		if row.modelKind != "physical" && row.modelKind != "combo" {
			return
		}
		ref := row.memberReference()
		for i, member := range w.combo.Members {
			if member.Kind == ref.Kind && member.ID == ref.ID {
				w.combo.Members = append(w.combo.Members[:i], w.combo.Members[i+1:]...)
				w.dirty = true
				m.buildWorkspace(w)
				return
			}
		}
		if comboUsesWeights(*w.combo) {
			ref.Weight = 1
		}
		w.combo.Members = append(w.combo.Members, ref)
	} else {
		return
	}
	w.dirty = true
	m.buildWorkspace(w)
}

func (m *app) moveWorkspaceMember(down bool) {
	w := m.workspace
	if w.column != 0 {
		return
	}
	row := w.selectedEntry()
	if row == nil {
		return
	}
	index := -1
	for i, item := range w.items {
		if item.key == row.key {
			index = i
			break
		}
	}
	delta := -1
	if down {
		delta = 1
	}
	target := index + delta
	if index < 0 || target < 0 || target >= len(w.items) {
		return
	}
	if w.combo != nil {
		w.combo.Members[index], w.combo.Members[target] = w.combo.Members[target], w.combo.Members[index]
	} else if w.physical != nil {
		w.physical.Sources[index], w.physical.Sources[target] = w.physical.Sources[target], w.physical.Sources[index]
	} else {
		return
	}
	w.dirty = true
	m.buildWorkspace(w)
}

func (m *app) removeWorkspaceMembers() {
	w := m.workspace
	remove := func(item entry) bool {
		if len(w.selected) > 0 {
			return w.selected[item.key]
		}
		row := w.selectedEntry()
		return row != nil && row.key == item.key
	}
	if w.combo != nil {
		members := make([]modelReference, 0, len(w.items))
		for i, item := range w.items {
			if !remove(item) {
				members = append(members, w.combo.Members[i])
			}
		}
		w.combo.Members = members
	} else if w.physical != nil {
		sources := make([]routeReference, 0, len(w.items))
		for i, item := range w.items {
			if !remove(item) {
				sources = append(sources, w.physical.Sources[i])
			}
		}
		w.physical.Sources = sources
	} else {
		return
	}
	clear(w.selected)
	w.dirty = true
	m.buildWorkspace(w)
}

func (m *app) weightWorkspaceMember(increase bool) {
	w := m.workspace
	if w.combo == nil || w.column != 0 || !comboUsesWeights(*w.combo) {
		return
	}
	row := w.selectedEntry()
	if row == nil {
		return
	}
	for i, item := range w.items {
		if item.key == row.key {
			weight := max(1, w.combo.Members[i].Weight)
			if increase {
				weight++
			} else {
				weight = max(1, weight-1)
			}
			w.combo.Members[i].Weight = weight
			w.dirty = true
			m.buildWorkspace(w)
			return
		}
	}
}

func (m *app) cycleWorkspaceFidelity() {
	w := m.workspace
	row := w.selectedEntry()
	if row == nil {
		return
	}
	for i, item := range w.items {
		if item.key != row.key {
			continue
		}
		ref := &w.physical.Sources[i]
		cycle := map[control.SourceFidelity]control.SourceFidelity{"": "exact", "exact": "alias", "alias": "compatible", "compatible": "dynamic", "dynamic": "unknown", "unknown": "exact"}
		ref.Fidelity = cycle[ref.Fidelity]
		if ref.Fidelity == "alias" && len(ref.Evidence) == 0 {
			*ref = userAssertedAlias(ref.RouteID)
		}
		w.dirty = true
		m.buildWorkspace(w)
		return
	}
}
