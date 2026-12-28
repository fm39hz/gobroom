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
	if w == nil {
		return m.detail.View()
	}
	if w.details {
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
	height := max(2, m.detail.Height()-9)
	if w.physical != nil {
		height = max(2, height-2)
	}
	var body string
	if w.leaf {
		m.detail.SetContent(m.mainPreview(w.owner))
		body = m.detail.View()
	} else if w.physical != nil || w.combo != nil {
		left := max(12, width/2-2)
		right := max(12, width-left-4)
		w.rows.SetSize(max(4, left-4), max(2, height-3))
		w.candidates.SetSize(max(4, right-4), max(2, height-3))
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
			view.SetSize(max(6, width-4), max(2, height-3))
			title := w.title
			if w.column == 1 {
				title = candidateTitle
			}
			body = panel(title+" · h/l switch", view.View(), max(12, width-2), height, m.focus == focusMain)
		} else {
			body = lipgloss.JoinHorizontal(lipgloss.Top, panel(w.title, w.rows.View(), left, height, w.column == 0 && m.focus == focusMain), panel(candidateTitle, w.candidates.View(), right, height, w.column == 1 && m.focus == focusMain))
		}
	} else {
		w.rows.SetSize(max(10, width-4), height)
		body = lipgloss.JoinVertical(lipgloss.Left, w.title, w.rows.View())
	}
	if w.err != "" {
		body += "\n" + errorStyle.Render(w.err)
	}
	if len(w.items) == 0 && w.physical == nil && w.combo == nil {
		body += "\nNo child records · explicit discovery/setup may be needed"
	}
	status := workspaceModelStatus(w)
	if status != "" {
		header += "\n" + muted.Render(ansi.Truncate(status, width, "…"))
	}
	help := "j/k rows · Space select · Enter drill · e edit row · E owner settings · v details · Esc back"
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
	return lipgloss.JoinVertical(lipgloss.Left, header, body, muted.Render(ansi.Wrap(help, width, "")))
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
	help := "h/l columns · j/k move · / filter · v details"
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
