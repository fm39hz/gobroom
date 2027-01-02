package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

func (w *mainWorkspace) modelID() string {
	if w.physical != nil {
		return w.physical.ID
	}
	if w.combo != nil {
		return w.combo.ID
	}
	return ""
}

func (m *app) explainWorkspaceRoutes() tea.Cmd {
	w := m.workspace
	if w.dirty || w.busy || w.conflict || w.unavailable {
		w.err = "Save or reload the model before checking live routes"
		return nil
	}
	if !w.owner.exposed && w.modelID() == "" {
		w.err = "Expose this model with p and save before checking routes"
		return nil
	}
	w.err = ""
	m.status = "Checking live routes…"
	params := map[string]any{"model": w.owner.publicName}
	if id := w.modelID(); id != "" {
		params["modelId"] = id
	}
	return m.invoke(control.RoutesExplain.Name(), params)
}

func (m *app) showWorkspaceRoutes(result actionMsg) {
	w := m.workspace
	if w.dirty || w.busy || w.conflict || w.unavailable || w.details || w.leaving {
		return
	}
	var routes []control.RouteExplanation
	if result.err != nil || json.Unmarshal(result.result, &routes) != nil {
		w.err = "Could not check live routes · retry with x"
		m.status = w.err
		return
	}
	lines := []string{"Live route ranking · " + w.owner.publicName}
	if len(routes) == 0 {
		lines = append(lines, "No routes available")
	}
	for _, item := range routes {
		route := item.Route
		name := route.ExternalModel
		if route.DisplayPrefix != "" {
			name = route.DisplayPrefix + "/" + name
		}
		if name == "" {
			name = route.ID
		}
		state := "Blocked"
		if item.Usable {
			state = "Ready"
		}
		if len(item.Compatibility) > 0 {
			compatible := false
			for _, check := range item.Compatibility {
				compatible = compatible || check.Compatible
			}
			if !compatible {
				state = "Incompatible"
			}
		}
		lines = append(lines, "", fmt.Sprintf("%d. %s · %s · priority %d", item.Rank, name, state, route.Priority), item.Reason)
		for _, check := range item.Compatibility {
			if check.Compatible {
				lines = append(lines, "Request supported")
			} else {
				lines = append(lines, "Rejected · "+check.Reason)
			}
		}
		if item.Health.LastCause != "" {
			lines = append(lines, "Last outcome · "+causeText(string(item.Health.LastCause)))
		}
		if !item.Usable && !item.Health.CooldownUntil.IsZero() {
			lines = append(lines, "Cooldown until "+item.Health.CooldownUntil.Local().Format("2006-01-02 15:04:05 MST"))
		}
	}
	w.details, w.subject = true, "Live routes"
	m.detail.SetContent(strings.Join(lines, "\n"))
	m.detail.GotoTop()
	m.status = "Live routes · Esc returns to the editor"
}

type workspaceCommandMsg struct {
	base      string
	epoch     uint64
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
	base, epoch := string(w.base), w.epoch
	return func() tea.Msg {
		message := cmd()
		if result, ok := message.(actionMsg); ok {
			return workspaceCommandMsg{workspace: w, mode: mode, form: form, result: result, base: base, epoch: epoch}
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
		bindings = append(bindings, key.NewBinding(key.WithKeys("x", "X"), key.WithHelp("x/X", "routes/check request")))
		bindings = append(bindings, key.NewBinding(key.WithKeys("h/l"), key.WithHelp("h/l", "members/candidates")), key.NewBinding(key.WithKeys("space/d/J/K"), key.WithHelp("space/d/J/K", "select/add/remove/order")), key.NewBinding(key.WithKeys("ctrl+s"), key.WithHelp("ctrl+s", "save draft")))
	}
	switch w.owner.payload.(type) {
	case providerNode:
		bindings = append(bindings, key.NewBinding(key.WithKeys("n/e/t/N/b"), key.WithHelp("n/e/t/N/b", "new/edit/test/network/enable account")))
	case connection:
		bindings = append(bindings, key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "sign in")), key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "import models")), key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "test")), key.NewBinding(key.WithKeys("m/T/O/N/f/b"), key.WithHelp("m/T/O/N/f/b", "custom/probe/cancel/network/Physical/enable")))
	case discoveredRoute:
		bindings = append(bindings, key.NewBinding(key.WithKeys("T/f"), key.WithHelp("T/f", "probe account/create Physical")))
	case physicalModel:
		bindings = append(bindings, key.NewBinding(key.WithKeys("C"), key.WithHelp("C", "matching/all routes")))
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
