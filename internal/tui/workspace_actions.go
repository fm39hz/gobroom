package tui

import (
	"cmp"
	"encoding/json"
	"fmt"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

func (m *app) saveWorkspace() tea.Cmd {
	w := m.workspace
	if w == nil || w.busy {
		return nil
	}
	w.picking = false
	params, err := w.saveParams()
	if err != nil {
		w.err = err.Error()
		return nil
	}
	method := control.PhysicalModelsUpsert.Name()
	if w.splitDraft != nil {
		method = control.PhysicalModelsSplit.Name()
		params, err = splitDraftParams(*w.splitDraft, *w.physical)
		if err != nil {
			w.err = err.Error()
			return nil
		}
	}
	if w.combo != nil {
		method = control.ComboModelsUpsert.Name()
	}
	return m.beginWorkspaceMutation(w, method, params)
}

func (m *app) beginWorkspaceMutation(w *mainWorkspace, method string, params map[string]any) tea.Cmd {
	w.busy = true
	w.epoch++
	epoch := w.epoch
	command := m.invoke(method, params)
	return func() tea.Msg {
		result, ok := command().(actionMsg)
		if !ok {
			return workspaceActionMsg{workspace: w, epoch: epoch, method: method, err: fmt.Errorf("unexpected workspace response")}
		}
		return workspaceActionMsg{workspace: w, epoch: epoch, method: method, result: result.result, err: result.err}
	}
}

func (m *app) handleWorkspaceAction(msg workspaceActionMsg) tea.Cmd {
	w := msg.workspace
	if w == nil || !w.busy || w.epoch != msg.epoch {
		return nil
	}
	w.busy = false
	if w.splitDraft != nil {
		if m.workspace != w {
			w.err = "split response arrived after leaving its review workspace"
			return nil
		}
		if msg.err != nil {
			w.err = "split failed; draft retained"
			return nil
		}
		var result physicalSplitResult
		if err := json.Unmarshal(msg.result, &result); err != nil || result.Source.Name != w.splitDraft.Source || result.Target.Name != w.physical.Name {
			w.err = "split response did not match this review draft"
			return nil
		}
		parent := w.parent
		m.fenceWorkspaceInput()
		m.workspace = parent
		m.status = "physical split committed; refreshing source and target"
		return tea.Batch(m.fetch(sectionPhysical), m.fetch(sectionDiscovered), m.fetch(sectionComboModels))
	}
	if msg.err != nil {
		w.err = "save failed; draft retained"
		return nil
	}
	w.dirty = false
	w.conflict = false
	w.err = ""
	if w.physical != nil {
		var value physicalModel
		if json.Unmarshal(msg.result, &value) == nil && value.Name == w.physical.Name {
			w.owner.payload = value
			w.owner.exposed = value.Discoverable
			w.physical = &value
		}
	}
	if w.combo != nil {
		var value comboModel
		if json.Unmarshal(msg.result, &value) == nil && value.Name == w.combo.Name {
			w.owner.payload = value
			w.owner.exposed = value.Discoverable
			w.combo = &value
		}
	}
	w.base, _ = json.Marshal(w.owner.payload)
	m.status = "workspace saved; refreshing committed configuration"
	return m.refreshAfter(msg.method)
}

func (m *app) focusWorkspace() {
	if m.workspace == nil {
		if owner := m.dashboardEntry(); owner != nil {
			m.workspace = m.newWorkspace(*owner, nil)
		}
	}
	m.focus = focusMain
	m.resize()
}

func (m *app) showDetails(row entry) {
	m.detail.SetContent(m.mainPreview(row))
	m.detail.GotoTop()
	m.workspace.details, m.workspace.subject = true, cmp.Or(row.publicName, row.routeRef, row.title)
}

// showListDetails opens the details of the row selected in the left list, which
// the main view otherwise replaces with that row's members. Esc goes back to
// the list.
func (m *app) showListDetails() {
	row := m.dashboardEntry()
	if row == nil {
		return
	}
	m.focusWorkspace()
	if w := m.workspace; w != nil && !w.leaf {
		m.showDetails(*row)
		w.detailsFromList = true
	}
}

func (m *app) leaveWorkspace() tea.Cmd {
	w := m.workspace
	if w != nil && (w.dirty || w.splitDraft != nil) {
		w.leaving = true
		return nil
	}
	if w != nil && w.parent != nil {
		m.fenceWorkspaceInput()
		m.workspace = w.parent
		m.resize()
		return nil
	}
	m.focus = focusDashboard
	m.fenceWorkspaceInput()
	m.syncDetail()
	return nil
}

func (m *app) updateWorkspaceKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	w := m.workspace
	if w == nil {
		if msg.String() == "esc" {
			m.focus = focusDashboard
		}
		return m, nil
	}
	k := msg.String()
	if w.leaving {
		switch k {
		case "n", "esc":
			w.leaving, w.quitAfterLeave = false, false
		case "ctrl+s":
			w.leaving, w.quitAfterLeave = false, false
			return m, m.saveWorkspace()
		case "y", "Y":
			quit := w.quitAfterLeave
			if w.splitDraft != nil {
				m.workspace = w.parent
				m.status = "split draft discarded; source unchanged"
				m.resize()
			} else {
				m.workspace = m.newWorkspace(w.owner, w.parent)
			}
			if quit {
				return m, m.quit() // a parent can hold a draft too
			}
			if w.splitDraft != nil {
				return m, nil
			}
			return m, m.leaveWorkspace()
		}
		return m, nil
	}
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	if w.details {
		if k == "esc" || k == "v" {
			w.details = false
			if w.detailsFromList {
				w.detailsFromList = false
				return m, m.leaveWorkspace()
			}
			return m, nil
		}
		if cmd, ok := m.runKey(k); ok {
			return m, cmd
		}
		if keyMeanings[k] != "" {
			m.unknownKey(k)
			return m, nil
		}
		updated, cmd := m.detail.Update(msg)
		m.detail = updated
		return m, cmd
	}
	if w.picking {
		return m, m.updateCandidateKey(msg)
	}
	view := &w.rows
	if view.FilterState() == list.Filtering {
		*view, _ = updateSearchList(*view, msg)
		return m, nil
	}
	switch k {
	case "esc":
		return m, m.leaveWorkspace()
	case "n", "N":
		if !nextMatch(view, k == "N") {
			m.status = "n and N walk through the matches of / · a adds"
		}
		return m, nil
	case "o", "y":
		if cmd := m.signInKey(k); cmd != nil {
			return m, cmd
		}
	}
	if block := dashboardPaneForKey(k); block >= 0 {
		m.leaveForBlock(block)
		return m, nil
	}
	if m.scrollMainKey(k) {
		return m, nil
	}
	if msg.Key().Code == tea.KeySpace {
		return m, m.runAction(action{draft: true, run: do((*app).markWorkspaceRow)})
	}
	if cmd, ok := m.runKey(k); ok {
		return m, cmd
	}
	if w.leaf {
		switch k {
		case "j", "k", "up", "down":
			updated, cmd := m.detail.Update(msg)
			m.detail = updated
			return m, cmd
		case "g", "home":
			m.detail.GotoTop()
		case "G", "end":
			m.detail.GotoBottom()
		default:
			m.unknownKey(k)
		}
		return m, nil
	}
	if !listKey(k) {
		m.unknownKey(k)
		return m, nil
	}
	updated, cmd := updateSearchList(*view, msg)
	*view = updated
	return m, cmd
}

// updateCandidateKey handles the popup that adds sources or members. Its
// changes go into the draft at once, like every other edit of an open model.
func (m *app) updateCandidateKey(msg tea.KeyPressMsg) tea.Cmd {
	w, k := m.workspace, msg.String()
	view := &w.candidates
	if view.FilterState() == list.Filtering {
		switch k {
		case "esc":
			w.picking = false
		case "enter":
			settleFilter(view)
		case "down", "up":
			settleFilter(view)
			scrollList(view, map[string]int{"down": 1, "up": -1}[k])
		default:
			*view, _ = updateSearchList(*view, msg)
		}
		return nil
	}
	switch k {
	case "esc":
		w.picking = false
		return nil
	case "enter":
		// Enter on the first hit is enough to add one row.
		if row := w.selectedEntry(); row != nil && !w.picked && !w.included[row.key] {
			m.runAction(action{draft: true, run: do((*app).markWorkspaceRow)})
		}
		w.picking = false
		return nil
	case "n", "N":
		nextMatch(view, k == "N")
		return nil
	}
	if msg.Key().Code == tea.KeySpace {
		return m.runAction(action{draft: true, run: do((*app).markWorkspaceRow)})
	}
	if m.scrollMainKey(k) {
		return nil
	}
	if cmd, ok := m.runKey(k); ok {
		return cmd
	}
	if !listKey(k) {
		m.unknownKey(k)
		return nil
	}
	updated, cmd := updateSearchList(*view, msg)
	*view = updated
	return cmd
}

// markWorkspaceRow marks a row for an action, or adds and removes a candidate.
func (m *app) markWorkspaceRow() {
	w := m.workspace
	row := w.selectedEntry()
	switch {
	case row == nil || !w.selectable():
	case w.picking:
		w.picked = true
		m.toggleWorkspaceMember(*row)
	case w.selected[row.key]:
		delete(w.selected, row.key)
	default:
		w.selected[row.key] = true
	}
}

// leaveForBlock goes from the main view to a left block, unless that would lose
// a draft.
func (m *app) leaveForBlock(block int) bool {
	for w := m.workspace; w != nil; w = w.parent {
		if w.dirty || w.busy || w.splitDraft != nil {
			m.status = "unsaved changes in the main pane · Ctrl+S saves · Esc discards"
			return false
		}
	}
	m.fenceWorkspaceInput()
	m.focusPanel(block)
	return true
}

// drill opens the selected row inside the current one.
func (m *app) drill() {
	w := m.workspace
	if w.leaf {
		return
	}
	row := w.selectedEntry()
	if row == nil {
		return
	}
	if _, missing := row.payload.(workspaceMissingReference); missing {
		w.err = "reference unavailable; cannot navigate"
		return
	}
	depth := 0
	for current := w; current != nil; current = current.parent {
		depth++
	}
	if depth >= 16 {
		w.err = "maximum context depth reached"
		return
	}
	m.fenceWorkspaceInput()
	m.workspace = m.newWorkspace(*row, w)
	m.resize()
}

func (m *app) editWorkspaceOwner() tea.Cmd {
	w := m.workspace
	if w == nil {
		return nil
	}
	if w.busy || w.unavailable || w.conflict {
		w.err = "save or discard the membership draft before editing metadata"
		return nil
	}
	if w.physical != nil || w.combo != nil {
		row := w.owner
		if w.physical != nil {
			row.payload = *w.physical
		} else {
			row.payload = *w.combo
		}
		m.openEntryForm(row)
		if m.form != nil {
			if m.form.extra == nil {
				m.form.extra = map[string]any{}
			}
			m.form.extra["workspaceOwnerEdit"] = true
		}
		return nil
	}
	if w.dirty {
		w.err = "save or discard the membership draft before editing metadata"
		return nil
	}
	return m.openEntryForm(w.owner)
}

func (m *app) editWorkspaceEntry() tea.Cmd {
	if row := m.workspace.selectedEntry(); row != nil {
		return m.openEntryForm(*row)
	}
	return nil
}

func (m *app) openEntryForm(row entry) tea.Cmd {
	section := sectionID(-1)
	switch value := row.payload.(type) {
	case control.TransformBinding:
		descriptor, ok := findTransformDescriptor(m.raw[sectionExtensionCatalog], value.TransformRef)
		if !ok {
			m.status = "transform descriptor unavailable; refresh catalog"
			return nil
		}
		m.openForm(newTransformBindingForm(descriptor, m.raw[sectionExtensionCatalog], &value))
		return nil
	case discoveredRoute:
		if value.Kind != "custom" {
			m.status = "the provider lists this model; only IDs you added can be edited"
			return nil
		}
		assigned := make([]string, 0)
		for _, item := range value.ConnectionAvailability {
			if item.Status == "assigned" {
				assigned = append(assigned, item.ConnectionID)
			}
		}
		m.openForm(newCustomModelForm(value.ProviderNodeID, assigned, &catalogModel{ID: value.ID, NodeID: value.ProviderNodeID, Kind: value.Kind, ExternalID: value.ExternalID, DisplayName: value.DisplayName, Profile: value.Profile, Limits: value.Limits, ConnectionIDs: assigned}))
		return nil
	case connection:
		section = sectionConnections
	case providerNode:
		section = sectionProviders
	case physicalModel:
		section = sectionPhysical
	case comboModel:
		section = sectionComboModels
	}
	if section < 0 {
		m.openForm(nil)
		return nil
	}
	m.openForm(newResourceForm(int(section), &row, ""))
	return nil
}

func (m *app) createWorkspaceConnection() tea.Cmd {
	owner, ok := m.workspace.owner.payload.(providerNode)
	if !ok {
		return nil
	}
	m.openForm(newConnectionFormWithMetadata(owner, m.providerCatalog))
	return nil
}

func (m *app) refreshWorkspace() tea.Cmd {
	return tea.Batch(m.fetch(sectionProviders), m.fetch(sectionConnections), m.fetch(sectionModels), m.fetch(sectionDiscovered), m.fetch(sectionPhysical), m.fetch(sectionComboModels), m.fetch(sectionStandings))
}
