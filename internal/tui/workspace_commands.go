package tui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/extensions"
)

type workspaceCommandMsg struct {
	workspace *mainWorkspace
	mode      appMode
	form      *formState
	result    actionMsg
}

// Mutation/probe replies are scoped to the context that sent them. In
// particular a late discovery reply must not open an import picker over a
// metadata form the user opened in the meantime.
func (m *app) scopeWorkspaceCommand(cmd tea.Cmd, w *mainWorkspace) tea.Cmd {
	if cmd == nil || m.focus != focusMain || w == nil {
		return cmd
	}
	mode, form := m.mode, m.form
	return func() tea.Msg {
		message := cmd()
		if result, ok := message.(actionMsg); ok {
			return workspaceCommandMsg{workspace: w, mode: mode, form: form, result: result}
		}
		return message
	}
}

func (m *app) workspaceHelp() []key.Binding {
	w := m.workspace
	bindings := []key.Binding{
		key.NewBinding(key.WithKeys("j/k"), key.WithHelp("j/k", "rows")),
		key.NewBinding(key.WithKeys("enter/esc"), key.WithHelp("enter/esc", "drill/back")),
		key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter focused list")),
	}
	if w.physical != nil || w.combo != nil {
		bindings = append(bindings, key.NewBinding(key.WithKeys("h/l"), key.WithHelp("h/l", "members/candidates")), key.NewBinding(key.WithKeys("space/d/J/K"), key.WithHelp("space/d/J/K", "select/add/remove/order")), key.NewBinding(key.WithKeys("ctrl+s"), key.WithHelp("ctrl+s", "save draft")))
	}
	switch w.owner.payload.(type) {
	case providerNode:
		bindings = append(bindings, key.NewBinding(key.WithKeys("n/e/t/N/b"), key.WithHelp("n/e/t/N/b", "new/edit/test/network/enable account")))
	case connection:
		bindings = append(bindings, key.NewBinding(key.WithKeys("i/m/T/D/O/N/f/b"), key.WithHelp("i/m/T/D/O/N/f/b", "import/custom/probe/setup/network/Physical/enable")))
	case discoveredRoute:
		bindings = append(bindings, key.NewBinding(key.WithKeys("T/f"), key.WithHelp("T/f", "probe account/create Physical")))
	case physicalModel:
		bindings = append(bindings, key.NewBinding(key.WithKeys("f/p/s"), key.WithHelp("f/p/s", "fidelity/exposure/split selected sources")))
	case comboModel:
		bindings = append(bindings, key.NewBinding(key.WithKeys("+/-/p"), key.WithHelp("+/-/p", "weight/exposure")))
	case usageRecord:
		bindings = append(bindings, key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "usage detail options")))
	case extensions.Descriptor:
		bindings = append(bindings, key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "create binding")))
	}
	return append(bindings, key.NewBinding(key.WithKeys("e/E/v"), key.WithHelp("e/E/v", "row/owner metadata/details")))
}
