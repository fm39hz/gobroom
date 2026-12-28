package tui

import (
	"context"
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestSplitDraftParamsPreservesLargePolicyIntegers(t *testing.T) {
	target := physicalModel{Name: "target", Policy: strategySpec{Config: map[string]any{"large": json.Number("9007199254740993")}}}
	params, err := splitDraftParams(physicalSplitDraft{Source: "source", ExpectedSourceRevision: "rev"}, target)
	if err != nil {
		t.Fatal(err)
	}
	policy := params["target"].(map[string]any)["policy"].(map[string]any)
	config := policy["config"].(map[string]any)
	if got, ok := config["large"].(json.Number); !ok || got.String() != "9007199254740993" {
		t.Fatalf("large integer changed during split param encoding: %#v", config["large"])
	}
}

func splitFixture(t *testing.T) *app {
	t.Helper()
	m := workspaceFixture(t)
	m.activeTabs[dashboardModels] = physicalTab
	m.raw[sectionDiscovered] = json.RawMessage(`[{"ID":"route-a","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"a","Enabled":true},{"ID":"route-b","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"b","Enabled":true}]`)
	m.raw[sectionPhysical] = json.RawMessage(`[{"name":"source","sources":[{"routeId":"route-a","fidelity":"exact","evidence":[{"source":"review"}]},{"routeId":"route-b","fidelity":"compatible"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}]`)
	m.rebuildDashboardPane(m.activeContextIndex())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return m
}

func TestPhysicalSplitKeyPreviewCommitAndCancel(t *testing.T) {
	m := splitFixture(t)
	requests := make(chan daemon.IPCRequest, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/split.sock"
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		if request.Method == "physical_models.split_preview" {
			return daemon.IPCResponse{ID: request.ID, OK: true, Result: json.RawMessage(`{"source":"source","expectedSourceRevision":"rev","target":{"name":"target","sources":[{"routeId":"route-a","fidelity":"exact","evidence":[{"source":"review"}]}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}}`)}
		}
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: json.RawMessage(`{"source":{"name":"source"},"target":{"name":"target"}}`)}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	m.ipcPath = socket
	m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if m.form == nil || m.form.method != "physical_models.split.input" {
		t.Fatal("s did not open split identity form")
	}
	m.form.inputs[0].SetValue("target")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("form submit did not start preview")
	}
	message := cmd()
	request := <-requests
	if request.Method != "physical_models.split_preview" || request.Params["source"] != "source" {
		t.Fatalf("preview request=%#v", request)
	}
	_, _ = m.Update(message)
	if m.workspace.splitDraft == nil || m.workspace.physical.Name != "target" {
		t.Fatal("preview did not open target review")
	}
	if len(m.workspace.physical.Sources) != 1 || m.workspace.physical.Sources[0].Evidence[0]["source"] != "review" {
		t.Fatal("target draft lost source evidence")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.workspace.physical.Name != "source" {
		t.Fatal("Esc did not discard split and return to source")
	}
	m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m.form.inputs[0].SetValue("target")
	_, cmd = m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	message = cmd()
	<-requests
	_, _ = m.Update(message)
	_, cmd = m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("Ctrl-S did not commit split")
	}
	commit := cmd().(workspaceActionMsg)
	request = <-requests
	if request.Method != "physical_models.split" || request.Params["expectedSourceRevision"] != "rev" {
		t.Fatalf("commit request=%#v", request)
	}
	_, _ = m.Update(commit)
	if m.workspace.physical.Name != "source" {
		t.Fatal("successful split did not return to original parent")
	}
}

func TestPhysicalSplitRejectsDirtySourceAndDetachedReplies(t *testing.T) {
	m := splitFixture(t)
	m.workspace.dirty = true
	m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if m.form != nil || m.workspace.err == "" {
		t.Fatal("dirty source was not rejected")
	}
	m.workspace.dirty = false
	m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	form, owner := m.form, m.workspace
	preview := physicalSplitPreviewMsg{workspace: owner, form: form, source: *owner.physical, result: json.RawMessage(`{}`)}
	other := m.newWorkspace(entry{key: "other", title: "other", payload: physicalModel{Name: "other"}}, nil)
	m.workspace = other
	_, _ = m.Update(preview)
	if m.workspace != other {
		t.Fatal("detached preview replaced another workspace")
	}
	draft := &mainWorkspace{splitDraft: &physicalSplitDraft{Source: "source"}, physical: &physicalModel{Name: "target"}, busy: true, epoch: 1}
	m.workspace = other
	_ = m.handleWorkspaceAction(workspaceActionMsg{workspace: draft, epoch: 1, method: "physical_models.split", result: json.RawMessage(`{"source":{"name":"source"},"target":{"name":"target"}}`)})
	if m.workspace != other || draft.err == "" {
		t.Fatal("stale split commit reply changed the active workspace")
	}
	draft.busy = true
	draft.err = ""
	m.workspace = draft
	_ = m.handleWorkspaceAction(workspaceActionMsg{workspace: draft, epoch: 1, method: "physical_models.split", err: context.DeadlineExceeded})
	if !draft.busy && draft.err == "" {
		t.Fatal("conflict/error reply did not retain review draft")
	}
}

func TestPhysicalSplitFilteredSelectionKeepsExactReviewedSources(t *testing.T) {
	m := splitFixture(t)
	m.raw[sectionDiscovered] = json.RawMessage(`[{"ID":"route-a","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"a","Enabled":true},{"ID":"route-b","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"b","Enabled":true},{"ID":"route-c","ProviderNodeID":"provider","ProviderPrefix":"vendor","ExternalID":"needle-model","Enabled":true}]`)
	w := m.workspace
	w.physical.Sources = append(w.physical.Sources, routeReference{RouteID: "route-c", Fidelity: "exact"})
	m.buildWorkspace(w)
	for _, row := range w.items {
		if route, ok := row.payload.(discoveredRoute); ok && route.ID != "route-c" {
			w.selected[row.key] = true
		}
	}
	keys := append([]rune{'/'}, []rune("vendor/needle")...)
	keys = append(keys, tea.KeyEnter)
	for _, code := range keys {
		text := ""
		if code != tea.KeyEnter {
			text = string(code)
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: text})
		networkTestRun(t, m, cmd)
	}
	if len(w.rows.VisibleItems()) != 1 {
		t.Fatalf("test did not filter: query=%q state=%v visible=%d rows=%d all=%d", w.rows.FilterValue(), w.rows.FilterState(), len(w.rows.VisibleItems()), len(w.rows.Items()), len(w.items))
	}
	_, _ = m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if m.form == nil {
		t.Fatal("filtered split did not open preview form")
	}
	ids, _ := m.form.extra["routeIds"].([]string)
	if len(ids) != 2 || ids[0] != "route-a" || ids[1] != "route-b" {
		t.Fatalf("filter substituted selected source IDs: %v", ids)
	}
	form := m.form
	draft := physicalSplitDraft{Source: "source", ExpectedSourceRevision: "review", Target: physicalModel{Name: "target", Sources: append([]routeReference(nil), w.physical.Sources[:2]...), Enabled: true}}
	raw, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.Update(physicalSplitPreviewMsg{workspace: w, form: form, source: *w.physical, result: raw})
	if m.workspace == w || m.workspace.splitDraft == nil || len(m.workspace.rows.VisibleItems()) != 2 {
		t.Fatal("preview did not reveal the complete chosen subset for review")
	}
}

func splitReviewFixture(t *testing.T) *app {
	t.Helper()
	m := splitFixture(t)
	_, _ = m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	w, form := m.workspace, m.form
	target := *w.physical
	target.Name = "target"
	target.Discoverable = false
	target.Sources = append([]routeReference(nil), target.Sources[:1]...)
	raw, err := json.Marshal(physicalSplitDraft{Source: w.physical.Name, ExpectedSourceRevision: "review", Target: target})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.Update(physicalSplitPreviewMsg{workspace: w, form: form, source: *w.physical, result: raw})
	return m
}

func TestPhysicalSplitReviewStaysStagedAcrossMetadataExposureAndRefresh(t *testing.T) {
	t.Run("refresh keeps new target draft", func(t *testing.T) {
		m := splitReviewFixture(t)
		w := m.workspace
		m.syncWorkspace()
		if m.workspace != w || w.unavailable || w.splitDraft == nil {
			t.Fatal("refresh treated uncommitted target as removed")
		}
	})
	t.Run("exposure waits for explicit split commit", func(t *testing.T) {
		m := splitReviewFixture(t)
		_, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
		if cmd != nil || !m.workspace.physical.Discoverable || !m.workspace.dirty {
			t.Fatal("exposure submitted split before Ctrl-S")
		}
	})
	t.Run("owner metadata edits stay in review", func(t *testing.T) {
		m := splitReviewFixture(t)
		_, _ = m.Update(tea.KeyPressMsg{Code: 'E', Text: "E"})
		if m.form == nil {
			t.Fatal("target metadata editor unavailable")
		}
		m.form.inputs[2].SetValue("true")
		_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if cmd != nil || m.mode != modeBrowse || m.workspace.splitDraft == nil || !m.workspace.physical.Discoverable || !m.workspace.dirty {
			t.Fatal("metadata bypassed fenced split and upserted destination")
		}
	})
}
