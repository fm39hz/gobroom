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

func (m *app) renderWorkspace() string {
	w := m.workspace
	inner := m.bodyHeight() - 2
	if w == nil {
		m.detail.SetHeight(inner)
		return m.detail.View()
	}
	if w.details {
		m.detail.SetHeight(inner - 1)
		return lipgloss.JoinVertical(lipgloss.Left, "Details · Esc returns to workspace", m.detail.View())
	}
	label := w.owner.title
	if label == "" {
		label = w.owner.key
	}
	var names []string
	for p := w; p != nil; p = p.parent {
		names = append([]string{p.owner.title}, names...)
	}
	header := lipgloss.NewStyle().Bold(true).Render(strings.Join(names, " / "))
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
			notes = append(notes, lipgloss.NewStyle().Bold(true).Render(hint))
		}
	}
	status := workspaceModelStatus(w)
	if status != "" {
		header += "\n" + muted.Render(ansi.Truncate(status, width, "…"))
	}
	help := "j/k rows · Space select · Enter drill · e edit row · E owner settings · v details · Esc back"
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
				if w.physical != nil {
					summary = strings.Replace(summary, " · efforts ", "\nefforts ", 1)
					summary = strings.Replace(summary, " · context ", "\ncontext ", 1)
				}
				for _, line := range strings.Split(summary, "\n") {
					header += "\n" + muted.Render(ansi.Truncate(line, width, "…"))
				}
			}
		}
	}
	// Rows that depend on the cursor get a fixed space, so moving through a
	// list never moves the list itself.
	help = ansi.Wrap(help, width, "")
	if w.physical != nil {
		header = fitBlock(header, width, 5)
		help = fitBlock(help, width, max(3, lipgloss.Height(help)))
	} else if w.combo != nil {
		header = fitBlock(header, width, 3)
		help = fitBlock(help, width, max(3, lipgloss.Height(help)))
	}
	footer := strings.Join(append(notes, muted.Render(help)), "\n")
	height := max(3, inner-lipgloss.Height(header)-lipgloss.Height(footer))
	var body string
	if w.leaf {
		m.detail.SetHeight(height)
		m.detail.SetContent(m.mainPreview(w.owner))
		body = m.detail.View()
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
		if width < 42 {
			view := w.focusedList()
			view.SetSize(max(6, width-4), max(2, height-2))
			title := w.title
			if w.column == 1 {
				title = candidateTitle
			}
			body = panel(title+" · h/l switch", view.View(), max(12, width-2), height, m.focus == focusMain)
		} else {
			body = lipgloss.JoinHorizontal(lipgloss.Top, panel(w.title, w.rows.View(), left, height, w.column == 0 && m.focus == focusMain), panel(candidateTitle, w.candidates.View(), right, height, w.column == 1 && m.focus == focusMain))
		}
	} else if panel := m.signInPanel(width); panel != "" {
		body = panel
	} else {
		w.rows.SetSize(max(10, width-4), max(1, height-1))
		body = lipgloss.JoinVertical(lipgloss.Left, w.title, w.rows.View())
	}
	return strings.Join([]string{header, fitBlock(body, width, height), footer}, "\n")
}

func workspaceModelStatus(w *mainWorkspace) string {
	if w.physical != nil {
		visibility := "private"
		if w.physical.Discoverable {
			visibility = "exposed"
		}
		strategy := w.physical.Policy.Ref.ID
		if strategy == "" {
			strategy = "unspecified policy"
		}
		meaning := strategy
		if strategy == "priority-fallback" {
			meaning = "Account priority · lower first"
		}
		if strategy == "ordered-fallback" {
			meaning += " (listed order)"
		}
		return "Physical · API: " + visibility + " · " + meaning
	}
	if w.combo != nil {
		visibility := "private"
		if w.combo.Discoverable {
			visibility = "exposed"
		}
		strategy := w.combo.Strategy.Ref.ID
		if strategy == "" {
			strategy = "unspecified strategy"
		}
		meaning := strategy
		switch strategy {
		case "ordered-fallback":
			meaning += " (listed order)"
		case "weighted-fallback":
			meaning += " (weights set relative share)"
		}
		return "Combo · API: " + visibility + " · " + meaning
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
