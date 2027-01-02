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
	if w.physical != nil || w.combo != nil {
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
	if w.physical != nil || w.combo != nil {
		header = fitBlock(header, width, 3)
	}
	footer := strings.Join(notes, "\n")
	height := max(3, inner-lipgloss.Height(header))
	if footer != "" {
		height = max(3, height-lipgloss.Height(footer))
	}
	inMain := m.focus == focusMain
	rowStyle := itemDelegate{selected: w.selected, checks: w.selectable(), summary: w.physical == nil && w.combo == nil, blurred: !inMain || w.column != 0}
	candidateStyle := itemDelegate{selected: w.included, checks: true, blurred: !inMain || w.column != 1}
	w.rows.SetDelegate(rowStyle)
	w.candidates.SetDelegate(candidateStyle)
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
