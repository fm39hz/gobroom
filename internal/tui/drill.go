package tui

import "slices"

// Connections live inside a provider. The Providers block therefore starts as
// a list of providers; Enter replaces it with the connections of one provider
// and Esc brings the provider list back.

const (
	providersTab = iota
	connectionsTab
)

func (m *app) enterProvider(node providerNode) {
	m.openProvider = node
	m.activeTabs[dashboardConnections] = connectionsTab
	index := m.contextIndex(int(dashboardConnections), connectionsTab)
	panel := &m.panels[index]
	panel.list.ResetFilter()
	panel.list.GoToStart()
	// Nothing of the previous provider may stay selectable, even when the
	// connections cannot be rebuilt because their last fetch failed.
	m.setPaneItems(index, nil)
	if m.panelReady(index) {
		m.rebuildDashboardPane(index)
	}
	m.focusPanel(int(dashboardConnections))
}

func (m *app) leaveProvider() {
	m.openProvider = providerNode{}
	m.activeTabs[dashboardConnections] = providersTab
	m.focusPanel(int(dashboardConnections))
}

// insideProvider reports whether the active left pane is a provider's own
// connection list.
func (m *app) insideProvider() bool { return m.active().definition.nested }

// openedProvider is the provider whose connections are listed, as last loaded.
func (m *app) openedProvider() (providerNode, bool) {
	index := slices.IndexFunc(m.providers, func(node providerNode) bool { return node.ID == m.openProvider.ID })
	if index >= 0 {
		return m.providers[index], true
	}
	return m.openProvider, m.openProvider.ID != ""
}

func (m *app) connectionsOfOpenProvider(items []entry) []entry {
	if m.openProvider.ID == "" {
		return items
	}
	return slices.DeleteFunc(items, func(item entry) bool { return item.parentID != m.openProvider.ID })
}

// addConnectionHere opens the new-connection form for the open provider.
func (m *app) addConnectionHere() bool {
	node, ok := m.openedProvider()
	if !ok || !m.insideProvider() {
		return false
	}
	m.form = newConnectionFormWithMetadata(node, m.providerCatalog)
	m.mode = modeForm
	m.resize()
	return true
}
