package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestQuotaGroupFormKeepsMemberCursorAndHelpVisible(t *testing.T) {
	model, rpc := newNetworkTestApp(t)
	networkTestOpen(t, model, rpc)
	networkTestRun(t, model, networkTestKey(t, model, 'g'))
	for index := 2; index < 50; index++ {
		model.network.groups.connections = append(model.network.groups.connections, connection{ID: fmt.Sprintf("c-%d", index), Name: fmt.Sprintf("Account %02d", index)})
	}
	networkTestRun(t, model, networkTestKey(t, model, 'a'))
	for range 3 {
		networkTestRun(t, model, networkTestKey(t, model, tea.KeyDown))
	}
	for range 49 {
		networkTestRun(t, model, networkTestKey(t, model, 'j'))
	}
	model.width, model.height = 80, 24
	model.resize()
	view := ansi.Strip(model.render())
	if lipgloss.Height(view) != model.height {
		t.Fatalf("form exceeds main content height: %d", lipgloss.Height(view))
	}
	if !strings.Contains(view, "Account 49") || !strings.Contains(view, "ctrl+s save") || strings.Contains(view, "[ ] Account A") {
		t.Fatal("selected member and save/cancel help did not stay visible while scrolling")
	}
}
