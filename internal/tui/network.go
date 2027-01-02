package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

// Only the daemon's ordinary profile view crosses this UI boundary. Options
// are intentionally absent; profile configuration belongs to the CLI.
type networkProfile = control.NetworkProfileView

type networkPickerState struct {
	workspace      *mainWorkspace
	owner          entry
	connectionID   string
	connectionName string
	pane           int
	parentFocus    focusPane
	current        string
	pending        bool
	ready          bool
	saving         bool
	groups         *quotaGroupManagerState
}

type networkResultMsg struct {
	epoch        uint64
	connectionID string
	pane         int
	method       string
	profileID    string
	profiles     []networkProfile
	assignments  map[string]string
	err          error
}

func (m *app) openNetworkPicker() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil {
		m.status = "select a connection to assign a network profile"
		return nil
	}
	value, ok := selected.payload.(connection)
	if !ok || value.ID == "" {
		m.status = "select a connection to assign a network profile"
		return nil
	}
	return m.openNetworkPickerFor(value)
}

func (m *app) openNetworkPickerFor(value connection) tea.Cmd {
	m.networkEpoch++
	m.network = &networkPickerState{
		owner:        entry{key: value.ID, title: value.Name, payload: value},
		connectionID: value.ID, connectionName: value.Name,
		pane: m.activeContextIndex(), parentFocus: m.focus, pending: true,
	}
	if m.focus == focusMain {
		m.network.workspace = m.workspace
	}
	m.picker.SetDelegate(itemDelegate{}) // one profile applies; nothing to mark
	m.mode, m.focus, m.pickerTarget = modeNetworkPicker, focusMain, "network"
	clear(m.pickerSelected)
	m.picker.ResetFilter()
	_ = setSearchItems(&m.picker, nil)
	m.lastError = ""
	m.status = "loading safe network profiles and assignments…"
	m.resize()
	// Capture identity now, never by reading the selected connection in the
	// command: Update may process Esc or another connection before this returns.
	result := networkResultMsg{epoch: m.networkEpoch, connectionID: value.ID, pane: m.network.pane, method: control.NetworkProfilesList.Name()}
	path := m.ipcPath
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		profiles, err := control.Do(ctx, path, control.Request{ID: "gobroom", Method: control.NetworkProfilesList.Name()})
		if err == nil {
			var encoded []byte
			encoded, err = json.Marshal(profiles.Result)
			if err == nil {
				err = json.Unmarshal(encoded, &result.profiles)
			}
		}
		if err == nil {
			var assignments control.Response
			assignments, err = control.Do(ctx, path, control.Request{ID: "gobroom", Method: control.NetworkAssignmentsList.Name()})
			if err == nil {
				var encoded []byte
				encoded, err = json.Marshal(assignments.Result)
				if err == nil {
					err = json.Unmarshal(encoded, &result.assignments)
				}
			}
		}
		result.err = err
		return result
	}
}

func (m *app) networkContextCurrent() bool {
	if m.network == nil || m.network.pane != m.activeContextIndex() {
		return false
	}
	if m.network.workspace != nil {
		if m.workspace != m.network.workspace {
			return false
		}
		if value, ok := m.workspace.owner.payload.(connection); ok {
			return value.ID == m.network.connectionID
		}
		selected := m.workspace.selectedEntry()
		if selected == nil {
			return false
		}
		value, ok := selected.payload.(connection)
		return ok && value.ID == m.network.connectionID
	}
	selected := m.dashboardEntry()
	if selected == nil {
		return false
	}
	value, ok := selected.payload.(connection)
	return ok && value.ID == m.network.connectionID
}

func (m *app) handleNetworkResult(message networkResultMsg) tea.Cmd {
	if message.epoch != m.networkEpoch || !m.networkContextCurrent() || message.connectionID != m.network.connectionID || message.pane != m.network.pane || m.mode != modeNetworkPicker {
		return nil
	}
	state := m.network
	if message.method == control.NetworkAssignmentsSet.Name() || message.method == control.NetworkAssignmentsClear.Name() {
		if !state.saving {
			return nil
		}
		state.saving = false
		if message.err != nil {
			m.status = "network assignment update failed; refresh profiles before retrying"
			return nil
		}
		if m.networkAssignments == nil {
			m.networkAssignments = map[string]string{}
		}
		if message.method == control.NetworkAssignmentsClear.Name() {
			delete(m.networkAssignments, message.connectionID)
			m.status = "network assignment cleared · inherited network applies"
		} else {
			m.networkAssignments[message.connectionID] = message.profileID
			m.status = "network profile assigned · " + message.profileID
		}
		m.closeNetworkPicker()
		return nil
	}
	if !state.pending {
		return nil
	}
	state.pending = false
	if message.err != nil {
		m.status = "safe network views unavailable · Esc returns; N retries"
		return nil
	}
	if message.assignments == nil {
		message.assignments = map[string]string{}
	}
	state.ready = true
	m.networkAssignments = message.assignments
	state.current = message.assignments[state.connectionID]
	items := make([]list.Item, 0, len(message.profiles))
	selectedIndex := 0
	for _, profile := range message.profiles {
		label := profile.Name
		if label == "" {
			label = profile.ID
		}
		label += " · " + profile.ID
		if profile.ID == state.current {
			label += " · current"
			selectedIndex = len(items)
		}
		if !profile.Enabled {
			label += " · disabled"
		}
		items = append(items, entry{
			key: profile.ID, title: label,
			filterValue: profile.ID + " " + profile.Name + " " + profile.Transport.Key(),
			payload:     profile,
		})
	}
	_ = setSearchItems(&m.picker, items)
	m.picker.Select(selectedIndex)
	m.status = "choose a profile · Enter applies · d clears only after confirmation"
	m.resize()
	return nil
}

func (m *app) handleQuotaGroupResultMessage(message quotaGroupResultMsg) tea.Cmd {
	return m.handleQuotaGroupResult(message)
}

func (m *app) closeNetworkPicker() {
	if m.network != nil {
		m.focus = m.network.parentFocus
	}
	m.networkEpoch++
	m.network = nil
	m.mode, m.pickerTarget = modeBrowse, ""
	m.picker.ResetFilter()
	_ = setSearchItems(&m.picker, nil)
	clear(m.pickerSelected)
	m.confirmMethod, m.confirmTitle, m.confirmAction, m.confirmParams = "", "", "", nil
	m.syncDetail()
}

func (m *app) updateNetworkPickerKey(msg tea.KeyPressMsg) tea.Cmd {
	if !m.networkContextCurrent() {
		m.closeNetworkPicker()
		return nil
	}
	state := m.network
	if state.groups != nil {
		if msg.String() == "ctrl+c" {
			m.closeNetworkPicker()
			return tea.Quit
		}
		return m.updateQuotaGroupKey(msg)
	}
	if msg.String() == "ctrl+c" {
		m.closeNetworkPicker()
		return tea.Quit
	}
	if state.saving {
		return nil
	}
	if m.picker.FilterState() == list.Filtering {
		updated, cmd := updateSearchList(m.picker, msg)
		m.picker = updated
		return cmd
	}
	switch msg.String() {
	case "esc":
		m.status = "network selection closed"
		m.closeNetworkPicker()
		return nil
	case "g":
		return m.openQuotaGroups()
	case "enter":
		if !state.ready {
			return nil
		}
		selected, ok := m.picker.SelectedItem().(entry)
		if !ok {
			return nil
		}
		profile, ok := selected.payload.(networkProfile)
		if !ok || profile.ID == "" || !profile.Enabled {
			m.status = "disabled network profiles cannot be assigned"
			return nil
		}
		return m.invokeNetworkMutation(control.NetworkAssignmentsSet.Name(), profile.ID)
	case "d":
		if !state.ready || state.current == "" {
			m.status = "no network assignment to clear"
			return nil
		}
		m.confirmTitle = fmt.Sprintf("Clear network assignment for %s (%s)? Inherited network will apply.", state.connectionName, state.connectionID)
		m.confirmMethod, m.confirmAction = control.NetworkAssignmentsClear.Name(), "clearing network assignment"
		m.confirmParams = map[string]any{"connectionId": state.connectionID}
		m.mode = modeConfirm
		return nil
	case "h", "l", "tab", "shift+tab", "[", "]", "q":
		// This context has one list; block navigation resumes after Esc.
		return nil
	}
	updated, cmd := updateSearchList(m.picker, msg)
	m.picker = updated
	return cmd
}

func (m *app) updateNetworkConfirmKey(msg tea.KeyPressMsg) tea.Cmd {
	if !m.networkContextCurrent() {
		m.closeNetworkPicker()
		return nil
	}
	switch msg.String() {
	case "y", "Y", "enter":
		m.mode = modeNetworkPicker
		if m.confirmMethod == control.NetworkQuotaGroupsDelete.Name() {
			return m.confirmQuotaGroupDelete()
		}
		return m.invokeNetworkMutation(control.NetworkAssignmentsClear.Name(), "")
	case "n", "N", "esc", "q":
		m.mode = modeNetworkPicker
		m.confirmMethod, m.confirmTitle, m.confirmAction, m.confirmParams = "", "", "", nil
		m.status = "clear cancelled · network assignment unchanged"
	}
	return nil
}

func (m *app) invokeNetworkMutation(method, profileID string) tea.Cmd {
	if !m.networkContextCurrent() || !m.network.ready || m.network.saving {
		return nil
	}
	m.network.saving = true
	m.status = "saving network assignment…"
	result := networkResultMsg{epoch: m.networkEpoch, connectionID: m.network.connectionID, pane: m.network.pane, method: method, profileID: profileID}
	params := map[string]any{"connectionId": result.connectionID}
	if method == control.NetworkAssignmentsSet.Name() {
		params["profileId"] = profileID
	}
	path := m.ipcPath
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, result.err = control.Do(ctx, path, control.Request{ID: "gobroom", Method: method, Params: params})
		return result
	}
}

func (m *app) renderNetworkPicker() string {
	state := m.network
	if state == nil {
		return "Network profiles unavailable · Esc returns"
	}
	if state.groups != nil {
		return m.quotaGroupView()
	}
	current := state.current
	if current == "" {
		current = "inherited (no assignment)"
	}
	if state.pending {
		current = "loading…"
	} else if !state.ready {
		current = "unavailable"
	}
	lines := []string{
		boldStyle.Render("Network profile · " + state.connectionName + " (" + state.connectionID + ")"),
		"Current assignment: " + current,
		muted.Render("j/k navigate · / filter · Enter apply · d clear with confirmation · g quota groups · Esc return"),
		m.picker.View(),
	}
	if selected, ok := m.picker.SelectedItem().(entry); ok {
		if profile, ok := selected.payload.(networkProfile); ok {
			lines = append(lines, fmt.Sprintf("Transport: %s · enabled: %t · private options present: %t", profile.Transport.Key(), profile.Enabled, profile.HasPrivateOptions))
		}
	}
	lines = append(lines, muted.Render("Configure profiles with gobroom network profiles in the CLI."))
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}
