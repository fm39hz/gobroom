package tui

import (
	"slices"
	"strings"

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
	if w := m.workspace; w != nil && m.focus == focusMain && (w.dirty || w.splitDraft != nil) {
		name += " · ● unsaved draft"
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
	if w.busy {
		header += " · saving"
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
	footer := strings.Join(notes, "\n")
	height := max(3, inner-lipgloss.Height(header))
	if footer != "" {
		height = max(3, height-lipgloss.Height(footer))
	}
	rowStyle := itemDelegate{selected: w.selected, checks: w.selectable(), summary: true, blurred: m.focus != focusMain || w.picking}
	w.rows.SetDelegate(rowStyle)
	var body string
	if w.leaf {
		// The frame already carries the name; a header would only repeat it.
		height = inner
		if footer != "" {
			height = max(3, inner-lipgloss.Height(footer))
		}
		m.detail.SetHeight(height)
		m.detail.SetContent(m.mainPreview(w.owner))
		return joinRows(fitBlock(m.detail.View(), width, height), footer)
	} else if panel := m.signInPanel(width); panel != "" {
		body = panel
	} else {
		w.rows.SetSize(max(10, width), max(1, height-1))
		body = lipgloss.JoinVertical(lipgloss.Left, muted.Render(w.title), listView(&w.rows, rowStyle))
	}
	return joinRows(header, fitBlock(body, width, height), footer)
}

// joinRows stacks blocks and leaves out empty ones.
func joinRows(blocks ...string) string {
	return strings.Join(slices.DeleteFunc(blocks, func(block string) bool { return block == "" }), "\n")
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
