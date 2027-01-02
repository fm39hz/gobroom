package tui

import (
	"cmp"
	"encoding/json"
	"fmt"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

func (m *app) saveWorkspace() tea.Cmd {
	w := m.workspace
	if w == nil || w.busy {
		return nil
	}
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
	if w != nil && w.dirty {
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
			w.leaving = false
			w.quitAfterLeave = false
		case "y", "Y":
			quit := w.quitAfterLeave
			parent := w.parent
			owner := w.owner
			m.workspace = m.newWorkspace(owner, parent)
			if quit {
				return m, tea.Quit
			}
			return m, m.leaveWorkspace()
		}
		return m, nil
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
		updated, cmd := m.detail.Update(msg)
		m.detail = updated
		return m, cmd
	}
	if w.leaf {
		switch k {
		case "j", "k", "up", "down", "pgup", "pgdown", "ctrl+d", "ctrl+u":
			updated, cmd := m.detail.Update(msg)
			m.detail = updated
			return m, cmd
		case "g", "home":
			m.detail.GotoTop()
			return m, nil
		case "G", "end":
			m.detail.GotoBottom()
			return m, nil
		}
	}
	view := w.focusedList()
	if view.FilterState() == list.Filtering {
		*view, _ = updateSearchList(*view, msg)
		return m, nil
	}
	switch k {
	case "esc":
		if w.splitDraft != nil {
			m.workspace = w.parent
			m.status = "split draft discarded; source unchanged"
			m.resize()
			return m, nil
		}
		return m, m.leaveWorkspace()
	case "q":
		for current := w; current != nil; current = current.parent {
			if current.busy {
				w.err = "a save is still pending; wait before quitting"
				return m, nil
			}
			if current.dirty {
				w.leaving = true
				w.quitAfterLeave = true
				return m, nil
			}
		}
		return m, tea.Quit
	case "ctrl+c":
		return m, tea.Quit
	case "h", "left":
		w.column = 0
		return m, nil
	case "l", "right":
		if w.physical != nil || w.combo != nil {
			w.column = 1
		}
		return m, nil
	case "v":
		row := w.selectedEntry()
		if row == nil {
			row = &w.owner
		}
		m.showDetails(*row)
		return m, nil
	case "enter":
		if w.leaf {
			return m, nil
		}
		row := w.selectedEntry()
		if row == nil {
			return m, nil
		}
		if _, missing := row.payload.(workspaceMissingReference); missing {
			w.err = "reference unavailable; cannot navigate"
			return m, nil
		}
		depth := 0
		for current := w; current != nil; current = current.parent {
			depth++
		}
		if depth >= 16 {
			w.err = "maximum context depth reached"
			return m, nil
		}
		m.fenceWorkspaceInput()
		m.workspace = m.newWorkspace(*row, w)
		m.resize()
		return m, nil
	case "E":
		return m, m.editWorkspaceOwner()
	case "ctrl+s":
		return m, m.saveWorkspace()
	case "s":
		if w.physical != nil {
			return m, m.beginPhysicalSplit()
		}
	case "p":
		if w.busy || w.conflict || w.unavailable {
			w.err = "workspace is saving, changed or unavailable; reload/discard before editing"
			return m, nil
		}
		if w.physical != nil {
			w.physical.Discoverable = !w.physical.Discoverable
			w.dirty = true
			m.status = "exposure staged with workspace edits; Ctrl-S commits, Esc discards"
			return m, nil
		}
		if w.combo != nil {
			w.combo.Discoverable = !w.combo.Discoverable
			w.dirty = true
			m.status = "exposure staged with workspace edits; Ctrl-S commits, Esc discards"
			return m, nil
		}
	case "o", "y":
		if cmd := m.signInKey(k); cmd != nil {
			return m, cmd
		}
	case "C":
		if w.physical != nil {
			w.showAllCandidates = !w.showAllCandidates
			m.buildWorkspace(w)
			return m, nil
		}
	case "X":
		if w.physical != nil || w.combo != nil {
			return m, m.openWorkspacePreflight()
		}
	case "x":
		if w.physical != nil || w.combo != nil {
			return m, m.explainWorkspaceRoutes()
		}
	case "r":
		return m, m.refreshWorkspace()
	case "?":
		m.mode = modeHelp
		return m, nil
	}
	if w.busy || w.conflict || w.unavailable {
		w.err = "workspace is saving, changed or unavailable; reload/discard before editing"
		return m, nil
	}
	if k == "a" && (w.physical != nil || w.combo != nil) {
		return m, m.searchWorkspaceCandidates()
	}
	if k == "A" && w.column == 1 && w.combo != nil {
		m.addVisibleWorkspaceCandidates()
		return m, nil
	}
	if w.leaf {
		switch value := w.owner.payload.(type) {
		case usageRecord:
			if k == "d" {
				m.form = newUsageDetailForm(value.ID)
				m.mode = modeForm
				m.resize()
				return m, nil
			}
		case extensions.Descriptor:
			if k == "n" {
				m.form = newTransformBindingForm(value, m.raw[sectionExtensionCatalog], nil)
				m.mode = modeForm
				m.resize()
				return m, nil
			}
		}
	}
	if msg.Key().Code == tea.KeySpace {
		row := w.selectedEntry()
		if row == nil || !w.selectable() {
			return m, nil
		}
		if w.column == 1 && (w.physical != nil || w.combo != nil) {
			m.toggleWorkspaceMember(*row)
			return m, nil
		}
		if w.selected[row.key] {
			delete(w.selected, row.key)
		} else {
			w.selected[row.key] = true
		}
		return m, nil
	}
	switch k {
	case "J", "K":
		m.moveWorkspaceMember(k == "J")
		return m, nil
	case "d":
		if w.column == 0 && (w.physical != nil || w.combo != nil) {
			m.removeWorkspaceMembers()
			return m, nil
		}
	case "+", "=", "-":
		m.weightWorkspaceMember(k != "-")
		return m, nil
	case "f":
		if w.physical != nil && w.column == 0 {
			m.cycleWorkspaceFidelity()
			return m, nil
		}
		m.groupWorkspaceRoutes()
		return m, nil
	case "e":
		return m, m.editWorkspaceEntry()
	case "b":
		account, ok := w.owner.payload.(connection)
		if !ok {
			if row := w.selectedEntry(); row != nil {
				account, ok = row.payload.(connection)
			}
		}
		if ok {
			return m, m.beginWorkspaceMutation(w, control.ConnectionsUpdate.Name(), map[string]any{"id": account.ID, "enabled": !account.Enabled})
		}
	case "n", "c":
		if _, ok := w.owner.payload.(providerNode); ok {
			return m, m.createWorkspaceConnection()
		}
	case "i":
		if owner, ok := w.owner.payload.(connection); ok {
			return m, m.previewConnectionModels(owner)
		}
	case "N":
		if owner, ok := w.owner.payload.(connection); ok {
			return m, m.openNetworkPickerFor(owner)
		}
		if row := w.selectedEntry(); row != nil {
			if owner, ok := row.payload.(connection); ok {
				return m, m.openNetworkPickerFor(owner)
			}
		}
	case "T":
		m.probeWorkspaceRoute()
		return m, nil
	case "D":
		return m, m.startWorkspaceSetup()
	case "O":
		return m, m.cancelWorkspaceSetup()
	case "m":
		if owner, ok := w.owner.payload.(connection); ok {
			m.form = newCustomModelForm(owner.ProviderNodeID, []string{owner.ID}, nil)
			m.mode = modeForm
			m.resize()
			return m, nil
		}
	case "t":
		if value, ok := w.owner.payload.(connection); ok {
			return m, m.testConnection(value)
		}
		if row := w.selectedEntry(); row != nil {
			if value, ok := row.payload.(connection); ok {
				return m, m.testConnection(value)
			}
		}
	}
	updated, cmd := updateSearchList(*view, msg)
	*view = updated
	return m, cmd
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
	switch row.payload.(type) {
	case control.TransformBinding:
		value := row.payload.(control.TransformBinding)
		descriptor, ok := findTransformDescriptor(m.raw[sectionExtensionCatalog], value.TransformRef)
		if !ok {
			return nil
		}
		m.form = newTransformBindingForm(descriptor, m.raw[sectionExtensionCatalog], &value)
		m.mode = modeForm
		m.resize()
		return nil
	case connection:
		section = sectionConnections
	case providerNode:
		section = sectionProviders
	case physicalModel:
		section = sectionPhysical
	case comboModel:
		section = sectionComboModels
	default:
		m.status = "this row has no metadata editor"
		return nil
	}
	m.form = newResourceForm(int(section), &row, "")
	if m.form != nil {
		m.mode = modeForm
		m.resize()
	}
	return nil
}

func (m *app) createWorkspaceConnection() tea.Cmd {
	owner, ok := m.workspace.owner.payload.(providerNode)
	if !ok {
		return nil
	}
	m.form = newConnectionFormWithMetadata(owner, m.providerCatalog)
	m.mode = modeForm
	m.resize()
	return nil
}

func (m *app) refreshWorkspace() tea.Cmd {
	return tea.Batch(m.fetch(sectionProviders), m.fetch(sectionConnections), m.fetch(sectionModels), m.fetch(sectionDiscovered), m.fetch(sectionPhysical), m.fetch(sectionComboModels), m.fetch(sectionStandings))
}
