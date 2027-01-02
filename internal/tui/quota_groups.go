package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

type quotaGroup = control.QuotaGroup
type quotaGroupsView = control.QuotaGroupsView
type quotaGroupManagerState struct {
	ready, pending, saving, editingMembers bool
	revision                               uint64
	groups                                 []quotaGroup
	connections                            []connection
	form                                   *quotaGroupForm
	ownerEpoch                             uint64
}
type quotaGroupForm struct {
	inputs             [3]textinput.Model
	values             [3]string
	originalGeneration string
	creating           bool
	members            map[string]bool
	preservedMembers   []string
	memberCursor       int
	fieldCursor        int
}
type quotaGroupResultMsg struct {
	epoch        uint64
	connectionID string
	pane         int
	method       string
	view         quotaGroupsView
	connections  []connection
	err          error
}

func (m *app) openQuotaGroups() tea.Cmd {
	if !m.networkContextCurrent() {
		return nil
	}
	m.networkEpoch++
	s := &quotaGroupManagerState{pending: true, ownerEpoch: m.networkEpoch}
	m.network.groups = s
	m.picker.ResetFilter()
	_ = setSearchItems(&m.picker, nil)
	m.status = "loading contextual quota groups…"
	r := quotaGroupResultMsg{epoch: m.networkEpoch, connectionID: m.network.connectionID, pane: m.network.pane, method: control.NetworkQuotaGroupsList.Name()}
	path := m.ipcPath
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		response, err := control.Do(ctx, path, control.Request{ID: "gobroom", Method: r.method})
		if err == nil {
			encoded, e := json.Marshal(response.Result)
			if e != nil {
				err = e
			} else {
				err = json.Unmarshal(encoded, &r.view)
			}
		}
		if err == nil {
			response, err = control.Do(ctx, path, control.Request{ID: "gobroom", Method: control.ConnectionsList.Name()})
			if err == nil {
				encoded, e := json.Marshal(response.Result)
				if e != nil {
					err = e
				} else {
					err = json.Unmarshal(encoded, &r.connections)
				}
			}
		}
		r.err = err
		return r
	}
}

func (m *app) handleQuotaGroupResult(r quotaGroupResultMsg) tea.Cmd {
	if !m.networkContextCurrent() || m.network == nil || r.epoch != m.networkEpoch || r.pane != m.network.pane || r.connectionID != m.network.connectionID || m.network.groups == nil || m.network.groups.ownerEpoch != r.epoch {
		return nil
	}
	s := m.network.groups
	if r.method == control.NetworkQuotaGroupsUpsert.Name() || r.method == control.NetworkQuotaGroupsDelete.Name() {
		s.saving = false
		if r.err != nil {
			message := strings.ToLower(r.err.Error())
			if strings.Contains(message, "conflict") || strings.Contains(message, "revision") || strings.Contains(message, "generation") {
				if r.method == control.NetworkQuotaGroupsUpsert.Name() {
					m.status = "quota group revision/generation conflict · draft retained; reload before retrying"
				} else {
					m.status = "quota group revision/generation conflict · reload before retrying"
				}
			} else {
				m.status = "quota group save failed · draft retained"
			}
			return nil
		}
		m.status = "quota group saved · reload to observe the new revision"
		return m.openQuotaGroups()
	}
	if !s.pending {
		return nil
	}
	s.pending = false
	if r.err != nil {
		m.status = "quota group list unavailable · Esc returns; g retries"
		return nil
	}
	s.revision = r.view.Revision
	s.groups = r.view.Groups
	s.connections = r.connections
	s.ready = true
	items := make([]list.Item, 0, len(s.groups))
	selected := 0
	foundContext := false
	for _, g := range s.groups {
		members := make([]string, 0, len(g.Connections))
		related := false
		for _, id := range g.Connections {
			found := false
			for _, c := range s.connections {
				if c.ID == id {
					members = append(members, c.Name)
					found = true
					if id == m.network.connectionID {
						related = true
					}
					break
				}
			}
			if !found {
				members = append(members, "Unavailable existing connection")
			}
		}
		items = append(items, entry{key: g.ID, title: fmt.Sprintf("%s · %s", g.ID, g.Budget), summary: fmt.Sprintf("generation %s · %d connections", g.Generation, len(g.Connections)), detail: fmt.Sprintf("Quota group %s\nGeneration %s\nBudget %s\nConnections\n  %s", g.ID, g.Generation, g.Budget, strings.Join(members, "\n  ")), payload: g, filterValue: g.ID + " " + g.Generation + " " + g.Budget + " " + strings.Join(members, " ")})
		if related && !foundContext {
			selected = len(items) - 1
			foundContext = true
		}
	}
	_ = setSearchItems(&m.picker, items)
	if len(items) > 0 {
		m.picker.Select(selected)
	}
	m.status = "contextual quota groups · n create · e edit · d delete"
	m.resize()
	return nil
}

func newQuotaGroupForm(group *quotaGroup, connections []connection) *quotaGroupForm {
	f := &quotaGroupForm{members: map[string]bool{}, creating: group == nil}
	for i, placeholder := range []string{"group id", "generation", "budget window"} {
		in := textinput.New()
		in.Prompt = ""
		in.Placeholder = placeholder
		in.CharLimit = 128
		in.SetWidth(56)
		f.inputs[i] = in
	}
	if group != nil {
		f.values = [3]string{group.ID, group.Generation, group.Budget}
		f.originalGeneration = group.Generation
		known := map[string]bool{}
		for _, c := range connections {
			known[c.ID] = true
		}
		for _, id := range group.Connections {
			if known[id] {
				f.members[id] = true
			} else {
				f.preservedMembers = append(f.preservedMembers, id)
			}
		}
	}
	for i := range f.inputs {
		f.inputs[i].SetValue(f.values[i])
	}
	f.inputs[0].Focus()
	return f
}

func (m *app) beginQuotaGroupForm(group *quotaGroup) {
	if m.network == nil || m.network.groups == nil || !m.network.groups.ready || m.network.groups.saving {
		return
	}
	m.network.groups.form = newQuotaGroupForm(group, m.network.groups.connections)
	m.network.groups.editingMembers = false
	if group == nil {
		m.status = "new quota group · Ctrl+N / Ctrl+P move · Ctrl+S saves"
	} else {
		m.status = "edit quota group · generation and all members prefilled"
	}
}

func (m *app) updateQuotaGroupKey(msg tea.KeyPressMsg) tea.Cmd {
	s := m.network.groups
	if s == nil {
		return nil
	}
	if msg.String() == "esc" && s.form == nil {
		previous := m.network
		owner, ok := previous.owner.payload.(connection)
		if !ok {
			m.closeNetworkPicker()
			return nil
		}
		command := m.openNetworkPickerFor(owner)
		m.network.parentFocus = previous.parentFocus
		m.network.workspace = previous.workspace
		return command
	}
	if s.pending || s.saving {
		return nil
	}
	if s.form != nil {
		return m.updateQuotaGroupFormKey(msg)
	}
	if m.picker.FilterState() == list.Filtering {
		updated, cmd := updateSearchList(m.picker, msg)
		m.picker = updated
		return cmd
	}
	if !s.ready {
		if msg.String() == "g" {
			return m.openQuotaGroups()
		}
		if msg.String() == "esc" {
			m.closeNetworkPicker()
		}
		return nil
	}
	switch msg.String() {
	case "a":
		m.beginQuotaGroupForm(nil)
		return nil
	case "e":
		item, ok := m.picker.SelectedItem().(entry)
		if !ok {
			return nil
		}
		g, ok := item.payload.(quotaGroup)
		if !ok {
			return nil
		}
		m.beginQuotaGroupForm(&g)
		return nil
	case "d":
		item, ok := m.picker.SelectedItem().(entry)
		if !ok {
			return nil
		}
		g, ok := item.payload.(quotaGroup)
		if !ok {
			return nil
		}
		m.confirmTitle = fmt.Sprintf("Delete quota group %s (generation %s)?", g.ID, g.Generation)
		m.confirmMethod = control.NetworkQuotaGroupsDelete.Name()
		m.confirmAction = "deleting quota group"
		revision, generation := s.revision, g.Generation
		m.confirmParams = quotaGroupParams(control.QuotaGroupDelete{ID: g.ID, ExpectedRevision: &revision, ExpectedGeneration: &generation})
		m.mode = modeConfirm
		return nil
	case "g":
		return m.openQuotaGroups()
	}
	updated, cmd := updateSearchList(m.picker, msg)
	m.picker = updated
	return cmd
}

func (m *app) updateQuotaGroupFormKey(msg tea.KeyPressMsg) tea.Cmd {
	s, f := m.network.groups, m.network.groups.form
	switch msg.String() {
	case "esc":
		s.form = nil
		s.editingMembers = false
		return nil
	case "tab", "shift+tab":
		m.status = tabHasNoOption
		return nil
	case "down":
		if !s.editingMembers || f.memberCursor >= len(s.connections)-1 {
			s.focusField(1)
			return nil
		}
	case "up":
		if !s.editingMembers || f.memberCursor <= 0 {
			s.focusField(-1)
			return nil
		}
	case "ctrl+s":
		for i := range f.inputs {
			f.values[i] = strings.TrimSpace(f.inputs[i].Value())
		}
		members := append([]string(nil), f.preservedMembers...)
		for _, c := range s.connections {
			if f.members[c.ID] {
				members = append(members, c.ID)
			}
		}
		if f.values[0] == "" || f.values[1] == "" || f.values[2] == "" || len(members) == 0 {
			m.status = "quota group requires id, generation, budget, and at least one selected connection"
			return nil
		}
		mutation := control.QuotaGroupMutation{QuotaGroup: control.QuotaGroup{ID: f.values[0], Generation: f.values[1], Budget: f.values[2], Connections: members}, ExpectedRevision: &s.revision}
		if !f.creating {
			generation := f.originalGeneration
			mutation.ExpectedGeneration = &generation
		}
		params := quotaGroupParams(mutation)
		s.saving = true
		r := quotaGroupResultMsg{epoch: m.networkEpoch, connectionID: m.network.connectionID, pane: m.network.pane, method: control.NetworkQuotaGroupsUpsert.Name()}
		path := m.ipcPath
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, r.err = control.Do(ctx, path, control.Request{ID: "gobroom", Method: r.method, Params: params})
			return r
		}
	}
	if s.editingMembers {
		switch msg.String() {
		case "j", "down":
			f.memberCursor = min(f.memberCursor+1, max(0, len(s.connections)-1))
		case "k", "up":
			f.memberCursor = max(0, f.memberCursor-1)
		case " ", "space":
			if len(s.connections) > 0 {
				c := s.connections[f.memberCursor]
				f.members[c.ID] = !f.members[c.ID]
			}
		case "d":
			if len(s.connections) > 0 {
				delete(f.members, s.connections[f.memberCursor].ID)
			}
		}
		return nil
	}
	v, cmd := f.inputs[f.fieldCursor].Update(msg)
	f.inputs[f.fieldCursor] = v
	return cmd
}

// focusField walks the text fields and then the list of accounts, in a circle.
func (s *quotaGroupManagerState) focusField(delta int) {
	f := s.form
	if f.fieldCursor < len(f.inputs) {
		f.inputs[f.fieldCursor].Blur()
	}
	stops := len(f.inputs) + 1
	f.fieldCursor = (f.fieldCursor + delta + stops) % stops
	s.editingMembers = f.fieldCursor == len(f.inputs)
	switch {
	case !s.editingMembers:
		f.inputs[f.fieldCursor].Focus()
	case delta > 0:
		f.memberCursor = 0
	default:
		f.memberCursor = max(0, len(s.connections)-1)
	}
}

func quotaGroupParams(value any) map[string]any {
	encoded, _ := json.Marshal(value)
	params := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	_ = decoder.Decode(&params)
	return params
}

func (m *app) quotaGroupView() string {
	s := m.network.groups
	if s == nil {
		return m.renderNetworkPicker()
	}
	if s.form != nil {
		f := s.form
		lines := []string{muted.Render("Accounts that share one budget at the provider."), ""}
		for i, label := range []string{"ID", "Generation", "Budget window"} {
			marker, style := "  ", muted
			if !s.editingMembers && i == f.fieldCursor {
				marker, style = "› ", accentStyle
			}
			lines = append(lines, style.Render(marker+padRight(label, len("Budget window")))+"  "+f.inputs[i].View())
		}
		lines = append(lines, "", "Connections · Space toggles · Ctrl+N / Ctrl+P move")
		var memberLines []string
		for range f.preservedMembers {
			memberLines = append(memberLines, "  [x] Unavailable existing connection · preserved")
		}
		for i, c := range s.connections {
			mark := "[ ]"
			if f.members[c.ID] {
				mark = "[x]"
			}
			cur := "  "
			if s.editingMembers && i == f.memberCursor {
				cur = "› "
			}
			memberLines = append(memberLines, cur+mark+" "+c.Name)
		}
		// The field/header/footer area stays fixed while Bubbles clips the
		// member list and keeps the keyboard cursor inside the visible region.
		members := viewport.New(viewport.WithWidth(max(1, m.picker.Width())), viewport.WithHeight(max(1, m.height-20)))
		members.SetContent(strings.Join(memberLines, "\n"))
		if s.editingMembers {
			members.SetYOffset(max(0, len(f.preservedMembers)+f.memberCursor-members.Height()+1))
		}
		lines = append(lines, members.View())
		return lipgloss.JoinVertical(lipgloss.Left, lines...)
	}
	if s.pending {
		return "Loading contextual quota groups…"
	}
	return m.picker.View()
}

func (m *app) confirmQuotaGroupDelete() tea.Cmd {
	if !m.networkContextCurrent() || m.network == nil || m.network.groups == nil {
		return nil
	}
	s := m.network.groups
	s.saving = true
	r := quotaGroupResultMsg{epoch: m.networkEpoch, connectionID: m.network.connectionID, pane: m.network.pane, method: control.NetworkQuotaGroupsDelete.Name()}
	params := m.confirmParams
	path := m.ipcPath
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, r.err = control.Do(ctx, path, control.Request{ID: "gobroom", Method: r.method, Params: params})
		return r
	}
}
