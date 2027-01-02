package tui

import (
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

// memberKeys are the members of a form as the picker knows them.
func (f *formState) memberKeys() []string {
	var keys []string
	for _, source := range f.typedSources {
		keys = append(keys, source.RouteID)
	}
	for _, member := range f.typedMembers {
		keys = append(keys, modelReferenceKey(member))
	}
	return append(keys, f.typedConnectionIDs...)
}

// setMembers keeps the chosen members in their order and appends the new ones.
func (f *formState) setMembers(rows []entry, chosen map[string]bool) {
	had := f.memberKeys()
	f.typedSources = slices.DeleteFunc(f.typedSources, func(source routeReference) bool { return !chosen[source.RouteID] })
	f.typedMembers = slices.DeleteFunc(f.typedMembers, func(member modelReference) bool { return !chosen[modelReferenceKey(member)] })
	f.typedConnectionIDs = slices.DeleteFunc(f.typedConnectionIDs, func(id string) bool { return !chosen[id] })
	for _, row := range rows {
		if !chosen[row.key] || slices.Contains(had, row.key) {
			continue
		}
		switch f.method {
		case control.PhysicalModelsUpsert.Name():
			f.typedSources = append(f.typedSources, userAssertedAlias(row.key))
		case control.ComboModelsUpsert.Name():
			f.typedMembers = append(f.typedMembers, row.memberReference())
		case control.CustomModelsUpsert.Name():
			f.typedConnectionIDs = append(f.typedConnectionIDs, row.key)
		}
	}
	f.memberCursor = max(0, f.memberCount()-1)
}

// memberChoices lists what the members of the open form can be, keyed the way
// the form refers to them.
func (m *app) memberChoices() ([]entry, error) {
	form := m.form
	if form.method == control.CustomModelsUpsert.Name() {
		rows, err := makeEntries(control.ConnectionsList.Name(), workspaceRaw(m.raw, sectionConnections), m.providers)
		return slices.DeleteFunc(rows, func(row entry) bool {
			value, ok := row.payload.(connection)
			return !ok || value.ProviderNodeID != form.extra["providerNodeId"]
		}), err
	}
	models, err := m.modelClient().Build(workspaceRaw(m.raw, sectionDiscovered), workspaceRaw(m.raw, sectionPhysical), workspaceRaw(m.raw, sectionComboModels))
	if err != nil || form.method == control.PhysicalModelsUpsert.Name() {
		return models.Discovered, err
	}
	rows := slices.Concat(models.Physical, models.Combos)
	rows = slices.DeleteFunc(rows, func(row entry) bool { return row.modelKind == "combo" && row.modelRef == form.extra["name"] })
	for index := range rows {
		rows[index].key = modelReferenceKey(rows[index].memberReference())
	}
	return rows, nil
}

// openMemberPicker chooses the members of the open form from a list.
func (m *app) openMemberPicker() tea.Cmd {
	accounts := m.form.method == control.CustomModelsUpsert.Name()
	rows, err := m.memberChoices()
	switch {
	case err != nil:
		m.form.problem = err.Error()
		return nil
	case len(rows) == 0:
		m.form.problem = "there is nothing to add yet; import models into an account first"
		if accounts {
			m.form.problem = "this provider has no account yet"
		}
		return nil
	}
	m.picker.ResetFilter()
	clear(m.pickerSelected)
	for _, id := range m.form.memberKeys() {
		m.pickerSelected[id] = true
	}
	m.setPickerItems(rows)
	m.picker.GoToStart()
	m.picker.SetDelegate(itemDelegate{selected: m.pickerSelected, checks: true, summary: true})
	m.mode = modeSourcePicker
	m.resize()
	if accounts {
		return nil // a handful of rows needs no search
	}
	updated, cmd := updateSearchList(m.picker, tea.KeyPressMsg{Code: '/', Text: "/"})
	m.picker = updated
	return cmd
}

// applyMemberPicker puts the marked rows into the form. Without any change
// Enter takes the highlighted row, as in the popup of an open model.
func (m *app) applyMemberPicker() {
	before := map[string]bool{}
	for _, id := range m.form.memberKeys() {
		before[id] = true
	}
	if row, ok := m.picker.SelectedItem().(entry); ok && maps.Equal(before, m.pickerSelected) && (len(before) == 0 || m.form.method != control.CustomModelsUpsert.Name()) {
		m.pickerSelected[row.key] = true
	}
	m.form.setMembers(m.sourceItems, m.pickerSelected)
	m.form.problem, m.mode = "", modeForm
	m.resize()
}
