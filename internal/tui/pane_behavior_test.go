package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func press(model *app, name string) {
	message := tea.KeyPressMsg{Text: name, Code: []rune(name)[0]}
	switch name {
	case "enter":
		message = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		message = tea.KeyPressMsg{Code: tea.KeyEsc}
	case "tab":
		message = tea.KeyPressMsg{Code: tea.KeyTab}
	case "space":
		message = tea.KeyPressMsg{Code: tea.KeySpace}
	case "down":
		message = tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		message = tea.KeyPressMsg{Code: tea.KeyUp}
	case "pgdown":
		message = tea.KeyPressMsg{Code: tea.KeyPgDown}
	}
	model.Update(message)
}

func newPaneTestApp(t *testing.T) *app {
	t.Helper()
	model := newApp("/tmp/gobroom.sock")
	model.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	usage := make([]map[string]any, 30)
	for index := range usage {
		usage[index] = map[string]any{"ID": index + 1, "LogicalModel": fmt.Sprintf("model-%02d", index), "Status": "success", "RequestClass": strings.Repeat("long ", 1500)}
	}
	usageJSON, _ := json.Marshal(usage)
	for _, section := range []struct {
		id  sectionID
		raw string
	}{
		{sectionProviders, `[{"ID":"p1","Name":"Alpha","Enabled":true},{"ID":"p2","Name":"Beta","Enabled":true},{"ID":"p3","Name":"Gamma","Enabled":true}]`},
		{sectionConnections, `[{"ID":"c1","ProviderNodeID":"p1","Name":"alpha-account","Enabled":true},{"ID":"c2","ProviderNodeID":"p2","Name":"beta-account","Enabled":true}]`},
		{sectionUsage, string(usageJSON)},
	} {
		model.Update(fetchMsg{section: section.id, result: json.RawMessage(section.raw)})
	}
	return model
}

func TestProvidersBlockOpensOneProviderAndReturns(t *testing.T) {
	model := newPaneTestApp(t)
	if view := model.active().definition.view; view != "providers" {
		t.Fatalf("started on %s", view)
	}
	press(model, "]")
	if model.insideProvider() {
		t.Fatal("] reached the connections without choosing a provider")
	}
	press(model, "j")
	press(model, "enter")
	if model.focus != focusDashboard || len(model.active().items) != 1 || model.selectedEntry().key != "c2" {
		t.Fatalf("Enter on Beta shows %#v", model.active().items)
	}
	if view := ansi.Strip(model.render()); !strings.Contains(view, "[1] Providers › Beta") || strings.Contains(view, "alpha-account") {
		t.Fatalf("opened provider is not shown:\n%s", view)
	}
	// A background refresh must not bring other providers' accounts in.
	model.Update(fetchMsg{section: sectionConnections, result: json.RawMessage(`[{"ID":"c1","ProviderNodeID":"p1","Name":"alpha-account"},{"ID":"c2","ProviderNodeID":"p2","Name":"beta-account"},{"ID":"c3","ProviderNodeID":"p2","Name":"beta-two"}]`)})
	if len(model.active().items) != 2 {
		t.Fatalf("refresh shows %#v", model.active().items)
	}
	press(model, "a")
	if model.form == nil || model.form.method != "connections.create" || model.form.inputs[formFieldIndex(model.form, "providerNodeId")].Value() != "p2" {
		t.Fatal("c does not add a connection to the open provider")
	}
	press(model, "esc")
	press(model, "esc")
	if model.insideProvider() || model.selectedEntry().key != "p2" {
		t.Fatal("Esc did not return to Beta in the provider list")
	}
	press(model, "e")
	if model.form == nil || model.form.method != "providers.update" {
		t.Fatal("e does not edit the provider")
	}
	press(model, "esc")
	press(model, "j")
	press(model, "enter")
	if view := ansi.Strip(model.render()); !strings.Contains(view, "No connections yet") {
		t.Fatalf("empty provider gives no next step:\n%s", view)
	}
}

func TestFailedRefreshNeverLeavesAnotherProvidersConnectionSelected(t *testing.T) {
	model := newPaneTestApp(t)
	press(model, "enter")
	if model.selectedEntry().key != "c1" {
		t.Fatal("Alpha did not open")
	}
	model.Update(fetchMsg{section: sectionConnections, err: os.ErrDeadlineExceeded})
	press(model, "esc")
	press(model, "j")
	press(model, "enter")
	if selected := model.selectedEntry(); selected != nil {
		t.Fatalf("Beta offers %s", selected.key)
	}
}

func TestMainPaneScrollsWithoutMovingTheLeft(t *testing.T) {
	model := newPaneTestApp(t)
	press(model, "3")
	if model.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("the wheel is left to the terminal")
	}
	before := model.selectedEntry().key
	wheel := func(x int) { model.Update(tea.MouseWheelMsg{X: x, Y: 10, Button: tea.MouseWheelDown}) }
	wheel(100)
	model.render()
	if model.detail.YOffset() != wheelStep || model.selectedEntry().key != before || model.focus != focusDashboard {
		t.Fatalf("wheel over main: offset=%d row=%s focus=%v", model.detail.YOffset(), model.selectedEntry().key, model.focus)
	}
	press(model, "J")
	press(model, "pgdown")
	model.render()
	if model.detail.YOffset() <= wheelStep+1 || model.selectedEntry().key != before {
		t.Fatalf("keys: offset=%d row=%s", model.detail.YOffset(), model.selectedEntry().key)
	}
	// Line 10 on the left is another block: that one scrolls, not the active.
	wheel(5)
	if model.selectedEntry().key != before || model.activePanel != int(dashboardRequests) {
		t.Fatal("wheel over another block moved the active one")
	}
	press(model, "j")
	model.render()
	if model.detail.YOffset() != 0 {
		t.Fatal("a new row did not start at its first line")
	}
}

func TestClickFocusesTheRowUnderThePointer(t *testing.T) {
	model := newPaneTestApp(t)
	press(model, "3")
	for y, row := range strings.Split(ansi.Strip(model.render()), "\n") {
		if strings.Contains(row, "  Gamma") {
			model.Update(tea.MouseClickMsg{X: 5, Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if model.activePanel != int(dashboardConnections) || model.selectedEntry().key != "p3" {
		t.Fatalf("click focused pane %d row %v", model.activePanel, model.selectedEntry())
	}
	model.Update(tea.MouseClickMsg{X: 100, Y: 10, Button: tea.MouseLeft})
	if model.focus != focusMain {
		t.Fatal("click did not focus main")
	}
	model.workspace.dirty = true
	model.Update(tea.MouseClickMsg{X: 5, Y: 5, Button: tea.MouseLeft})
	if model.focus != focusMain || !model.workspace.dirty {
		t.Fatal("a click discarded an unsaved draft")
	}
}

func TestListsShowATickOnlyOnMarkedRows(t *testing.T) {
	model := newPaneTestApp(t)
	for _, name := range []string{"1", "2", "4", "5", "6"} {
		press(model, name)
		press(model, "space")
		if view := ansi.Strip(model.render()); strings.Contains(view, "[ ]") || strings.Contains(view, "✓ ") || model.selectedCount() != 0 {
			t.Fatalf("pane %s offers marking:\n%s", name, view)
		}
	}
	model.setPaneItems(model.contextIndex(int(dashboardModels), physicalTab), []entry{{key: "glm", title: "glm", modelKind: "physical", payload: physicalModel{Name: "glm"}}})
	press(model, "2")
	if view := ansi.Strip(model.render()); !strings.Contains(view, "› glm") || strings.Contains(view, "[ ]") {
		t.Fatalf("an unmarked model is not plain:\n%s", view)
	}
	press(model, "space")
	if view := ansi.Strip(model.render()); !strings.Contains(view, "✓ glm") {
		t.Fatalf("models cannot be marked:\n%s", view)
	}
}

func TestFramesAreRoundedAndStylesHaveOneHome(t *testing.T) {
	view := ansi.Strip(newPaneTestApp(t).render())
	if strings.ContainsAny(view, "┌┐└┘") || !strings.ContainsRune(view, '╭') || !strings.Contains(view, "1 of 3 ─╯") {
		t.Fatalf("frames are not rounded or lost their position:\n%s", view)
	}
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if name != "style.go" && !strings.HasSuffix(name, "_test.go") && (strings.Contains(string(source), "lipgloss.NewStyle") || strings.Contains(string(source), "lipgloss.Color")) {
			t.Errorf("%s builds its own style; declare it in style.go", name)
		}
	}
}
