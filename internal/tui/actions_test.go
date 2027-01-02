package tui

import (
	"errors"
	"slices"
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
			m.workspace.picking, m.workspace.dirty = column == 1, column == 1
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
		"candidates": func(m *app) { press(m, "enter"); press(m, "a") },
		"models":     func(m *app) { press(m, "["); press(m, "s") },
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

// openRoutes opens an account that has the routes of one provider.
func openRoutes(m *app, node string) {
	m.focus = focusMain
	m.workspace = m.newWorkspace(entry{key: "account", title: "account", payload: connection{ID: "account", ProviderNodeID: node, Enabled: true}}, nil)
}

func selectRoute(t *testing.T, m *app, id string) {
	t.Helper()
	index := slices.IndexFunc(m.workspace.items, func(row entry) bool { return row.key == id })
	if index < 0 {
		t.Fatalf("route %s is not in the account", id)
	}
	m.workspace.rows.Select(index)
}

func TestAddingMembersHappensInAPopup(t *testing.T) {
	m := workspaceFixture(t)
	runMenu(m, "new combo")
	press(m, "esc")
	press(m, "enter")
	w := m.workspace
	press(m, "d")
	if len(w.combo.Members) != 1 || strings.Contains(ansi.Strip(m.renderWorkspace()), "model-a") {
		t.Fatalf("members: %+v", w.combo.Members)
	}
	press(m, "a")
	for _, letter := range "model-a" {
		press(m, string(letter))
	}
	press(m, "down") // from the search to the list
	press(m, "up")
	press(m, "enter")
	if w.picking || len(w.combo.Members) != 2 || w.combo.Members[1].ID != "model-a" || !w.dirty {
		t.Fatalf("Enter did not add the first hit: picking=%v members=%+v", w.picking, w.combo.Members)
	}
	press(m, "a")
	press(m, "enter")
	press(m, "space")
	press(m, "space")
	press(m, "enter") // the row was added and removed on purpose
	if w.picking || len(w.combo.Members) != 2 {
		t.Errorf("Enter after Space changed the members again: %+v", w.combo.Members)
	}
	press(m, "a")
	press(m, "1") // typed into the search
	if m.focus != focusMain || w.candidates.FilterInput.Value() != "1" {
		t.Error("a digit left the search")
	}
	press(m, "esc")
	if w.picking || m.focus != focusMain || w.leaving {
		t.Error("Esc does not simply close the popup")
	}
}

func TestAccountShowsWhatItsRoutesAreUsedFor(t *testing.T) {
	m := workspaceFixture(t)
	evidence := func(status string) string {
		return `"enabled":true,"providerNodeId":"provider","providerPrefix":"vendor","connectionAvailability":[{"connectionId":"account","status":"` + status + `","enabled":true}]`
	}
	m.raw[sectionDiscovered] = []byte(`[
		{"id":"gone","externalId":"a-gone",` + evidence("not_listed") + `},
		{"id":"route-a","externalId":"b-used",` + evidence("available") + `},
		{"id":"new","externalId":"c-new",` + evidence("available") + `},
		{"id":"orphan","externalId":"d-orphan","providerNodeId":"provider","providerPrefix":"vendor","enabled":true}]`)
	openRoutes(m, "provider")
	m.resize()
	var order []string
	for _, row := range m.workspace.items {
		order = append(order, row.key)
	}
	if got := strings.Join(order, " "); got != "new route-a gone orphan" {
		t.Errorf("order: %s", got)
	}
	view := ansi.Strip(m.renderWorkspace())
	for _, text := range []string{"1 without a model · 2 unusable", "no model yet", "→ model-a", "the provider does not list it", "no account is known to have it"} {
		if !strings.Contains(view, text) {
			t.Errorf("missing %q:\n%s", text, view)
		}
	}
	press(m, "c")
	if m.form == nil || m.form.method != control.PhysicalModelsUpsert.Name() {
		t.Fatal("c does not create a model from the route")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "1. vendor/c-new") {
		t.Errorf("the form does not name the route:\n%s", view)
	}
	press(m, "esc")
	m.openForm(newComboModelForm([]modelReference{{Kind: "physical", ID: "model-a", Weight: 2}}))
	if got := m.memberNames(m.form); len(got) != 1 || got[0] != "model-a · physical · weight 2" {
		t.Errorf("combo members: %q", got)
	}
}

func TestCandidatePopupSaysWhatIsWrong(t *testing.T) {
	m := workspaceFixture(t)
	press(m, "enter")
	press(m, "a")
	press(m, "enter")
	press(m, "A")
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "search for something first") || m.workspace.dirty {
		t.Errorf("A without a search is not explained:\n%s", view)
	}
}

func TestAccountPickerKeepsItsRowsWhenModelsChange(t *testing.T) {
	m := workspaceFixture(t)
	m.raw[sectionProviders] = []byte(`[{"ID":"provider","Prefix":"vendor"}]`)
	m.openForm(newCustomModelForm("provider", []string{"account-a"}, nil))
	m.openCustomConnectionPicker()
	before := len(m.picker.Items())
	m.Update(fetchMsg{section: sectionModels, result: []byte(`[{"id":"x","nodeId":"provider","externalId":"x","kind":"discovered"}]`)})
	if row, ok := m.picker.SelectedItem().(entry); !ok || row.key != "account-a" || len(m.picker.Items()) != before || before != 2 {
		t.Errorf("the accounts were replaced: %+v", m.picker.Items())
	}
}
