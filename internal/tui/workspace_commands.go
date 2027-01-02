package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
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
	result    actionMsg
}

// Mutation/probe replies are scoped to the context that sent them. In
// particular a late discovery reply must not open an import picker over a
// metadata form the user opened in the meantime.
func (m *app) scopeWorkspaceCommand(cmd tea.Cmd, w *mainWorkspace) tea.Cmd {
	if cmd == nil || m.focus != focusMain || w == nil {
		return cmd
	}
	base, epoch := string(w.base), w.epoch
	return func() tea.Msg {
		message := cmd()
		if result, ok := message.(actionMsg); ok {
			return workspaceCommandMsg{workspace: w, result: result, base: base, epoch: epoch}
		}
		return message
	}
}

// formResultMsg is the daemon's answer to a submitted form. It carries the form,
// so an answer never touches another one that was opened meanwhile.
type formResultMsg struct {
	form      *formState
	workspace *mainWorkspace // where it was sent from; nil for the left lists
	result    actionMsg
}

func (m *app) submitForm(params map[string]any) tea.Cmd {
	message := formResultMsg{form: m.form}
	if m.focus == focusMain {
		message.workspace = m.workspace
	}
	send := m.invoke(m.form.method, params)
	m.form, m.mode = nil, modeBrowse
	m.pendingStrategyPicker, m.loading, m.status = false, true, "saving…"
	return func() tea.Msg {
		message.result, _ = send().(actionMsg)
		return message
	}
}

func (m *app) handleFormResult(message formResultMsg) tea.Cmd {
	m.loading = false
	if err := message.result.err; err != nil {
		// Nothing typed is lost: the form comes back with the reason.
		message.form.problem = err.Error()
		m.refusedForms = append(m.refusedForms, message.form)
		m.status = "not accepted: " + err.Error()
		m.reopenRefusedForm()
		return nil
	}
	if message.workspace != nil && message.workspace != m.workspace {
		m.status = doneText(message.result.method)
		return m.refreshAfter(message.result.method)
	}
	_, cmd := m.Update(message.result)
	return cmd
}

// reopenRefusedForm waits until nothing else is being typed or answered.
func (m *app) reopenRefusedForm() {
	if len(m.refusedForms) == 0 || m.mode != modeBrowse || m.network != nil || m.active().list.FilterState() == list.Filtering {
		return
	}
	if w := m.workspace; m.focus == focusMain && w != nil && (w.leaving || w.picking || w.focusedList().FilterState() == list.Filtering) {
		return
	}
	form := m.refusedForms[0]
	m.refusedForms = m.refusedForms[1:]
	m.openForm(form)
}
