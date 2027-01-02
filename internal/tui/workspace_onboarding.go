package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

func (m *app) groupWorkspaceRoutes() {
	w := m.workspace
	var routes []discoveredRoute
	var refs []routeReference
	for _, row := range w.items {
		if len(w.selected) > 0 && !w.selected[row.key] {
			continue
		}
		if len(w.selected) == 0 {
			selected := w.selectedEntry()
			if selected == nil || selected.key != row.key {
				continue
			}
		}
		if route, ok := row.payload.(discoveredRoute); ok {
			routes = append(routes, route)
			refs = append(refs, userAssertedAlias(route.ID))
		}
	}
	if len(routes) == 0 {
		if route, ok := w.owner.payload.(discoveredRoute); ok {
			routes = append(routes, route)
			refs = append(refs, userAssertedAlias(route.ID))
		} else {
			w.err = "select upstream model rows first"
			return
		}
	}
	m.form = m.physicalGroupingForm(routes, refs)
	m.mode = modeForm
	m.resize()
}

// GUI navigation revokes only auto-open/input authority. The daemon's auth
// session remains alive and can be resumed from the owning connection.
func (m *app) fenceWorkspaceInput() {
	m.discardSetupInput()
	m.setupAutoOpen = false
	m.setupAutoOpenRevoked = true
	m.pendingSetupInput = false
	m.setupInputNonce++
}

func (m *app) cancelWorkspaceSetup() tea.Cmd {
	w := m.workspace
	account, ok := w.owner.payload.(connection)
	if !ok {
		if row := w.selectedEntry(); row != nil {
			account, ok = row.payload.(connection)
		}
	}
	if !ok {
		w.err = "select an account before cancelling setup"
		return nil
	}
	return m.cancelSetupForAccount(account)
}

func (m *app) cancelSetupForAccount(account connection) tea.Cmd {
	owner := m.setupView.ConnectionID
	if owner == "" {
		owner = m.setupConnectionID
	}
	if owner == "" || account.ID != owner {
		m.status = "no authorization owned by this account; other sessions are unchanged"
		return nil
	}
	return m.cancelSetup()
}

func (m *app) probeWorkspaceRoute() {
	w := m.workspace
	var account connection
	var model string
	switch owner := w.owner.payload.(type) {
	case connection:
		account = owner
		if row := w.selectedEntry(); row != nil {
			if route, ok := row.payload.(discoveredRoute); ok {
				model = route.ExternalID
			}
		}
	case discoveredRoute:
		model = owner.ExternalID
		if row := w.selectedEntry(); row != nil {
			account, _ = row.payload.(connection)
		}
	}
	if account.ID == "" {
		w.err = "enter a source and select an exact account before probing"
		return
	}
	m.form = newInferenceTestForm(account.ID)
	if index := formFieldIndex(m.form, "modelId"); index >= 0 {
		m.form.inputs[index].SetValue(model)
	}
	m.mode = modeForm
	m.resize()
}

func (m *app) startWorkspaceSetup() tea.Cmd {
	account, ok := m.workspace.account()
	if !ok {
		m.workspace.err = "select an account to sign in"
		return nil
	}
	return m.startSetupForAccount(account)
}

func (m *app) startSetupForAccount(account connection) tea.Cmd {
	if m.setupSubmitting || m.setupStartPending || m.setupCancelPending {
		m.status = "connection setup request is pending"
		return nil
	}
	if m.setupSessionID != "" && m.setupView.ConnectionID == account.ID {
		if m.setupNeedsRefresh {
			return m.invokeSetup(control.AuthSetupGet.Name(), map[string]any{"sessionId": m.setupSessionID})
		}
		return m.openSetupInput()
	}
	m.setupEpoch++
	m.discardSetupInput()
	m.setupSessionID = ""
	m.setupView = control.AuthorizationSetupView{}
	m.setupStartPending, m.setupAutoOpen = true, true
	m.setupInputPane = m.activeContextIndex()
	m.setupActionIndex = 0
	m.status = "starting connection setup…"
	return m.invokeSetup(control.AuthSetupStart.Name(), map[string]any{"connectionId": account.ID, "mode": control.AuthorizationSetupResume})
}
