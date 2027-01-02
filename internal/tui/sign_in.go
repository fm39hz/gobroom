package tui

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fm39hz/gobroom/internal/control"
)

// account is the connection the workspace acts on: its owner, or the focused
// row when the workspace lists a provider's accounts.
func (w *mainWorkspace) account() (connection, bool) {
	if w == nil {
		return connection{}, false
	}
	if account, ok := w.owner.payload.(connection); ok {
		return account, true
	}
	if row := w.selectedEntry(); row != nil {
		account, ok := row.payload.(connection)
		return account, ok
	}
	return connection{}, false
}

// showsUnsignedAccount reports whether the loaded list still marks an account
// as waiting for its first sign-in.
func (m *app) showsUnsignedAccount(id string) bool {
	var accounts []connection
	if json.Unmarshal(m.raw[sectionConnections], &accounts) != nil {
		return false
	}
	return slices.ContainsFunc(accounts, func(account connection) bool { return account.ID == id && account.NeedsSignIn })
}

func setupURL(view control.AuthorizationSetupView) string {
	for _, action := range view.Actions {
		if action.URL != "" {
			return action.URL
		}
	}
	return ""
}

// signInURL is the page the focused account must visit, or empty when no
// sign-in for that account is waiting on the user.
func (m *app) signInURL() string {
	account, ok := m.workspace.account()
	if !ok || m.setupSessionID == "" || m.setupView.ConnectionID != account.ID || m.setupView.Status != "awaiting_user" {
		return ""
	}
	return setupURL(m.setupView)
}

func (m *app) signInPanel(width int) string {
	link := m.signInURL()
	if link == "" {
		return ""
	}
	lines := []string{
		boldStyle.Render("Sign in"), "",
		"1. Press o to open the sign-in page, or y to copy its address:", "",
		muted.Render(ansi.Hardwrap(link, max(20, width-2), false)), "",
	}
	for _, action := range m.setupView.Actions {
		if action.Code != "" {
			lines = append(lines, "   Enter this code there: "+boldStyle.Render(action.Code), "")
		}
	}
	lines = append(lines, "2. Approve access in the browser.", "")
	if len(m.setupView.CallbackModes) > 0 || len(m.setupInputs()) == 0 {
		lines = append(lines, "3. Return here. GoBroom finishes on its own once you approve.")
		if len(m.setupInputs()) > 0 {
			lines = append(lines, "", muted.Render("Browser on another machine? Copy the address it ends on, press D and paste it into url."))
		}
	} else {
		lines = append(lines, "3. Press D and paste the code or address the page gives you.")
	}
	return strings.Join(append(lines, "", muted.Render("Waiting for approval · O cancels")), "\n")
}

func (m *app) signInKey(key string) tea.Cmd {
	link := m.signInURL()
	if link == "" || key != "y" && key != "o" {
		return nil
	}
	if key == "y" {
		m.status = "sign-in address copied"
		return tea.SetClipboard(link)
	}
	if err := openBrowser(link); err != nil {
		m.status = "could not open a browser · press y to copy the address"
	} else {
		m.status = "sign-in page opened · waiting for approval"
	}
	return m.setupPoll()
}

// openBrowser hands a web address to the desktop. The address comes from a
// provider module, so anything but http(s) is refused.
var openBrowser = func(address string) error {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return fmt.Errorf("not a web address")
	}
	command := exec.Command("xdg-open", parsed.String())
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", parsed.String())
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", parsed.String())
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

// workspaceNextStep names the one key that moves an unusable account forward.
func workspaceNextStep(w *mainWorkspace) string {
	switch owner := w.owner.payload.(type) {
	case connection:
		switch {
		case owner.NeedsSignIn:
			return "Not signed in · press D to sign in"
		case !owner.Enabled:
			return "Account disabled · press b to enable it"
		case len(w.items) == 0:
			return "No models yet · press i to choose models to import"
		}
	case physicalModel:
		if len(w.items) == 0 {
			return "No sources yet · press a to add one"
		}
	case comboModel:
		if len(w.items) == 0 {
			return "No members yet · press a to add one"
		}
	case providerNode:
		if len(w.items) == 0 {
			return "No accounts yet · press a to add one"
		}
		if account, ok := w.account(); ok && account.NeedsSignIn {
			return "Not signed in · press D to sign in"
		}
	}
	return ""
}

// searchWorkspaceCandidates opens everything that can be added, with its search
// ready.
func (m *app) searchWorkspaceCandidates() tea.Cmd {
	w := m.workspace
	w.picking, w.picked = true, false
	w.candidates.ResetFilter()
	w.candidates.GoToStart()
	m.buildWorkspace(w)
	var cmd tea.Cmd
	w.candidates, cmd = updateSearchList(w.candidates, tea.KeyPressMsg{Code: '/', Text: "/"})
	m.status = "what you add goes into the draft · Ctrl+S saves"
	return cmd
}
