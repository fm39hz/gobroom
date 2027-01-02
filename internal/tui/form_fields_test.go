package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func editProvider(t *testing.T) *app {
	t.Helper()
	m := workspaceFixture(t)
	node := providerNode{ID: "provider", Name: "Codex", Prefix: "cx", BaseURL: "https://api.example/v1", Protocol: "openai_responses", DefinitionID: "codex", DefinitionContractVersion: 2, ModelsPath: "/models", AuthMode: "oauth2"}
	m.openForm(newResourceForm(int(sectionProviders), &entry{payload: node}, ""))
	return m
}

func at(m *app, key string) string { return m.form.inputs[formFieldIndex(m.form, key)].Value() }

func TestFormAlignsValuesAndMarksOnlyTheActiveField(t *testing.T) {
	m := editProvider(t)
	view := m.formPopup()
	column := -1
	for index, row := range view.rows {
		if strings.Contains(row, "\x1b[7m  ") || strings.Contains(row, "\x1b[1;7m") && index != m.form.active {
			t.Errorf("row %d is highlighted without being active: %q", index, row)
		}
		plain := ansi.Strip(row)
		if strings.HasPrefix(plain, "› ") != (index == 0) {
			t.Errorf("cursor is wrong on row %d: %q", index, plain)
		}
		for _, value := range []string{"Codex", "https://", "OpenAI Responses", "Browser sign-in", "3 hidden"} {
			if found := strings.Index(strings.Replace(plain, "› ", "  ", 1), value); found >= 0 {
				if column < 0 {
					column = found
				}
				if found != column {
					t.Errorf("%q starts at %d, others at %d", value, found, column)
				}
			}
		}
	}
	if text := ansi.Strip(strings.Join(view.rows, "\n")); strings.Contains(text, "Definition") || strings.Contains(text, "openai_responses") {
		t.Errorf("internal names are shown:\n%s", text)
	}
}

func TestChoicesAreNotTypedAndTheDefinitionFollowsTheProtocol(t *testing.T) {
	m := editProvider(t)
	press(m, "down")
	press(m, "down")
	press(m, "down")
	press(m, "x")
	if at(m, "protocol") != "openai_responses" {
		t.Fatalf("typing changed a choice to %q", at(m, "protocol"))
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	params, err := m.form.Params()
	if _, pinned := params["definitionId"]; err != nil || params["protocol"] != "anthropic" || pinned {
		t.Errorf("the old definition stays with the new protocol: %v %v", params, err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if at(m, "protocol") != "openai_responses" || at(m, "definitionId") != "codex" || at(m, "definitionContractVersion") != "2" {
		t.Errorf("going back lost the definition: %q %q", at(m, "definitionId"), at(m, "definitionContractVersion"))
	}
}

func TestMoreSettingsOpenOnDemandAndForTheirProblems(t *testing.T) {
	m := editProvider(t)
	version := formFieldIndex(m.form, "definitionContractVersion")
	for range 6 {
		press(m, "down")
	}
	if m.form.active != 0 {
		t.Errorf("Moving stopped at the hidden field %d", m.form.active)
	}
	m.form.inputs[version].SetValue("zero")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if m.form == nil || m.form.active != version || !m.form.visible(version) {
		t.Fatal("the form does not go to the field with the problem")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Definition version must be a positive number") {
		t.Errorf("the problem is not shown:\n%s", view)
	}
}

func TestNewComboPicksItsMembersFromAList(t *testing.T) {
	m := workspaceFixture(t)
	m.openForm(newComboModelForm(nil))
	m.form.memberMode = true
	press(m, "a")
	if m.mode != modeSourcePicker {
		t.Fatalf("a opens mode %v", m.mode)
	}
	press(m, "enter")
	press(m, "enter")
	if m.mode != modeForm || len(m.form.typedMembers) != 1 || m.form.typedMembers[0].ID == "" {
		t.Errorf("Enter did not add the highlighted model: %+v", m.form.typedMembers)
	}
}

func TestReplacedFormKeepsItsWidth(t *testing.T) {
	m := newPaneTestApp(t)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	m.openForm(newProviderPresetForm("openai"))
	name := formFieldIndex(m.form, "name")
	before := m.form.inputs[name].Width()
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if after := m.form.inputs[name].Width(); before >= 64 || after != before {
		t.Errorf("the input is %d wide after choosing another provider, was %d", after, before)
	}
}

func TestFormProblemStaysVisibleInASmallTerminal(t *testing.T) {
	m := editProvider(t)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 14})
	m.form.inputs[formFieldIndex(m.form, "more")].SetValue("true")
	m.form.problem = "the provider refused it"
	m.form.focus(formFieldIndex(m.form, "definitionId"))
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "the provider refused it") || !strings.Contains(view, "› Definition") {
		t.Errorf("the problem or the field is cut off:\n%s", view)
	}
}
