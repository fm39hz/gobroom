package tui

import (
	"strings"

	"charm.land/bubbles/v2/list"
	"github.com/charmbracelet/x/ansi"

	"charm.land/lipgloss/v2"
)

func (m *app) mainViewTitle() string {
	name := m.active().definition.label
	if m.workspace != nil {
		name = m.workspace.owner.title
		if name == "" {
			name = m.workspace.owner.key
		}
	}
	return "[0] Main · " + name
}

// splitColumnsWidth is the narrowest main pane that shows members and
// candidates side by side.
const splitColumnsWidth = 42

func (m *app) renderWorkspace() string {
	w := m.workspace
	inner := m.bodyHeight() - 2
	if w == nil {
		m.detail.SetHeight(inner)
		return m.detail.View()
	}
	if w.details {
		m.detail.SetHeight(inner - 1)
		return lipgloss.JoinVertical(lipgloss.Left, ansi.Truncate(boldStyle.Render(w.subject)+muted.Render(" · Esc back"), max(20, m.detail.Width()), "…"), m.detail.View())
	}
	label := w.owner.title
	if label == "" {
		label = w.owner.key
	}
	var names []string
	for p := w; p != nil; p = p.parent {
		names = append([]string{p.owner.title}, names...)
	}
	header := boldStyle.Render(strings.Join(names, " / "))
	if w.dirty {
		header += " · unsaved"
	}
	if w.busy {
		header += " · saving"
	}
	if w.leaving {
		if w.quitAfterLeave {
			return header + "\n\nQuit and discard unsaved changes in the navigation stack? y discard · n/Esc keep editing"
		}
		return header + "\n\nDiscard unsaved changes? y discard · n/Esc keep editing"
	}
	width := max(20, m.detail.Width())
	var notes []string
	if w.err != "" {
		notes = append(notes, errorStyle.Render(ansi.Wrap(w.err, width, "")))
	}
	if m.signInURL() == "" {
		if hint := workspaceNextStep(w); hint != "" {
			notes = append(notes, boldStyle.Render(hint))
		}
	}
	status := workspaceModelStatus(w)
	if status != "" {
		header += "\n" + muted.Render(ansi.Truncate(status, width, "…"))
	}
	help := "j/k rows · Enter drill · e edit row · E owner settings · v details · Esc back"
	if w.leaf {
		help = "j/k scroll · Esc back"
		if _, ok := w.owner.payload.(usageRecord); ok {
			help = "j/k scroll · d full record · Esc back"
		}
	}
	switch w.owner.payload.(type) {
	case connection:
		help = "D sign in / set up · i import models · t test · m add model ID · b enable/disable · v details · Esc back"
	case providerNode:
		help = "Enter open account · n add account · D sign in / set up · t test · b enable/disable · E provider settings · Esc back"
	}
	if w.physical != nil || w.combo != nil {
		help = workspaceModelHelp(w)
		if row := w.selectedEntry(); row != nil {
			summary := row.summary
			if w.column == 0 && w.combo != nil && comboUsesWeights(*w.combo) {
				summary = row.title
			}
			if summary != "" {
				header += "\n" + muted.Render(ansi.Truncate(summary, width, "…"))
			}
		}
	}
	// Rows that depend on the cursor get a fixed space, so moving through a
	// list never moves the list itself.
	help = ansi.Wrap(help, width, "")
	if w.physical != nil || w.combo != nil {
		header = fitBlock(header, width, 3)
		help = fitBlock(help, width, max(3, lipgloss.Height(help)))
	}
	footer := strings.Join(append(notes, muted.Render(help)), "\n")
	height := max(3, inner-lipgloss.Height(header)-lipgloss.Height(footer))
	inMain := m.focus == focusMain
	rowStyle := itemDelegate{selected: w.selected, checks: w.selectable(), summary: w.physical == nil && w.combo == nil, blurred: !inMain || w.column != 0}
	candidateStyle := itemDelegate{selected: w.included, checks: true, blurred: !inMain || w.column != 1}
	w.rows.SetDelegate(rowStyle)
	w.candidates.SetDelegate(candidateStyle)
	var body string
	if w.leaf {
		// The frame already carries the name; a header would only repeat it.
		height = max(3, inner-lipgloss.Height(footer))
		m.detail.SetHeight(height)
		m.detail.SetContent(m.mainPreview(w.owner))
		return strings.Join([]string{fitBlock(m.detail.View(), width, height), footer}, "\n")
	} else if w.physical != nil || w.combo != nil {
		left := max(12, width/2)
		right := max(12, width-left)
		w.rows.SetSize(max(4, left-4), max(2, height-2))
		w.candidates.SetSize(max(4, right-4), max(2, height-2))
		candidateTitle := "Candidates"
		if w.physical != nil {
			candidateTitle = "Matches · C all"
			if w.showAllCandidates {
				candidateTitle = "All routes · C matches"
			} else if len(w.candidateItems) == 0 {
				candidateTitle = "No matches · C all"
			}
		}
		if width < splitColumnsWidth {
			view := w.focusedList()
			view.SetSize(max(6, width-4), max(2, height-2))
			title, style := w.title, rowStyle
			if w.column == 1 {
				title, style = candidateTitle, candidateStyle
			}
			body = frame(frameTitle(title+" · h/l switch", inMain), listView(view, style), listPosition(view), max(12, width-2), height, inMain)
		} else {
			body = lipgloss.JoinHorizontal(lipgloss.Top,
				frame(frameTitle(w.title, inMain && w.column == 0), listView(&w.rows, rowStyle), listPosition(&w.rows), left, height, inMain && w.column == 0),
				frame(frameTitle(candidateTitle, inMain && w.column == 1), listView(&w.candidates, candidateStyle), listPosition(&w.candidates), right, height, inMain && w.column == 1),
			)
		}
	} else if panel := m.signInPanel(width); panel != "" {
		body = panel
	} else {
		w.rows.SetSize(max(10, width), max(1, height-1))
		body = lipgloss.JoinVertical(lipgloss.Left, muted.Render(w.title), listView(&w.rows, rowStyle))
	}
	return strings.Join([]string{header, fitBlock(body, width, height), footer}, "\n")
}

func workspaceModelStatus(w *mainWorkspace) string {
	status := func(kind string, exposed bool, strategy string) string {
		if strategy == "" {
			strategy = "no strategy set"
		}
		return join(kind, exposureText(exposed), strategyMeaning(strategy))
	}
	switch {
	case w.physical != nil:
		return status("Physical", w.physical.Discoverable, w.physical.Policy.Ref.ID)
	case w.combo != nil:
		return status("Combo", w.combo.Discoverable, w.combo.Strategy.Ref.ID)
	}
	return ""
}

func workspaceModelHelp(w *mainWorkspace) string {
	if w.focusedList().FilterState() == list.Filtering {
		return "Type to filter · Enter apply · Esc cancel"
	}
	help := "a add source · h/l columns · j/k move · / filter · v details"
	if w.combo != nil {
		help = "a add member · h/l columns · j/k move · / filter · v details"
	}
	if w.physical != nil {
		help += " · C matches/all"
	}
	if w.column == 1 {
		help += " · Space add/remove"
		if w.combo != nil && w.candidates.FilterState() == list.FilterApplied {
			help += " · A add visible"
		}
	} else {
		help += " · Space select · d remove · J/K reorder"
		if w.physical != nil {
			help += " · f fidelity · s split"
		} else if comboUsesWeights(*w.combo) {
			help += " · +/- weight"
		}
	}
	help += " · E settings · p exposure"
	if w.dirty {
		help += " · Ctrl+S save"
	} else if w.owner.exposed || w.modelID() != "" {
		help += " · x routes · X check request"
	}
	return help + " · Esc back"
}
