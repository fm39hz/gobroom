package tui

import (
	"bytes"
	"encoding/json"
	"fmt"

	"charm.land/bubbletea/v2"
)

type physicalSplitDraft struct {
	Source                 string        `json:"source"`
	ExpectedSourceRevision string        `json:"expectedSourceRevision"`
	Target                 physicalModel `json:"target"`
}

type physicalSplitResult struct {
	Source physicalModel `json:"source"`
	Target physicalModel `json:"target"`
}

type physicalSplitPreviewMsg struct {
	workspace *mainWorkspace
	form      *formState
	source    physicalModel
	result    json.RawMessage
	err       error
}

func splitDraftParams(draft physicalSplitDraft, target physicalModel) (map[string]any, error) {
	draft.Target = target
	data, err := json.Marshal(draft)
	if err != nil {
		return nil, err
	}
	var params map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	err = decoder.Decode(&params)
	return params, err
}

func (m *app) beginPhysicalSplit() tea.Cmd {
	w := m.workspace
	if w == nil || w.physical == nil {
		return nil
	}
	if w.column != 0 {
		w.err = "focus the Physical members pane before splitting"
		return nil
	}
	if w.dirty || w.busy || w.conflict || w.unavailable || w.splitDraft != nil {
		w.err = "save or discard source edits before splitting"
		return nil
	}
	selected := make([]string, 0)
	for _, row := range w.items {
		if w.selected[row.key] {
			if route, ok := row.payload.(discoveredRoute); ok {
				selected = append(selected, route.ID)
			}
		}
	}
	if len(selected) == 0 {
		row := w.selectedEntry()
		if row != nil {
			if route, ok := row.payload.(discoveredRoute); ok {
				selected = append(selected, route.ID)
			}
		}
	}
	if len(selected) == 0 || len(selected) >= len(w.physical.Sources) {
		w.err = "select a proper nonempty subset of Physical source rows"
		return nil
	}
	form := buildForm("Split Physical · target identity", "physical_models.split.input", []fieldSpec{{key: "targetName", label: "Target Physical name", placeholder: "new-model-name"}, {key: "canonicalName", label: "Canonical name (optional)", placeholder: "leave blank to preserve identity"}}, nil)
	form.extra["source"] = w.physical.Name
	form.extra["routeIds"] = selected
	m.form, m.mode = form, modeForm
	m.status = fmt.Sprintf("previewing a split of %s with %d selected source(s)", w.physical.Name, len(selected))
	m.resize()
	return nil
}
