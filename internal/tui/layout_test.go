package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// paneRows lists the rows on which the dashboard panes and the footer start.
func paneRows(view string) []int {
	rows := make([]int, len(dashboardPanes))
	for index, line := range strings.Split(ansi.Strip(view), "\n") {
		for pane := range dashboardPanes {
			if strings.HasPrefix(line, fmt.Sprintf("┌─ [%d]", pane+1)) {
				rows[pane] = index
			}
		}
	}
	return rows
}

func TestNavigationNeverMovesThePanes(t *testing.T) {
	for _, size := range [][2]int{{156, 39}, {120, 30}, {200, 60}} {
		model := newApp("/tmp/gobroom.sock")
		model.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		long := make([]entry, 200)
		for index := range long {
			long[index] = entry{key: fmt.Sprint(index), title: fmt.Sprintf("row-%d", index), detail: strings.Repeat("a long detail line that wraps\n", index)}
		}
		model.setPaneItems(model.contextIndex(3, 0), long)
		model.setPaneItems(model.contextIndex(2, 0), []entry{{key: "p", title: "p", modelKind: "physical", payload: physicalModel{Name: "p", Enabled: true}}})
		want := ""
		for _, key := range "123456345" {
			model.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
			for range 3 {
				model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
				view := model.render()
				if lipgloss.Height(view) != size[1] || lipgloss.Width(view) != size[0] {
					t.Fatalf("%v pane %c: screen is %dx%d", size, key, lipgloss.Width(view), lipgloss.Height(view))
				}
				got := fmt.Sprint(paneRows(view))
				if want == "" {
					want = got
				}
				if got != want {
					t.Fatalf("%v pane %c moved the layout: %s, was %s", size, key, got, want)
				}
			}
		}
	}
}

func TestFilterMatchesNamesNotScatteredLetters(t *testing.T) {
	target := func(title, detail string) string { return entry{title: title, detail: detail}.FilterValue() }
	targets := []string{
		target("hy4", "global limits · model"),
		target("z-ai/glm-5.3", ""),
		target("reviewer", "sources orca/z-ai/glm-5.3"),
		target("glm-5.3-flash", ""),
		target("glm-5.3", ""),
	}
	for query, want := range map[string]string{
		"glm": "[3 4 1 2]", "glm-5.3": "[4 3 1 2]", "GLM flash": "[3]", "orca/": "[2]", "nowhere/": "[]", "rvwr": "[2]",
	} {
		got := []int{}
		for _, rank := range contextFilter(query, targets) {
			got = append(got, rank.Index)
		}
		if fmt.Sprint(got) != want {
			t.Errorf("query %q matched %v, want %s", query, got, want)
		}
	}
}

func TestReadingScreensContainNoJSON(t *testing.T) {
	status, err := makeEntries("status", json.RawMessage(`{"status":"ok","servingSnapshotVersion":7,"runtime":{"goroutines":3},"usagePersistence":{"received":8,"persisted":8}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	usage, err := makeEntries("usage.list", json.RawMessage(`[{"ID":1,"LogicalModel":"intern","ProviderNodeID":"node_1","Timestamp":"2026-12-31T10:22:46Z","RequestClass":"{\"operation\":{\"id\":\"chat.generate\"},\"format\":\"openai\",\"Tools\":true,\"Context\":\"small\"}"}]`), []providerNode{{ID: "node_1", Name: "OpenRouter"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, detail := range []string{status[0].detail, usage[0].detail, pretty(map[string]any{"modelsFound": 3, "endpoint": "https://x.test/v1", "list": []any{map[string]any{"id": "a"}}})} {
		if strings.ContainsAny(detail, `{}"`) {
			t.Errorf("JSON on a reading screen:\n%s", detail)
		}
	}
	if !strings.Contains(usage[0].detail, "chat.generate · openai · small context · tools") || !strings.Contains(usage[0].detail, "OpenRouter") {
		t.Errorf("usage detail lost information:\n%s", usage[0].detail)
	}
}

func TestReadingScreenScrollsToItsEnd(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	model.Update(tea.KeyPressMsg{Code: '4', Text: "4"})
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "1", title: "usage", detail: strings.Repeat("line\n", 60) + "the end", payload: usageRecord{ID: 1}}})
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for range 80 {
		model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
		model.render()
	}
	if view := ansi.Strip(model.render()); !strings.Contains(view, "the end") {
		t.Fatalf("j did not reach the end:\n%s", view)
	}
}
