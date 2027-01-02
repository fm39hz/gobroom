package tui

import (
	"fmt"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

// frameLayout is the one description of where the panes are. Drawing, sizing
// and the mouse all read it, so they cannot disagree. A zero width is a side
// that is not drawn.
type frameLayout struct {
	left, right int
	stacked     bool // the left side shows every block, not just the active one
}

func (m *app) layout() frameLayout {
	width := max(1, m.width)
	half := m.screenMode == 1 && width >= 70
	switch {
	case m.mode != modeBrowse && m.network == nil:
		return frameLayout{right: width}
	case m.screenMode == 2 || width < 90 && !half:
		if m.focus == focusMain {
			return frameLayout{right: width}
		}
		return frameLayout{left: width, stacked: m.screenMode != 2}
	case half:
		left := max(30, width/2)
		return frameLayout{left: left, right: max(24, width-left)}
	default:
		left := max(34, width*36/100)
		return frameLayout{left: left, right: max(24, width-left), stacked: true}
	}
}

const wheelStep = 3

// mainIsText reports whether the main pane shows scrolling text, not a list.
func (m *app) mainIsText() bool {
	return m.workspace == nil || m.workspace.leaf || m.workspace.details
}

// scrollMain moves the main pane without touching focus or the left cursor.
// Text scrolls by lines; a list in the main pane moves its own cursor.
func (m *app) scrollMain(lines int) {
	switch {
	case !m.mainIsText():
		scrollList(m.workspace.focusedList(), lines)
	case lines > 0:
		m.detail.ScrollDown(lines)
	default:
		m.detail.ScrollUp(-lines)
	}
}

func scrollList(view *list.Model, lines int) {
	for ; lines > 0; lines-- {
		view.CursorDown()
	}
	for ; lines < 0; lines++ {
		view.CursorUp()
	}
}

// scrollMainKey handles the keys that scroll the main pane while a left pane
// keeps the focus.
func (m *app) scrollMainKey(name string) bool {
	page := max(2, m.bodyHeight()-4)
	switch name {
	case "J":
		m.scrollMain(1)
	case "K":
		m.scrollMain(-1)
	case "ctrl+d":
		m.scrollMain(page / 2)
	case "ctrl+u":
		m.scrollMain(-page / 2)
	case "pgdown":
		m.scrollMain(page)
	case "pgup":
		m.scrollMain(-page)
	default:
		return false
	}
	return true
}

func (m *app) mainPosition() string {
	if m.mode != modeBrowse || m.lastError != "" {
		return ""
	}
	if m.mainIsText() {
		if m.detail.AtTop() && m.detail.AtBottom() {
			return ""
		}
		return fmt.Sprintf("%.0f%%", 100*m.detail.ScrollPercent())
	}
	if m.workspace.physical != nil || m.workspace.combo != nil {
		return "" // its two columns carry their own positions
	}
	return listPosition(&m.workspace.rows)
}

// dashboardHit finds the block under a line of the left side and the row
// inside its frame; -1 is a border.
func (m *app) dashboardHit(y int) (block, row int) {
	y -= headerRows
	if y < 0 || y >= m.bodyHeight() {
		return -1, -1
	}
	heights := []int{m.bodyHeight()}
	first := m.activePanel
	if m.layout().stacked {
		heights, first = m.dashboardFrameHeights(m.bodyHeight()), 0
		y += m.dashboard.YOffset()
	}
	for index, height := range heights {
		if y < height {
			if y == height-1 {
				y = 0
			}
			return first + index, y - 1
		}
		y -= height
	}
	return -1, -1
}

func (m *app) overMain(mouse tea.Mouse) bool {
	layout := m.layout()
	return layout.right > 0 && mouse.X >= layout.left && mouse.Y >= headerRows && mouse.Y < headerRows+m.bodyHeight()
}

// mouseWheel scrolls the pane under the pointer. Focus never moves.
func (m *app) mouseWheel(mouse tea.Mouse) {
	lines := wheelStep
	switch mouse.Button {
	case tea.MouseWheelDown:
	case tea.MouseWheelUp:
		lines = -wheelStep
	default:
		return
	}
	if m.overMain(mouse) {
		m.wheelMain(mouse.X-m.layout().left-2, lines)
		return
	}
	if m.mode != modeBrowse {
		return
	}
	block, _ := m.dashboardHit(mouse.Y)
	if block < 0 {
		return
	}
	scrollList(&m.panels[m.contextIndex(block, m.activeTabs[block])].list, lines)
	if block == m.activePanel && m.focus == focusDashboard {
		m.syncDetail()
	}
}

func (m *app) wheelMain(column, lines int) {
	switch m.mode {
	case modeBrowse:
		w, inner := m.workspace, m.detail.Width()
		if !m.mainIsText() && (w.physical != nil || w.combo != nil) && inner >= splitColumnsWidth {
			view := &w.rows
			if column >= inner/2 {
				view = &w.candidates
			}
			scrollList(view, lines)
			return
		}
		m.scrollMain(lines)
	case modeSourcePicker:
		scrollList(&m.picker, lines)
	case modeStrategyPicker:
		scrollList(&m.strategyPicker, lines)
	case modeModelImport:
		scrollList(&m.importPicker, lines)
	case modeNetworkPicker:
		if m.network != nil && (m.network.groups == nil || m.network.groups.form == nil) {
			scrollList(&m.picker, lines)
		}
	}
}

// mouseClick focuses the pane under the pointer and, on the left, the row.
func (m *app) mouseClick(mouse tea.Mouse) {
	if mouse.Button != tea.MouseLeft || m.mode != modeBrowse {
		return
	}
	if m.overMain(mouse) {
		if m.focus == focusDashboard {
			settleFilter(&m.active().list)
			m.focusWorkspace()
		}
		return
	}
	block, row := m.dashboardHit(mouse.Y)
	if block < 0 {
		return
	}
	if m.focus == focusMain {
		for w := m.workspace; w != nil; w = w.parent {
			if w.dirty || w.busy || w.splitDraft != nil {
				m.status = "unsaved changes in the main pane · Ctrl+S saves · Esc discards"
				return
			}
		}
		m.fenceWorkspaceInput()
	} else {
		settleFilter(&m.active().list)
	}
	view := &m.panels[m.contextIndex(block, m.activeTabs[block])].list
	if row >= 0 && row < view.Paginator.PerPage {
		if row += view.Paginator.Page * view.Paginator.PerPage; row < len(view.VisibleItems()) {
			view.Select(row)
		}
	}
	m.focusPanel(block)
}

// settleFilter ends typing in a list that is about to lose the focus.
func settleFilter(view *list.Model) {
	if view.FilterState() != list.Filtering {
		return
	}
	if view.FilterValue() == "" {
		view.ResetFilter()
	} else {
		view.SetFilterState(list.FilterApplied)
	}
}
