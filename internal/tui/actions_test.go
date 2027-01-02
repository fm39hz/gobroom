package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
)

// runMenu types a name in the command menu and runs the first match.
func runMenu(m *app, name string) tea.Cmd {
	m.Update(tea.KeyPressMsg{Code: ':', Text: ":"})
	for _, letter := range name {
		m.Update(tea.KeyPressMsg{Code: letter, Text: string(letter)})
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

// Every screen: one key, one meaning, and nothing that only the code knows.
func TestKeysMeanTheSameEverywhere(t *testing.T) {
	labels := map[string]map[string]bool{}
	for _, m := range everyScreen(t) {
		seen := map[string]bool{}
		for _, item := range m.actions() {
			if item.name == "" || item.label == "" || item.run == nil {
				t.Errorf("incomplete action %+v", item)
			}
			if item.key == "" {
				continue
			}
			if keyMeanings[item.key] == "" {
				t.Errorf("%q (%s) has no agreed meaning", item.key, item.name)
			}
			if seen[item.key] {
				t.Errorf("%q has two actions on one screen: %s", item.key, item.name)
			}
			seen[item.key] = true
			if labels[item.key] == nil {
				labels[item.key] = map[string]bool{}
			}
			labels[item.key][item.name] = true
		}
	}
	for key := range keyMeanings {
		if labels[key] == nil {
			t.Errorf("%q is documented and never used", key)
		}
	}
}

// everyScreen opens each list and each kind of object.
func everyScreen(t *testing.T) []*app {
	t.Helper()
	var screens []*app
	for block := range dashboardPanes {
		for tab := range dashboardPanes[block].tabs {
			m := workspaceFixture(t)
			m.activePanel, m.activeTabs[block] = block, tab
			screens = append(screens, m)
		}
	}
	weighted := comboModel{Name: "weighted", Members: []modelReference{{Kind: "physical", ID: "model-a", Weight: 1}}}
	weighted.Strategy.Ref.ID = "weighted-fallback"
	for _, payload := range []any{
		providerNode{ID: "provider", Name: "Vendor"}, connection{ID: "account-a", ProviderNodeID: "provider"},
		physicalModel{Name: "model-a", Sources: []routeReference{{RouteID: "route-a"}}}, weighted,
		discoveredRoute{ID: "route-a", ProviderNodeID: "provider"}, usageRecord{ID: 1},
		control.TransformBinding{}, extensions.Descriptor{},
	} {
		for column := range 2 {
			m := workspaceFixture(t)
			m.focus = focusMain
			m.workspace = m.newWorkspace(entry{key: "x", title: "x", payload: payload}, nil)
			if column == 1 && m.workspace.physical == nil && m.workspace.combo == nil {
				continue
			}
			m.workspace.column, m.workspace.dirty = column, column == 1
			screens = append(screens, m)
		}
	}
	return screens
}

func TestPopupsLeaveThePanesInPlace(t *testing.T) {
	open := map[string]func(*app){
		"menu":    func(m *app) { press(m, ":") },
		"help":    func(m *app) { press(m, "?") },
		"form":    func(m *app) { press(m, "e") },
		"confirm": func(m *app) { press(m, "d") },
		"strategy": func(m *app) {
			press(m, "e")
			m.strategyCatalog = kernel.StrategyDefinitions()
			m.rebuildStrategyPicker()
			m.openStrategyPicker()
		},
		"network": func(m *app) { m.openNetworkPickerFor(connection{ID: "account-a", Name: "Account A"}) },
		"draft": func(m *app) {
			press(m, "enter")
			press(m, "p")
			press(m, "esc")
		},
		"models": func(m *app) { press(m, "["); press(m, "s") },
	}
	for name, run := range open {
		for _, size := range [][2]int{{160, 44}, {100, 30}, {80, 24}, {48, 14}} {
			m := workspaceFixture(t)
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			run(m)
			rows := strings.Split(ansi.Strip(m.View().Content), "\n")
			if len(rows) != size[1] {
				t.Errorf("%s %v: %d rows", name, size, len(rows))
			}
			for _, row := range rows {
				if ansi.StringWidth(row) > size[0] {
					t.Errorf("%s %v: too wide: %q", name, size, row)
				}
			}
			if size[0] == 160 && (!strings.Contains(rows[0], "[1] Providers") || !strings.Contains(rows[0], "[0] Main")) {
				t.Errorf("%s hides the panes: %s", name, rows[0])
			}
		}
	}
}

func TestMenuRunsWhatTheScreenOffers(t *testing.T) {
	m := workspaceFixture(t)
	runMenu(m, "new combo")
	if m.mode != modeForm || m.form.method != control.ComboModelsUpsert.Name() {
		t.Fatalf("the menu did not open the form: %v", m.mode)
	}
	press(m, "esc")
	runMenu(m, "no such thing")
	if m.mode != modeCommand || !strings.Contains(m.View().Content, "Nothing here matches") {
		t.Error("an unknown command closed the menu")
	}
	press(m, "esc")
	press(m, "t") // nothing to test on a combo row
	if !strings.Contains(m.status, "does not apply here") {
		t.Errorf("a key without effect says %q", m.status)
	}
}

func TestRefusedFormComesBackWithItsValues(t *testing.T) {
	m := workspaceFixture(t)
	press(m, "a")
	sent := m.form
	sent.inputs[0].SetValue("senior")
	sent.typedMembers = []modelReference{{Kind: "physical", ID: "model-a"}}
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	press(m, "?") // the answer arrives while something else is open
	refused := formResultMsg{form: sent, result: actionMsg{method: sent.method, err: errors.New("name is taken")}}
	m.Update(refused)
	if m.mode != modeHelp || !strings.Contains(m.status, "name is taken") {
		t.Fatalf("mode=%v status=%q", m.mode, m.status)
	}
	press(m, "esc")
	if m.mode != modeForm || m.form != sent || !strings.Contains(m.View().Content, "name is taken") {
		t.Fatalf("mode=%v view:\n%s", m.mode, ansi.Strip(m.View().Content))
	}
	// Another action of the same kind fails or succeeds: the form is not its own.
	m.Update(actionMsg{method: sent.method, result: []byte(`{}`)})
	if m.form != sent {
		t.Error("another action's answer closed the form")
	}
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.Update(formResultMsg{form: sent, result: actionMsg{method: sent.method, result: []byte(`{}`)}})
	if m.mode != modeBrowse || m.form != nil || m.status != "saved" {
		t.Errorf("after saving: mode=%v status=%q", m.mode, m.status)
	}
	m.Update(actionMsg{method: sent.method, err: errors.New("other")})
	if m.form != nil || m.mode != modeBrowse {
		t.Error("the saved form came back for another action's failure")
	}
}

func TestQuitAsksWhereTheDraftIs(t *testing.T) {
	m := workspaceFixture(t)
	press(m, "enter")
	draft := m.workspace
	press(m, "p")
	press(m, "enter")
	if m.workspace == draft {
		t.Fatal("the member did not open")
	}
	press(m, "q")
	if m.workspace != draft || !draft.leaving || !strings.Contains(ansi.Strip(m.View().Content), "changes to junior") {
		t.Errorf("the question is not about the draft:\n%s", ansi.Strip(m.View().Content))
	}
}

func TestDetailsKeepTheGeneralKeys(t *testing.T) {
	m := workspaceFixture(t)
	press(m, "v")
	if !m.workspace.details {
		t.Fatal("no details")
	}
	press(m, "?")
	if m.mode != modeHelp {
		t.Error("? does nothing in the details")
	}
}

func TestHelpScrollsFromTheFirstKey(t *testing.T) {
	m := workspaceFixture(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	press(m, "?")
	before := m.View().Content
	press(m, "j")
	if m.View().Content == before {
		t.Error("j did not scroll")
	}
	for range 200 {
		press(m, "j")
	}
	end := m.View().Content
	press(m, "k")
	if m.View().Content == end {
		t.Error("k is dead after scrolling past the end")
	}
}

func TestSignInKeepsReadingAfterAFailure(t *testing.T) {
	m := signInApp(t)
	m.setupSessionID = "session"
	failed := setupResultMsg{epoch: m.setupEpoch, sessionID: "session", method: control.AuthSetupGet.Name(), revision: m.setupView.Revision, err: errors.New("timeout")}
	if m.handleSetupResult(failed) == nil {
		t.Error("one lost answer ended the sign-in")
	}
	failed.err = &control.Error{Code: control.CodeNotFound}
	if m.handleSetupResult(failed) != nil {
		t.Error("a session that is gone is read forever")
	}
}

func TestDraftIsMarkedAndNotLostByJumping(t *testing.T) {
	m := workspaceFixture(t)
	press(m, "enter")
	press(m, "p")
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "● unsaved draft") || !strings.Contains(view, "ctrl+s save") {
		t.Errorf("the draft is not marked:\n%s", view)
	}
	press(m, "1")
	if m.focus != focusMain || !m.workspace.dirty {
		t.Error("a block key left the draft")
	}
	press(m, "esc")
	press(m, "y")
	if m.focus != focusDashboard {
		t.Error("discarding did not return to the list")
	}
	press(m, "enter")
	press(m, "1")
	if m.focus != focusDashboard || m.activePanel != int(dashboardConnections) {
		t.Error("without a draft a block key goes there")
	}
}

func TestSignInProgressArrivesByEvent(t *testing.T) {
	m := signInApp(t)
	m.started, m.live, m.setupSessionID = true, true, "session"
	before := m.setupPollID
	m.handleEvent(eventMsg{event: control.Event{Topics: []control.Topic{control.TopicSetup}}})
	if m.setupPollID == before || m.setupChanged {
		t.Error("the event did not read the sign-in again")
	}
	m.setupSubmitting = true
	m.handleEvent(eventMsg{event: control.Event{Topics: []control.Topic{control.TopicSetup}}})
	if !m.setupChanged {
		t.Error("an event during a submission was forgotten")
	}
}
