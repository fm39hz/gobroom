package tui

import (
	"encoding/json"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
)

type (
	physicalSplitDraft  = control.PhysicalSplitDraft
	physicalSplitResult = control.PhysicalSplitResult
)

type physicalSplitPreviewMsg struct {
	workspace *mainWorkspace
	form      *formState
	source    physicalModel
	result    json.RawMessage
	err       error
}

func splitDraftParams(draft physicalSplitDraft, target physicalModel) (map[string]any, error) {
	draft.Target = target
	return control.EncodeParams(draft)
}

func (m *app) beginPhysicalSplit() tea.Cmd {
	w := m.workspace
	if w == nil || w.physical == nil {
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
	form := buildForm("Split into a new model", "physical_models.split.input", []fieldSpec{{key: "targetName", label: "New name", placeholder: "e.g. new-model-name", help: "The model the marked sources move to"}, {key: "canonicalName", label: "Canonical name", placeholder: "optional", help: "The model's real name; blank keeps what the sources say"}}, nil)
	form.extra["source"] = w.physical.Name
	form.extra["routeIds"] = selected
	m.openForm(form)
	m.status = fmt.Sprintf("previewing a split of %s with %d selected source(s)", w.physical.Name, len(selected))
	return nil
}
