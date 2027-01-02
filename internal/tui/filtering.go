package tui

import (
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

// Compute catalog matches through Bubbles' synchronous binding. These lists
// live in a multiplexed app, not as the top-level Bubble Tea model: unscoped
// async FilterMatchesMsg replies can otherwise be dropped or reach a different
// picker after navigation. No provider I/O runs in this UI-only operation.
func updateSearchList(current list.Model, msg tea.Msg) (list.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && current.FilterState() == list.Filtering {
		// Moving into the matches ends the typing and keeps the search.
		switch key.String() {
		case "down":
			settleFilter(&current)
			current.CursorDown()
			return current, nil
		case "up":
			settleFilter(&current)
			current.CursorUp()
			return current, nil
		}
	}
	previous := current.FilterValue()
	updated, cmd := current.Update(msg)
	if updated.FilterValue() != previous {
		state := updated.FilterState()
		cursor := updated.FilterInput.Position()
		updated.SetFilterText(updated.FilterValue())
		updated.SetFilterState(state)
		updated.FilterInput.SetCursor(cursor)
		return updated, nil // discard the superseded asynchronous filter command
	}
	return updated, cmd
}

func setSearchItems(current *list.Model, items []list.Item) tea.Cmd {
	state, filter := current.FilterState(), current.FilterValue()
	cmd := current.SetItems(items)
	if state != list.Unfiltered {
		current.SetFilterText(filter)
		current.SetFilterState(state)
		return nil
	}
	return cmd
}
