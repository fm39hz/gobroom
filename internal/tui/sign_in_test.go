package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fm39hz/gobroom/internal/control"
)

func signInApp(t *testing.T) *app {
	t.Helper()
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height, model.focus = 160, 44, focusMain
	model.raw[sectionConnections] = json.RawMessage(`[{"ID":"connection-setup","Name":"Codex","CredentialType":"oauth2","Enabled":true,"needsSignIn":true}]`)
	model.workspace = model.newWorkspace(entry{key: "connection-setup", title: "Codex", payload: connection{ID: "connection-setup", Name: "Codex", CredentialType: "oauth2", Enabled: true, NeedsSignIn: true}}, nil)
	model.resize()
	return model
}

func TestSignInShowsPageBeforeManualInput(t *testing.T) {
	model := signInApp(t)
	model.raw[sectionExtensionCatalog] = setupActionCatalog(t)
	if view := ansi.Strip(model.renderWorkspace()); !strings.Contains(view, "Not signed in · press D to sign in") {
		t.Fatalf("no sign-in guidance: %s", view)
	}
	model.setupEpoch, model.setupStartPending, model.setupAutoOpen = 1, true, true
	view := setupActionView("session", 1,
		map[string]any{"id": "open", "kind": "open_url", "label": "Approve", "url": "https://login.test/authorize?a=1"},
		map[string]any{"id": "paste", "kind": "input", "label": "Paste", "inputSchemaRef": setupActionSchemaRef})
	updated, _ := model.Update(setupResultMsg{epoch: 1, method: "auth.setup.start", result: view})
	model = updated.(*app)
	if model.form != nil || model.setupFormPending || model.pendingSetupInput {
		t.Fatal("manual input opened before the sign-in page was shown")
	}
	if view := ansi.Strip(model.renderWorkspace()); !strings.Contains(view, "https://login.test/authorize?a=1") || !strings.Contains(view, "Press o to open") {
		t.Fatalf("sign-in page missing: %s", view)
	}
	var opened string
	original := openBrowser
	openBrowser = func(address string) error { opened = address; return nil }
	defer func() { openBrowser = original }()
	model.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if opened != "https://login.test/authorize?a=1" {
		t.Fatalf("opened %q", opened)
	}
	if model.openSetupInput() == nil {
		t.Fatal("manual input is no longer reachable")
	}
}

func TestOpenBrowserRefusesNonWebAddresses(t *testing.T) {
	for _, address := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "https:", "--help"} {
		if openBrowser(address) == nil {
			t.Errorf("opened %q", address)
		}
	}
}

func TestPhysicalSourcesOfferEveryRouteOfTheModel(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height, model.focus = 160, 44, focusMain
	model.raw[sectionDiscovered] = json.RawMessage(`[
		{"id":"a","providerPrefix":"one","kind":"discovered","externalId":"z-ai/glm-5.3","modelName":"glm-5.3","enabled":true},
		{"id":"b","providerPrefix":"two","kind":"discovered","externalId":"glm-5.3","modelName":"glm-5.3","enabled":true},
		{"id":"c","providerPrefix":"three","kind":"discovered","externalId":"z-ai/glm-5.3:free","modelName":"glm-5.3","enabled":true},
		{"id":"d","providerPrefix":"one","kind":"discovered","externalId":"z-ai/glm-5.4","modelName":"glm-5.4","enabled":true}]`)
	physical := physicalModel{ID: "phy", Name: "glm-5.3", Identity: control.PhysicalIdentity{CanonicalName: "z-ai/glm-5.3"}, Sources: []routeReference{{RouteID: "a", Fidelity: "alias"}}, Enabled: true}
	model.workspace = model.newWorkspace(entry{key: "glm-5.3", title: "glm-5.3", modelKind: "physical", payload: physical}, nil)
	model.resize()
	if items := model.workspace.candidateItems; len(items) != 4 || items[3].key != "d" {
		t.Fatalf("the offers of glm-5.3 do not come first: %+v", items)
	}
	model.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	w := model.workspace
	if !w.picking || len(w.candidateItems) != 4 || w.candidates.FilterState() != list.Filtering {
		t.Fatalf("a did not open the source search: picking=%v candidates=%d filter=%v", w.picking, len(w.candidateItems), w.candidates.FilterState())
	}
	for _, char := range "two" {
		model.Update(tea.KeyPressMsg{Code: char, Text: string(char)})
	}
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if len(w.physical.Sources) != 2 || w.physical.Sources[1].RouteID != "b" || !w.dirty {
		t.Fatalf("source not staged: %+v dirty=%v", w.physical.Sources, w.dirty)
	}
}
