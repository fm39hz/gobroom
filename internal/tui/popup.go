package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/fm39hz/gobroom/internal/control"
)

// popup is a question over the panes. The panes stay where they are, so what
// the question is about remains in view.
type popup struct {
	title string
	rows  []string
	note  []string // stays below the rows, also when they scroll
	hints string
	focus int  // the row that must stay visible
	top   bool // focus is the first row to show
	size  int  // smallest number of rows, for content that shrinks while typing
}

const popupWidth = 100

// popupInner is the room for the rows of a popup.
func (m *app) popupInner() (width, height int) {
	return max(10, min(popupWidth, m.width-4)-4), max(3, m.bodyHeight()-4)
}

func padRight(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// wrapRows breaks long rows and says where the focused one went.
func wrapRows(rows []string, width, focus int) (wrapped []string, at int) {
	for index, row := range strings.Split(strings.Join(rows, "\n"), "\n") {
		if index == focus {
			at = len(wrapped)
		}
		wrapped = append(wrapped, strings.Split(ansi.Wrap(row, width, ""), "\n")...)
	}
	return wrapped, at
}

func (m *app) scrollHelp(lines int) {
	width, room := m.popupInner()
	rows, _ := wrapRows(m.helpRows(), width, 0)
	m.helpTop = max(0, min(m.helpTop+lines, len(rows)-room))
}

func (m *app) renderPopup(screen string, p popup) string {
	width, room := m.popupInner()
	note, _ := wrapRows(p.note, width, 0)
	if len(p.note) == 0 {
		note = nil
	}
	room = max(3, room-len(note))
	rows, focus := wrapRows(p.rows, width, p.focus)
	height := min(room, max(len(rows), p.size))
	// A form can be taller than the screen: show the part being edited.
	position := ""
	if len(rows) > height {
		top := max(0, min(focus-height+3, len(rows)-height))
		if p.top {
			top = min(p.focus, len(rows)-height)
		}
		rows = rows[top:]
		position = " · more with j/k"
		if m.mode == modeForm {
			position = " · more below or above"
		}
	}
	hints := ansi.Truncate(p.hints, max(0, width-2-len(position)), "…") + position
	box := frame(accentStyle.Render(p.title), strings.Join(append([]string{fitBlock(strings.Join(rows, "\n"), width, height)}, note...), "\n"), hints, width+4, height+len(note)+2, true)
	return overlay(screen, box, 0, m.width, m.bodyHeight())
}

// currentPopup is the popup of the current mode. The model choice draws its
// own, beside the list it changes.
func (m *app) currentPopup() (popup, bool) {
	if w := m.workspace; m.mode == modeBrowse && m.focus == focusMain && w != nil && w.leaving {
		p := popup{title: "Discard unsaved changes?", rows: []string{"The changes to " + w.owner.title + " are not saved yet."}, hints: "y discard · ctrl+s save · esc keep editing"}
		if w.splitDraft != nil {
			p.title, p.rows = "Discard this split?", []string{"Nothing was moved to " + w.owner.title + " yet."}
		}
		if w.quitAfterLeave {
			p.title = "Quit and discard unsaved changes?"
		}
		return p, true
	}
	if w := m.workspace; m.mode == modeBrowse && m.focus == focusMain && w != nil && w.picking && !w.details {
		return m.candidatePopup(w), true
	}
	switch m.mode {
	case modeForm:
		if m.form != nil {
			return m.formPopup(), true
		}
	case modeCommand:
		return m.menuPopup(), true
	case modeHelp:
		return popup{title: "Keys", rows: m.helpRows(), focus: m.helpTop, top: true, hints: "esc close"}, true
	case modeConfirm:
		return popup{title: "Are you sure?", rows: []string{boldStyle.Render(m.confirmTitle), "", "This is applied at once."}, hints: "y confirm · esc cancel"}, true
	case modeNetworkPicker:
		if m.network != nil && m.network.groups != nil {
			hints := "j/k move · / search · a add · e edit · d delete · esc back"
			if m.network.groups.form != nil {
				hints = "ctrl+n/p move · space mark · ctrl+s save · esc cancel"
			}
			return popup{title: "Quota groups · " + m.network.connectionName, rows: []string{m.quotaGroupView()}, hints: hints}, true
		}
		return popup{title: "Network profile", rows: []string{m.renderNetworkPicker()}, hints: "j/k move · / search · enter apply · d clear · g quota groups · esc back"}, true
	case modeModelImport:
		return m.importPopup(), true
	case modeStrategyPicker:
		detail := "Select a registered strategy to inspect its behavior and supported options."
		if selected, ok := m.strategyPicker.SelectedItem().(entry); ok {
			detail = selected.detail
		}
		_, room := m.popupInner()
		return popup{title: "Strategy", rows: []string{m.strategyPicker.View(), "", detail}, hints: "j/k move · / search · enter select · esc back", size: room}, true
	case modeSourcePicker:
		p := popup{title: "Add members", rows: []string{m.picker.View(), "", muted.Render(fmt.Sprintf("%d marked", len(m.pickerSelected)))}, hints: "space mark · / search · enter apply · esc back"}
		switch m.form.method {
		case control.PhysicalModelsUpsert.Name():
			p.title = "Add sources"
		case control.CustomModelsUpsert.Name():
			p.title = "Which accounts have this model?"
		}
		if m.picker.FilterState() == list.Filtering {
			p.hints = "type to search · ↓ or enter to the list · esc close"
		}
		return p, true
	}
	return popup{}, false
}

// candidatePopup adds sources to a Physical model or members to a Combo.
func (m *app) candidatePopup(w *mainWorkspace) popup {
	width, room := m.popupInner()
	style := itemDelegate{selected: w.included, checks: true, summary: true}
	w.candidates.SetDelegate(style)
	problem := ""
	if w.err != "" {
		problem = ansi.Truncate(w.err, width, "…")
		room--
	}
	w.candidates.SetSize(width, room)
	p := popup{title: "Add sources · the same model comes first", rows: []string{listView(&w.candidates, style)}, size: room}
	if problem != "" {
		p.rows = append([]string{errorStyle.Render(problem)}, p.rows...)
	}
	if w.combo != nil {
		p.title = "Add members"
	}
	if position := listPosition(&w.candidates); position != "" {
		p.title += " · " + position
	}
	p.hints = "space add / remove · v details · enter done · / search · esc close"
	if w.combo != nil {
		p.hints = "space add / remove · A add all shown · s task and cost · v details · enter done · / search · esc close"
	}
	if w.candidates.FilterState() == list.Filtering {
		p.hints = "type to search · ↓ or enter to the list · esc close"
	}
	return p
}

func (m *app) importPopup() popup {
	preview, selected := m.importPreview, 0
	for _, model := range preview.Models {
		if m.importSelected[model.ID] {
			selected++
		}
	}
	completeness := "complete list"
	if !preview.Complete {
		completeness = "incomplete list; absent IDs remain unknown"
	}
	if preview.Truncated {
		completeness += " · review limit reached"
	}
	summary := fmt.Sprintf("%d returned · %d new · %d already imported · %d selected · %s", preview.ModelsFound, len(preview.Models)-len(m.importExisting), len(m.importExisting), selected, completeness)
	if preview.Evidence == control.ModelCatalogProviderRegistry {
		summary = fmt.Sprintf("%d registry candidates · %d assigned to this connection · %d selected · registry does not prove upstream access", preview.ModelsFound, len(preview.AssignedModelIDs), selected)
	} else if !m.importBaselineKnown {
		summary = fmt.Sprintf("%d returned · %d selected · existing catalog not loaded · %s", preview.ModelsFound, selected, completeness)
	}
	return popup{title: "Import models", rows: []string{m.importPicker.View(), "", muted.Render(summary), muted.Render(preview.Endpoint)},
		hints: "space mark · A all shown / none · / search · enter import · esc cancel"}
}

func (m *app) formPopup() popup {
	form := m.form
	width, _ := m.popupInner()
	p := popup{title: form.title, hints: m.formHints(), note: []string{""}}
	if form.problem != "" {
		p.note = append(p.note, errorStyle.Render(strings.ReplaceAll(form.problem, "\n", " ")))
	}
	p.note = append(p.note, muted.Render(ansi.Truncate(form.fieldHelp(), width, "…")))
	for index := range form.fields {
		if !form.visible(index) {
			continue
		}
		if index == form.active {
			p.focus = len(p.rows)
		}
		p.rows = append(p.rows, form.fieldRow(index, width))
	}
	if form.hasMembers() {
		title := "Members"
		switch form.method {
		case control.PhysicalModelsUpsert.Name():
			title = "Sources"
		case control.CustomModelsUpsert.Name():
			title = "Accounts that have it"
		}
		p.rows = append(p.rows, "", boldStyle.Render(title)+when(!form.memberMode, muted.Render("  move down to here to change them")))
		members := m.memberNames(form)
		if len(members) == 0 {
			p.rows = append(p.rows, when(form.memberMode, "› ")+muted.Render(when(!form.memberMode, "  ")+"none yet"))
			if form.memberMode {
				p.focus = len(p.rows) - 1
			}
		}
		for index, member := range members {
			marker := "  "
			if form.memberMode && index == form.memberCursor {
				marker = "› "
				p.focus = len(p.rows)
			}
			p.rows = append(p.rows, marker+fmt.Sprintf("%d. %s", index+1, member))
		}
	}
	if form.setup != nil {
		p.rows = append(p.rows, "", muted.Render("Your input is hidden and not kept. Closing this form does not stop the sign-in."))
	}
	return p
}

// memberNames lists the members of a form by name where the catalog knows them.
func (m *app) memberNames(form *formState) []string {
	labels := form.memberLabels()
	if len(labels) == 0 {
		return nil
	}
	names := map[string]string{}
	if models, err := m.modelClient().Build(workspaceRaw(m.raw, sectionDiscovered), workspaceRaw(m.raw, sectionPhysical), workspaceRaw(m.raw, sectionComboModels)); err == nil {
		for _, row := range models.Discovered {
			names[row.key] = row.title
		}
		for _, row := range slices.Concat(models.Physical, models.Combos) {
			names[row.memberReference().ID] = row.title
		}
	}
	accounts, _ := makeEntries(control.ConnectionsList.Name(), workspaceRaw(m.raw, sectionConnections), m.providers)
	for _, row := range accounts {
		names[row.key] = row.title
	}
	for index, label := range labels {
		kind, id, typed := strings.Cut(label, ":")
		if !typed {
			kind, id = "", label
		}
		id, weight, _ := strings.Cut(id, " ")
		if name := names[id]; name != "" {
			labels[index] = join(name, when(kind != "connection", kind), strings.Trim(weight, "()"))
		}
	}
	return labels
}

func (m *app) formHints() string {
	form := m.form
	if form.setup != nil {
		return "ctrl+n/p move · tab change option · ctrl+s submit · ctrl+o other input · ctrl+x cancel sign-in · esc close"
	}
	save := "ctrl+s save"
	switch {
	case form.method == "routes.preflight.input":
		save = "ctrl+s check routes"
	case form.method == "physical_models.split.input":
		save = "ctrl+s review"
	case form.method == control.UsageDetail.Name():
		save = "ctrl+s show"
	case form.extra["workspaceOwnerEdit"] == true:
		save = "ctrl+s put in the draft"
	}
	hints := "ctrl+n/p move"
	switch {
	case form.memberMode && form.method == control.CustomModelsUpsert.Name():
		hints = "a choose accounts · d remove"
	case form.memberMode:
		hints = "a add · d remove · ctrl+j / ctrl+k move"
	default:
		hints = join(form.fieldKeys(), hints)
	}
	return join(hints, save, "esc cancel")
}
