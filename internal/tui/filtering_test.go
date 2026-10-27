package tui

import (
	"testing"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

func TestTUICatalogSearchKeepsCursorWhenEditingMiddle(t *testing.T) {
	model := newApp("/tmp/unused-filter.sock")
	model.width, model.height = 120, 40
	model.resize()
	model.active().list.SetItems([]list.Item{entry{key: "model", title: "axbc"}})
	for _, key := range []tea.KeyPressMsg{{Code: '/', Text: "/"}, {Code: 'a', Text: "abc"}, {Code: tea.KeyLeft}, {Code: tea.KeyLeft}, {Code: 'x', Text: "x"}} {
		model.Update(key)
	}
	input := model.active().list.FilterInput
	if input.Value() != "axbc" || input.Position() != 2 {
		t.Fatalf("editing filter moved cursor: value=%q position=%d", input.Value(), input.Position())
	}
}

func TestTUICatalogSearchFiltersActualVisibleRows(t *testing.T) {
	for _, target := range []string{"dashboard", "import", "sources", "strategies", "combo-members", "combo-candidates"} {
		t.Run(target, func(t *testing.T) {
			model := newApp("/tmp/unused-filter.sock")
			model.width, model.height = 120, 40
			model.resize()
			items := []list.Item{entry{key: "other", title: "other/model"}, entry{key: "needle", title: "needle/model"}}
			var picker *list.Model
			switch target {
			case "dashboard":
				picker = &model.active().list
			case "import":
				model.mode = modeModelImport
				picker = &model.importPicker
			case "sources":
				model.mode = modeSourcePicker
				picker = &model.picker
			case "strategies":
				model.mode = modeStrategyPicker
				picker = &model.strategyPicker
			case "combo-members":
				model.workspace = model.newWorkspace(entry{key: "role", payload: comboModel{Name: "role"}}, nil)
				model.focus = focusMain
				picker = &model.workspace.rows
			case "combo-candidates":
				model.workspace = model.newWorkspace(entry{key: "role", payload: comboModel{Name: "role"}}, nil)
				model.focus = focusMain
				model.workspace.column = 1
				picker = &model.workspace.candidates
			}
			picker.SetItems(items)
			apply := func(key tea.KeyPressMsg) {
				_, cmd := model.Update(key)
				if cmd == nil {
					return
				}
				var deliver func(tea.Cmd)
				deliver = func(command tea.Cmd) {
					if command == nil {
						return
					}
					switch msg := command().(type) {
					case tea.BatchMsg:
						for _, child := range msg {
							deliver(child)
						}
					case list.FilterMatchesMsg:
						model.Update(msg)
					}
				}
				deliver(cmd)
			}
			apply(tea.KeyPressMsg{Code: '/', Text: "/"})
			apply(tea.KeyPressMsg{Code: 'n', Text: "needle"})
			apply(tea.KeyPressMsg{Code: tea.KeyEnter})
			visible := picker.VisibleItems()
			if len(visible) != 1 || visible[0].(entry).key != "needle" {
				t.Fatalf("search changed text but did not filter catalog: visible=%d", len(visible))
			}
		})
	}
}
