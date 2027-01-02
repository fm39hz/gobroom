package tui

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/fm39hz/gobroom/internal/control"
)

const standingsFixture = `{"needs":[{"id":"code","label":"Code","boards":["arena-webdev"]},{"id":"general","label":"General"}],
 "boards":[{"id":"arena-webdev","label":"Arena WebDev","attribution":"Arena, CC BY 4.0","publishedAt":"2026-12-28","leader":"Top","leaderValue":1933,"models":9}],
 "models":[
  {"id":"p1","name":"aion","chat":true,"needs":{"code":{"position":3},"general":{"position":3}}},
  {"id":"p2","name":"glm","chat":true,"needs":{"code":{"position":2,"closeness":0.6,"evidence":[{"board":"arena-webdev","ratedAs":"GLM (Max)","value":1753,"closeness":0.6}]},"general":{"position":2,"closeness":1,"evidence":[{"board":"arena-text","ratedAs":"GLM","value":1500,"closeness":1}]}}},
  {"id":"p3","name":"painter","chat":false,"needs":{"code":{"position":4},"general":{"position":4}}},
  {"id":"p4","name":"zeta","chat":true,"pinned":true,"needs":{"code":{"position":1},"general":{"position":1}}}]}`

const physicalFixture = `[{"id":"p1","name":"aion","discoverable":true,"enabled":true},{"id":"p2","name":"glm","enabled":true},{"id":"p3","name":"painter","enabled":true},{"id":"p4","name":"zeta","enabled":true},{"id":"p5","name":"brand-new","enabled":true}]`

func rankedApp(t *testing.T) *app {
	t.Helper()
	m := newApp("")
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 42})
	for _, section := range []sectionID{sectionDiscovered, sectionComboModels, sectionConnections} {
		m.Update(fetchMsg{section: section, result: json.RawMessage(`[]`)})
	}
	m.Update(fetchMsg{section: sectionPhysical, result: json.RawMessage(physicalFixture)})
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	return m
}

func pressKeys(m *app, keys ...string) {
	for _, name := range keys {
		code, text := rune(name[0]), name
		switch name {
		case "tab":
			code, text = tea.KeyTab, ""
		case "esc":
			code, text = tea.KeyEscape, ""
		case "enter":
			code, text = tea.KeyEnter, ""
		case "space":
			code, text = tea.KeySpace, " "
		}
		m.Update(tea.KeyPressMsg{Code: code, Text: text})
	}
}

func rowNames(m *app) string {
	names := []string{}
	for _, item := range m.active().items {
		names = append(names, strings.TrimSpace(item.mark+" "+item.title))
	}
	return strings.Join(names, ", ")
}

func TestPhysicalListFollowsTheRankingOfTheChosenNeed(t *testing.T) {
	m := rankedApp(t)
	if got := rowNames(m); !strings.HasPrefix(got, "aion, ") { // in use, and no ranking yet
		t.Fatalf("unranked list: %s", got)
	}
	pressKeys(m, "s", "tab")
	if view := m.View().Content; !strings.Contains(view, "Press R to download") {
		t.Errorf("the popup does not say how to get scores:\n%s", view)
	}
	pressKeys(m, "esc")
	m.Update(fetchMsg{section: sectionStandings, result: json.RawMessage(standingsFixture)})
	if got, want := rowNames(m), "★ zeta, 60 glm, – aion, painter, brand-new"; got != want {
		t.Errorf("code order: %s, want %s", got, want)
	}
	if m.selectedEntry().title != "zeta" {
		t.Errorf("the cursor left the top for %s", m.selectedEntry().title)
	}
	if view := m.View().Content; !strings.Contains(view, "Physical ↓Code") || !strings.Contains(view, "★ zeta") {
		t.Errorf("the pane does not say how it is ordered:\n%s", view)
	}
	pressKeys(m, "s", "j", "enter")
	if got := rowNames(m); !strings.HasPrefix(got, "★ zeta, 100 glm") {
		t.Errorf("general order: %s", got)
	}
	// A failed load leaves the list as it is.
	m.Update(fetchMsg{section: sectionStandings, err: &control.Error{Code: control.CodeUnavailable, Message: "down"}})
	if m.active().err != "" || !strings.HasPrefix(rowNames(m), "★ zeta, 100 glm") {
		t.Errorf("a failed ranking load changed the list: %s %s", m.active().err, rowNames(m))
	}
}

func TestRankingIsExplainedWithItsSources(t *testing.T) {
	m := rankedApp(t)
	m.Update(fetchMsg{section: sectionStandings, result: json.RawMessage(standingsFixture)})
	detail := map[string]string{}
	for _, item := range m.active().items {
		detail[item.title] = item.detail
	}
	for name, parts := range map[string][]string{
		"glm":     {"60 of 100 · one leaderboard", "General    100 of 100", "Arena WebDev           1753 of 1933 · GLM (Max)", "Arena, CC BY 4.0 · 2026-12-28"},
		"aion":    {"Code       unrated"},
		"painter": {"Not a chat model"},
		"zeta":    {"Pinned to the top by you"},
	} {
		for _, part := range parts {
			if !strings.Contains(detail[name], part) {
				t.Errorf("%s does not say %q:\n%s", name, part, detail[name])
			}
		}
	}
}

func TestLeaderboardDownloadNeverClosesAForm(t *testing.T) {
	m := rankedApp(t)
	m.mode = modeForm
	m.form = newResourceForm(int(sectionPhysical), nil, "")
	form := m.form
	m.Update(standingsMsg{result: control.StandingsRefresh{Sources: []control.StandingsSource{{ID: "arena", Error: "offline"}, {ID: "openrouter", Boards: 3}}}})
	if m.form != form || m.mode != modeForm {
		t.Error("the form was closed")
	}
	if !strings.Contains(m.status, "3 leaderboards updated") || !strings.Contains(m.status, "arena failed") {
		t.Errorf("status %q", m.status)
	}
}

func TestRememberedCatalogFollowsItsInputs(t *testing.T) {
	m := rankedApp(t)
	m.Update(fetchMsg{section: sectionStandings, result: json.RawMessage(standingsFixture)})
	build := func() []entry {
		t.Helper()
		models, err := m.modelClient().Build(m.raw[sectionDiscovered], m.raw[sectionPhysical], m.raw[sectionComboModels])
		if err != nil {
			t.Fatal(err)
		}
		return models.Physical
	}
	first := build()
	first[0].title, first[1] = "edited by a caller", first[2]
	if again := build(); again[0].title != "zeta" || again[1].title != "glm" {
		t.Errorf("a caller's edit reached the next one: %s, %s", again[0].title, again[1].title)
	}
	m.Update(fetchMsg{section: sectionPhysical, result: json.RawMessage(`[{"id":"p2","name":"renamed","enabled":true}]`)})
	if rows := build(); len(rows) != 1 || rows[0].title != "renamed" {
		t.Errorf("new data was not read: %d rows", len(rows))
	}
}

func TestListRowDetailsExplainTheRankingAndReturnToTheList(t *testing.T) {
	m := rankedApp(t)
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"}) // the workspace is built before the ranking arrives
	m.Update(fetchMsg{section: sectionStandings, result: json.RawMessage(standingsFixture)})
	m.active().list.Select(1)
	m.syncDetail()
	m.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	if view := m.View().Content; !strings.Contains(view, "1753 of 1933") {
		t.Errorf("v does not explain the score of glm:\n%s", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.focus != focusDashboard || m.workspace.details || m.selectedEntry().title != "glm" {
		t.Error("Esc did not return to the list")
	}
}
