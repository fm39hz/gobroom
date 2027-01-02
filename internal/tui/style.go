package tui

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Every color and text style of the TUI is declared here. Views pick a role;
// they never build a style of their own.
var (
	accent = lipgloss.Color("2") // the terminal theme's green

	plainStyle    = lipgloss.NewStyle()
	boldStyle     = plainStyle.Bold(true)
	muted         = plainStyle.Foreground(lipgloss.Color("#777777"))
	errorStyle    = plainStyle.Foreground(lipgloss.Color("#C07070"))
	selectedStyle = boldStyle.Reverse(true)
	accentStyle   = boldStyle.Foreground(accent)
	frameStyle    = plainStyle.Foreground(lipgloss.Color("#555555"))
	activeFrame   = plainStyle.Foreground(accent)
)

func frameTitle(title string, focused bool) string {
	if focused {
		return accentStyle.Render(title)
	}
	return boldStyle.Render(title)
}

// panel draws a frame around content with a plain title.
func panel(title, content string, width, height int, focused bool) string {
	return frame(frameTitle(title, focused), content, "", width, height, focused)
}

// frame draws a border of exactly width × height cells with a styled title in
// its top edge and a position such as "3 of 12" in its bottom edge. Content
// that does not fit is cut, never allowed to stretch the frame.
func frame(title, content, position string, width, height int, focused bool) string {
	width, height = max(4, width), max(2, height)
	line := frameStyle
	if focused {
		line = activeFrame
	}
	border := lipgloss.RoundedBorder()
	top := line.Render(border.TopLeft + border.Top)
	if title = ansi.Truncate(title, max(0, width-6), "…"); title != "" {
		top += " " + title + " "
	}
	top += line.Render(strings.Repeat(border.Top, max(0, width-1-lipgloss.Width(top))) + border.TopRight)
	rows := []string{top}
	if height > 2 {
		wrapped := plainStyle.Width(width - 4).Render(content)
		side := line.Render(border.Left)
		for _, row := range strings.Split(fitBlock(wrapped, width-4, height-2), "\n") {
			rows = append(rows, side+" "+row+" "+side)
		}
	}
	if position != "" {
		position = " " + position + " "
	}
	if lipgloss.Width(position) > width-4 {
		position = ""
	}
	bottom := line.Render(border.BottomLeft + strings.Repeat(border.Bottom, width-3-lipgloss.Width(position)))
	if position != "" {
		bottom += muted.Render(position)
	}
	bottom += line.Render(border.Bottom + border.BottomRight)
	return strings.Join(append(rows, bottom), "\n")
}

// overlay draws a box over the middle of the columns from left on; the rest of
// the screen stays.
func overlay(screen, box string, left, width, height int) string {
	x, y := left+max(0, (width-lipgloss.Width(box))/2), max(0, (height-lipgloss.Height(box))/2)
	return lipgloss.NewCompositor(lipgloss.NewLayer(screen), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
}

// fitBlock cuts or pads text to exactly width × height cells.
func fitBlock(text string, width, height int) string {
	rows := strings.Split(text, "\n")
	for len(rows) < height {
		rows = append(rows, "")
	}
	rows = rows[:height]
	for index, row := range rows {
		rows[index] = fitLine(row, width)
	}
	return strings.Join(rows, "\n")
}

func fitLine(row string, width int) string {
	row = ansi.Truncate(row, width, "…")
	return row + strings.Repeat(" ", max(0, width-lipgloss.Width(row)))
}

func keyLine(keyName, description string) string {
	return boldStyle.Render(keyName) + "  " + muted.Render(description)
}

// listTop is the first row on screen. Lists move by pages, but the last page is
// filled up from the one before instead of leaving the pane half empty.
func listTop(view *list.Model) int {
	page := max(1, view.Paginator.PerPage)
	return max(0, min(view.Paginator.Page*page, len(view.VisibleItems())-page))
}

// listView draws a list with its last page filled up. Whatever the list shows
// above its rows, such as the filter box, stays.
func listView(view *list.Model, delegate itemDelegate) string {
	items, top, page := view.VisibleItems(), listTop(view), max(1, view.Paginator.PerPage)
	lines := strings.Split(view.View(), "\n")
	if top == view.Paginator.Page*page || len(lines) < page {
		return strings.Join(lines, "\n")
	}
	lines = lines[:len(lines)-page]
	for index := top; index < top+page; index++ {
		var row strings.Builder
		delegate.Render(&row, *view, index, items[index])
		lines = append(lines, row.String())
	}
	return strings.Join(lines, "\n")
}

func listPosition(view *list.Model) string {
	total := len(view.VisibleItems())
	if total == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d", min(view.Index()+1, total), total)
}

// itemDelegate draws one list row. Only lists whose rows can be marked with
// Space set checks; a box anywhere else would promise an action that is not
// there.
type itemDelegate struct {
	selected map[string]bool
	checks   bool
	summary  bool // append the row's muted summary after its title
	blurred  bool // the list is not focused: its cursor is only a hint
}

func (itemDelegate) Height() int                         { return 1 }
func (itemDelegate) Spacing() int                        { return 0 }
func (itemDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d itemDelegate) Render(writer io.Writer, model list.Model, index int, item list.Item) {
	value, ok := item.(entry)
	if !ok {
		return
	}
	width := max(8, model.Width())
	marker := "  "
	if index == model.Index() {
		marker = "› "
	}
	if d.checks {
		if d.selected[value.key] {
			marker += "[x] "
		} else {
			marker += "[ ] "
		}
	}
	if value.mark != "" {
		marker += value.mark + " "
	}
	title := ansi.Truncate(marker+value.title, width, "…")
	summary := ""
	if room := width - lipgloss.Width(title) - 2; d.summary && value.summary != "" && room >= 8 {
		summary = "  " + ansi.Truncate(value.summary, room, "…")
	}
	row := ""
	switch {
	case index != model.Index():
		row = title + muted.Render(summary)
	case d.blurred:
		row = boldStyle.Render(title) + muted.Render(summary)
	default:
		row = selectedStyle.Render(fitLine(title+summary, width))
	}
	_, _ = fmt.Fprint(writer, row)
}
