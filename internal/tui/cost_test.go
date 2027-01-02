package tui

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/fm39hz/gobroom/internal/control"
)

const costFixture = `{"needs":[{"id":"code","label":"Code","boards":["arena-webdev"]},{"id":"writing","label":"Writing","boards":["arena-creative-writing"]}],
 "boards":[{"id":"arena-webdev","label":"Arena WebDev","leader":"Top","leaderValue":1933,"models":9}],
 "models":[
  {"id":"p1","name":"aion","chat":true,"costPosition":3,"access":{"class":"metered","price":{"input":1.4,"output":4.4}},"needs":{"code":{"position":1,"closeness":0.9,"evidence":[{"board":"arena-webdev"}]},"writing":{"position":3}}},
  {"id":"p2","name":"glm","chat":true,"costPosition":1,"access":{"class":"free","offers":[
    {"routeId":"r1","connectionId":"c1","class":"free","reason":"priced at zero"},
    {"routeId":"r2","connectionId":"c1","class":"locked","price":{"input":2,"output":8},"reason":"the account has no credit"}]},"needs":{"code":{"position":3,"closeness":0.4,"evidence":[{"board":"arena-webdev"}]},"writing":{"position":2}}},
  {"id":"p3","name":"painter","chat":true,"hidden":true,"costPosition":4,"access":{"class":"locked"},"needs":{"code":{"position":2,"closeness":0.8,"evidence":[{"board":"arena-webdev"}]},"writing":{"position":4}}},
  {"id":"p4","name":"zeta","chat":true,"costPosition":2,"access":{"class":"plan","waiting":true},"needs":{"code":{"position":4,"closeness":0.2,"evidence":[{"board":"arena-webdev"}]},"writing":{"position":1,"closeness":1,"evidence":[{"board":"arena-creative-writing"}]}}}]}`

func TestTaskAndCostAreChosenSeparatelyInOnePopup(t *testing.T) {
	m := rankedApp(t)
	m.choiceFile = filepath.Join(t.TempDir(), "gobroom", "tui.json")
	m.Update(fetchMsg{section: sectionStandings, result: json.RawMessage(costFixture)})
	expect := func(when, want string) {
		t.Helper()
		if got := rowNames(m); got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	expect("best at code", "90 aion, 40 glm, 20 zeta, brand-new")
	if view := m.View().Content; !strings.Contains(view, "1 hidden") {
		t.Errorf("the frame does not say that a model is hidden:\n%s", view)
	}
	for _, item := range m.active().items {
		want := map[string]string{"aion": "$1.4/4.4 · ", "glm": "free · ", "zeta": "in plan · out of quota · "}[item.title]
		if !strings.HasPrefix(item.summary, want) {
			t.Errorf("%s reads %q, want %q first", item.title, item.summary, want)
		}
	}

	pressKeys(m, "s")
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "› Code") || !strings.Contains(plain, "Writing") || !strings.Contains(plain, "[2] Providers") {
		t.Errorf("the popup does not lie over the lists:\n%s", plain)
	}
	pressKeys(m, "j")
	expect("the list follows the cursor", "100 zeta, – glm, – aion, brand-new")
	pressKeys(m, "tab", "space") // the Cost tab starts at Free
	expect("free models left out, still by writing", "100 zeta, – aion, brand-new")
	pressKeys(m, "space", "j", "j", "space")
	expect("paid models left out", "100 zeta, – glm, brand-new")
	pressKeys(m, "space", "j", "j", "space")
	expect("also what no account can use", "100 zeta, – glm, – aion, – painter, brand-new")
	pressKeys(m, "space", "j", "space")
	expect("at most $1", "100 zeta, – glm, brand-new")
	pressKeys(m, "space")
	expect("at most $3", "100 zeta, – glm, – aion, brand-new")
	pressKeys(m, "j", "space")
	expect("cheapest first", "– glm, 100 zeta, – aion, brand-new")
	if title := ansi.Strip(m.View().Content); !strings.Contains(title, "Physical ↓Cost") {
		t.Error("the tab does not say that cost decides the order")
	}
	pressKeys(m, "tab", "k")
	expect("the task changes, the cost choice stays", "40 glm, 20 zeta, 90 aion, brand-new")
	if !m.standings.choice.CheapestFirst || m.standings.choice.PriceLimit != 3 {
		t.Errorf("the task tab changed the cost: %+v", m.standings.choice)
	}
	pressKeys(m, "enter")
	if kept := loadModelChoice(m.choiceFile); kept != m.standings.choice || kept.Task != "code" {
		t.Errorf("kept %+v, shown %+v", kept, m.standings.choice)
	}
	pressKeys(m, "s", "j", "esc")
	if m.mode != modeBrowse || m.standings.choice != loadModelChoice(m.choiceFile) {
		t.Errorf("Esc did not undo the change: %+v", m.standings.choice)
	}
	pressKeys(m, "v")
	if view := m.View().Content; !strings.Contains(view, "the account has no credit") || !strings.Contains(view, "$2/8") {
		t.Errorf("the details do not explain the cost:\n%s", view)
	}
}

func TestPopupFitsSmallScreens(t *testing.T) {
	m := rankedApp(t)
	m.Update(fetchMsg{section: sectionStandings, result: json.RawMessage(costFixture)})
	pressKeys(m, "s")
	for _, size := range [][2]int{{150, 42}, {80, 24}, {50, 14}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for range 2 {
			rows := strings.Split(m.View().Content, "\n")
			if len(rows) != size[1] {
				t.Errorf("%v: %d rows", size, len(rows))
			}
			for _, row := range rows {
				if width := ansi.StringWidth(row); width > size[0] {
					t.Errorf("%v: a row is %d wide", size, width)
				}
			}
			pressKeys(m, "tab")
		}
	}
}

func TestConnectionFormDeclaresBilling(t *testing.T) {
	form := newResourceForm(int(sectionConnections), &entry{payload: connection{Connection: control.Connection{ID: "c1", Name: "main", Billing: "plan"}}}, "")
	for _, input := range form.inputs {
		if input.Value() == "plan" {
			return
		}
	}
	t.Error("the form does not show the declared billing")
}
