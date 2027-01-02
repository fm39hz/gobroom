package tui

import (
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

var version = "dev"

// Run starts the optional interactive control client. The daemon remains the
// sole owner of configuration and runtime state; the TUI only speaks IPC.
func Run(ipcPath, appVersion string) error {
	if appVersion != "" {
		version = appVersion
	}
	model := newApp(ipcPath)
	if directory, err := os.UserConfigDir(); err == nil {
		model.choiceFile = filepath.Join(directory, "gobroom", "tui.json")
		model.standings.choice = loadModelChoice(model.choiceFile)
	}
	defer model.discardSetupInput()
	_, err := tea.NewProgram(model).Run()
	return err
}
