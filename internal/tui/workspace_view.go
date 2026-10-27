package tui

import (
	"strings"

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
	height := max(4, m.detail.Height()-7)
	var body string
	if w.leaf {
		m.detail.SetContent(m.mainPreview(w.owner))
		body = m.detail.View()
	} else if w.physical != nil || w.combo != nil {
		left := max(12, width/2-2)
		right := max(12, width-left-4)
		w.rows.SetSize(max(4, left-4), max(2, height-3))
		w.candidates.SetSize(max(4, right-4), max(2, height-3))
		if width < 42 {
			view := w.focusedList()
			view.SetSize(max(6, width-4), max(2, height-3))
			title := w.title
			if w.column == 1 {
				title = "Candidates"
			}
			body = panel(title+" · h/l switch", view.View(), max(12, width-2), height, m.focus == focusMain)
		} else {
			body = lipgloss.JoinHorizontal(lipgloss.Top, panel(w.title, w.rows.View(), left, height, w.column == 0 && m.focus == focusMain), panel("Candidates", w.candidates.View(), right, height, w.column == 1 && m.focus == focusMain))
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
	help := "j/k rows · Space select · Enter drill · e edit row · E owner settings · v details · Esc back"
	if w.physical != nil || w.combo != nil {
		help = "h/l column · j/k rows · Space select/add · d remove · J/K reorder · Ctrl-S save · E settings · Esc back"
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, muted.Render(help))
}
