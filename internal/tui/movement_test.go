package tui

import (
	"testing"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

func ctrl(m *app, key rune) { m.Update(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl}) }

func TestCtrlNAndPMoveLikeTheArrows(t *testing.T) {
	rows := []list.Item{entry{key: "a", title: "alpha"}, entry{key: "b", title: "beta"}, entry{key: "c", title: "gamma"}}
	lists := map[string]func(*app) *list.Model{
		"block":    func(m *app) *list.Model { return &m.active().list },
		"members":  func(m *app) *list.Model { m.mode = modeSourcePicker; return &m.picker },
		"strategy": func(m *app) *list.Model { m.mode = modeStrategyPicker; return &m.strategyPicker },
		"import":   func(m *app) *list.Model { m.mode = modeModelImport; return &m.importPicker },
	}
	for name, open := range lists {
		m := workspaceFixture(t)
		m.focus = focusDashboard
		view := open(m)
		view.SetItems(rows)
		view.SetSize(60, 12)
		view.Select(0)
		ctrl(m, 'n')
		ctrl(m, 'n')
		ctrl(m, 'p')
		if view.Index() != 1 {
			t.Errorf("%s: row %d after Ctrl+N Ctrl+N Ctrl+P, want 1", name, view.Index())
		}
		// While typing a search, the same keys go to the matches.
		view.Select(0)
		press(m, "/")
		press(m, "a")
		ctrl(m, 'n')
		if view.Index() != 1 || view.FilterState() != list.FilterApplied || view.FilterValue() != "a" {
			t.Errorf("%s: searching: row %d state %v query %q", name, view.Index(), view.FilterState(), view.FilterValue())
		}
	}
}

func TestCtrlNAndPMoveInFormsAndChoices(t *testing.T) {
	m := editProvider(t)
	first := m.form.active
	ctrl(m, 'n')
	if m.form.active == first {
		t.Error("Ctrl+N did not reach the next field")
	}
	ctrl(m, 'p')
	if m.form.active != first {
		t.Error("Ctrl+P did not go back")
	}

	m = workspaceFixture(t)
	m.mode = modeHelp
	m.height = 10
	ctrl(m, 'n')
	if m.helpTop != 1 {
		t.Errorf("help is at line %d, want 1", m.helpTop)
	}
}

func TestQuotaGroupFormMovesWithTheSameKeys(t *testing.T) {
	m := workspaceFixture(t)
	groups := &quotaGroupManagerState{connections: []connection{{ID: "a"}, {ID: "b"}}}
	m.network = &networkPickerState{groups: groups}
	groups.form = newQuotaGroupForm(nil, groups.connections)
	form, move := groups.form, func(code rune) { m.updateQuotaGroupFormKey(movementKey(tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl})) }
	for range form.inputs {
		move('n')
	}
	if !groups.editingMembers {
		t.Fatal("Ctrl+N does not reach the accounts")
	}
	move('n')
	if form.memberCursor != 1 {
		t.Errorf("account %d is selected, want 1", form.memberCursor)
	}
	move('p')
	if form.memberCursor != 0 {
		t.Errorf("account %d is selected, want 0", form.memberCursor)
	}
}

func TestSetupChoicesUseTabLikeOtherForms(t *testing.T) {
	m := workspaceFixture(t)
	view, action, catalog := setupFormFixture(t, `{"type":"object","properties":{"method":{"enum":["code","device"]},"note":{"type":"string"}},"required":["method"],"additionalProperties":false}`)
	form, err := newSetupActionForm(view, action, catalog)
	if err != nil {
		t.Fatal(err)
	}
	m.mode, m.form = modeForm, form
	for index, field := range form.setup.fields {
		if len(field.choices) > 0 {
			form.focus(index)
		}
	}
	active := form.active
	press(m, "tab")
	if form.inputs[active].Value() != "code" {
		t.Errorf("Tab chose %q", form.inputs[active].Value())
	}
	ctrl(m, 'n')
	if m.form.active == active || form.inputs[active].Value() != "code" {
		t.Errorf("Ctrl+N should move to another field: active %d, value %q", m.form.active, form.inputs[active].Value())
	}
}

func TestTabChangesTheOptionAndNeverMoves(t *testing.T) {
	m := editProvider(t)
	press(m, "tab") // the name is text
	if m.form.active != 0 || m.status != tabHasNoOption {
		t.Errorf("Tab on a text field: active %d, status %q", m.form.active, m.status)
	}
	protocol := formFieldIndex(m.form, "protocol")
	m.form.focus(protocol)
	before := at(m, "protocol")
	press(m, "tab")
	if at(m, "protocol") == before || m.form.active != protocol {
		t.Errorf("Tab left %q at field %d", at(m, "protocol"), m.form.active)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if at(m, "protocol") != before {
		t.Errorf("Shift+Tab went to %q, want %q", at(m, "protocol"), before)
	}
	m.form.focus(formFieldIndex(m.form, moreField.key))
	press(m, "tab")
	if at(m, moreField.key) != "true" {
		t.Error("Tab does not open More settings")
	}
}

func TestFieldsAndMembersAreOneCircle(t *testing.T) {
	m := workspaceFixture(t)
	m.openForm(newPhysicalModelForm([]routeReference{{RouteID: "a"}, {RouteID: "b"}}))
	ctrl(m, 'p')
	if !m.form.memberMode || m.form.memberCursor != 1 {
		t.Fatalf("up from the first field: members %v at %d", m.form.memberMode, m.form.memberCursor)
	}
	press(m, "j")
	if !m.form.memberMode {
		t.Fatal("j left the list, so the next j would be typed into a field")
	}
	ctrl(m, 'n')
	if m.form.memberMode || m.form.active != 0 {
		t.Errorf("down from the last member: members %v, field %d", m.form.memberMode, m.form.active)
	}
}
