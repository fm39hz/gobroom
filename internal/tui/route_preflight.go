package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

type preflightBinding struct {
	workspace *mainWorkspace
	base      string
	epoch     uint64
}

func (m *app) preflightOwner() *mainWorkspace {
	w := m.workspace
	if w == nil || (w.physical == nil && w.combo == nil) {
		return nil
	}
	if w.dirty || w.busy || w.conflict || w.unavailable || w.leaving || w.details || w.splitDraft != nil {
		w.err = "Save or reload the model before checking routes"
		return nil
	}
	if w.owner.publicName == "" || (!w.owner.exposed && w.modelID() == "") {
		w.err = "Expose this model with p and save before checking routes"
		return nil
	}
	w.err = ""
	return w
}

func (m *app) openWorkspacePreflight() tea.Cmd {
	w := m.preflightOwner()
	if w == nil {
		return nil
	}
	form := buildForm("Check routes · "+w.owner.publicName, "routes.preflight.input", []fieldSpec{
		{key: "minimumContextTokens", label: "Context tokens", placeholder: "any", help: "Only routes with at least this much context"},
		{key: "effort", label: "Reasoning effort", placeholder: "any, or for example high", help: "Only routes that offer exactly this effort"},
		{key: "outputTokens", label: "Output tokens", placeholder: "any", help: "Room to reserve for the answer"},
	}, nil)
	form.extra["preflightBinding"] = preflightBinding{workspace: w, base: string(w.base), epoch: w.epoch}
	m.openForm(form)
	m.status = "Check a sample chat request against live routes"
	return nil
}

func routePreflightParams(model string, fields map[string]any) (map[string]any, error) {
	body := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": "ping"}},
	}
	params := map[string]any{"model": model, "request": body}
	for _, field := range []struct{ key, label string }{
		{"minimumContextTokens", "Minimum context tokens"},
		{"outputTokens", "Reserved output tokens"},
	} {
		raw, ok := fields[field.key]
		if !ok {
			continue
		}
		text, _ := raw.(string)
		tokens, err := strconv.ParseInt(text, 10, 64)
		if err != nil || tokens <= 0 {
			return nil, fmt.Errorf("%s must be a positive integer", field.label)
		}
		if field.key == "minimumContextTokens" {
			params[field.key] = tokens
		} else {
			body["max_completion_tokens"] = float64(tokens)
		}
	}
	if raw, ok := fields["effort"]; ok {
		effort, _ := raw.(string)
		if effort == "" || strings.ContainsAny(effort, " \t\n\r") {
			return nil, fmt.Errorf("Enter a single reasoning effort")
		}
		body["reasoning_effort"] = effort
		params["requireExactEffort"] = true
	}
	return params, nil
}

func (m *app) submitWorkspacePreflight(fields map[string]any) tea.Cmd {
	if m.form == nil || m.form.method != "routes.preflight.input" {
		return nil
	}
	w := m.preflightOwner()
	binding, _ := m.form.extra["preflightBinding"].(preflightBinding)
	if w == nil || binding.workspace != w || binding.base != string(w.base) || binding.epoch != w.epoch {
		m.form = nil
		m.mode = modeBrowse
		m.status = "Model changed · reopen preflight with X"
		return nil
	}
	params, err := routePreflightParams(w.owner.publicName, fields)
	if err != nil {
		m.status = err.Error()
		return nil
	}
	m.form = nil
	m.mode = modeBrowse
	m.status = "Checking route compatibility…"
	if id := w.modelID(); id != "" {
		params["modelId"] = id
	}
	m.resize()
	return m.scopeWorkspaceCommand(m.invoke(control.RoutesExplain.Name(), params), w)
}
