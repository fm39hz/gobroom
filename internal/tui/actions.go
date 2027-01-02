package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

// action is one thing a person can do. Key handling, the command menu, the help
// and the footer all read the same list, so they cannot disagree.
//
// A key means the same thing wherever it works: see keyMeanings. What is rarely
// needed has no key and is found in the command menu.
type action struct {
	key   string // empty: command menu only
	name  string // what one types in the command menu
	label string // what it does here
	draft bool   // it needs the opened object to be current and not being saved
	run   func(*app) tea.Cmd
}

// keyMeanings is the vocabulary. A test holds every action to it.
var keyMeanings = map[string]string{
	"enter":  "open",
	"a":      "add",
	"e":      "edit the row",
	"E":      "edit what is open",
	"d":      "delete or remove",
	"c":      "create a model from the marked rows",
	"p":      "expose or hide a model",
	"*":      "pin",
	"v":      "details",
	"s":      "choose which models are shown",
	"t":      "test",
	"x":      "explain the routes",
	"i":      "import models",
	"D":      "sign in",
	"O":      "cancel the sign-in",
	"b":      "turn on or off",
	"C":      "matching or all candidates",
	"A":      "all shown rows",
	"f":      "fidelity",
	"+":      "more weight",
	"-":      "less weight",
	"ctrl+j": "move down",
	"ctrl+k": "move up",
	"ctrl+s": "save",
	"r":      "read again",
	"R":      "update from outside",
	"z":      "zoom",
	":":      "command menu",
	"?":      "help",
	"q":      "quit",
}

// do adapts a method without a command.
func do(run func(*app)) func(*app) tea.Cmd {
	return func(m *app) tea.Cmd { run(m); return nil }
}

// actions lists what can be done now, the most useful first.
func (m *app) actions() []action {
	var here []action
	if m.focus == focusMain {
		if m.workspace != nil && !m.workspace.details {
			here = m.workspaceActions(m.workspace)
		}
	} else {
		here = m.listActions()
	}
	return append(here,
		action{key: "r", name: "read this view again", label: "refresh", run: (*app).readAgain},
		action{key: "z", name: "zoom: normal, half or full size", label: "zoom", run: do(func(m *app) { m.screenMode = (m.screenMode + 1) % 3; m.resize() })},
		action{key: ":", name: "this menu, by name", label: "menu", run: do((*app).openMenu)},
		action{key: "?", name: "all keys of this screen", label: "keys", run: do(func(m *app) { m.mode, m.helpTop = modeHelp, 0 })},
		action{key: "q", name: "quit", label: "quit", run: (*app).quit},
	)
}

func (m *app) listActions() []action {
	edit := action{key: "e", name: "edit", label: "edit", run: (*app).editRow}
	remove := action{key: "d", name: "delete", label: "delete", run: (*app).confirmDelete}
	open := action{key: "enter", name: "open", label: "open", run: (*app).openRow}
	details := action{key: "v", name: "details", label: "details", run: do((*app).showListDetails)}
	show := action{key: "s", name: "show models by", label: "task and cost", run: do((*app).openModelChoice)}
	expose := action{key: "p", name: "expose or hide", label: "expose / hide", run: (*app).toggleExposure}
	routes := action{key: "x", name: "routes", label: "routes", run: (*app).explainRow}
	combo := action{key: "c", name: "combo from marked models", label: "combo of marked", run: do((*app).composeMarked)}
	reconcile := action{key: "R", name: "update models and leaderboards", label: "update", run: (*app).reconcile}
	switch m.active().definition.view {
	case "providers":
		open.label = "accounts"
		return []action{open,
			{key: "a", name: "new provider", label: "add provider", run: do((*app).addHere)},
			{key: "i", name: "import models", label: "import models", run: (*app).testAndDiscover},
			edit, remove, details}
	case "connections":
		return append([]action{open,
			{key: "D", name: "sign in", label: "sign in", run: onAccount((*app).startSetupForAccount)},
			{key: "i", name: "import models", label: "import models", run: onAccount((*app).previewConnectionModels)},
			{key: "t", name: "test", label: "test", run: onAccount((*app).testConnection)},
			edit,
			{key: "a", name: "new account", label: "add account", run: do((*app).addHere)},
			{key: "b", name: "enable or disable", label: "on / off", run: onAccount((*app).toggleConnection)},
			remove, details, addModelAction("")}, accountMenu()...)
	case "physical":
		return []action{open, show, expose,
			{key: "*", name: "pin", label: "pin", run: (*app).togglePin},
			details, combo,
			{key: "a", name: "new physical model", label: "new", run: do((*app).addHere)},
			edit, remove, routes, reconcile}
	case "combos":
		return []action{open, expose,
			{key: "a", name: "new combo", label: "new combo", run: do((*app).addHere)},
			edit, remove, routes, combo, details, reconcile}
	case "discovered":
		return []action{open,
			{key: "c", name: "physical model from marked routes", label: "physical model of marked", run: do((*app).composeMarked)},
			{key: "a", name: "new custom model ID", label: "add a model ID", run: do((*app).addHere)},
			edit, details, reconcile}
	case "usage":
		return []action{open, {key: "v", name: "full record", label: "full record", run: do((*app).openUsageRecord)}}
	case "transform-bindings":
		return []action{open, edit, remove}
	case "transform-catalog":
		return []action{open, {key: "a", name: "new binding", label: "bind", run: do((*app).addHere)}}
	}
	return []action{open}
}

func addModelAction(key string) action {
	return action{key: key, name: "new custom model ID", label: "add a model ID", draft: true, run: onAccount((*app).addModelID)}
}

// accountMenu is what an account offers beyond its usual keys.
func accountMenu() []action {
	return []action{
		{name: "try a model", label: "send one token through this account", draft: true, run: do((*app).probeModel)},
		{name: "try an operation", label: "call an operation other than chat", draft: true, run: do((*app).probeOperation)},
		{name: "network profile", label: "proxy and shared quota", draft: true, run: onAccount((*app).openNetworkPickerFor)},
		{key: "O", name: "cancel sign-in", label: "cancel sign-in", draft: true, run: onAccount((*app).cancelSetupForAccount)},
	}
}

func (m *app) workspaceActions(w *mainWorkspace) []action {
	details := action{key: "v", name: "details", label: "details", run: do((*app).showRowDetails)}
	open := action{key: "enter", name: "open", label: "open", run: (*app).openRow}
	edit := action{key: "e", name: "edit", label: "edit the row", draft: true, run: (*app).editWorkspaceEntry}
	settings := action{key: "E", name: "settings", label: "settings", run: (*app).editWorkspaceOwner}
	if w.physical != nil || w.combo != nil {
		return m.modelActions(w, open, edit, settings, details)
	}
	signIn := action{key: "D", name: "sign in", label: "sign in", draft: true, run: (*app).startWorkspaceSetup}
	test := action{key: "t", name: "test", label: "test", draft: true, run: onAccount((*app).testConnection)}
	toggle := action{key: "b", name: "enable or disable", label: "on / off", draft: true, run: onAccount((*app).toggleConnection)}
	switch owner := w.owner.payload.(type) {
	case connection:
		return append([]action{signIn,
			{key: "i", name: "import models", label: "import models", draft: true, run: onAccount((*app).previewConnectionModels)},
			test, addModelAction("a"),
			{key: "c", name: "physical model from marked routes", label: "physical model of marked", draft: true, run: do((*app).groupWorkspaceRoutes)},
			toggle, settings, open, details}, accountMenu()...)
	case providerNode:
		open.label = "open account"
		return append([]action{open,
			{key: "a", name: "new account", label: "add account", draft: true, run: (*app).createWorkspaceConnection},
			signIn, test, edit, toggle,
			{key: "d", name: "delete", label: "delete account", draft: true, run: (*app).confirmDelete},
			settings, details}, accountMenu()...)
	case discoveredRoute:
		return []action{open,
			{key: "t", name: "test with one token", label: "test", draft: true, run: do((*app).probeModel)},
			{key: "c", name: "physical model from this route", label: "physical model", draft: true, run: do((*app).groupWorkspaceRoutes)},
			edit, details}
	case usageRecord:
		return []action{{key: "v", name: "full record", label: "full record", run: do((*app).openUsageRecord)}}
	case extensions.Descriptor:
		return []action{{key: "a", name: "new binding", label: "bind", run: do(func(m *app) {
			m.openForm(newTransformBindingForm(owner, m.raw[sectionExtensionCatalog], nil))
		})}}
	case control.TransformBinding:
		return []action{edit, {key: "d", name: "delete", label: "delete", run: (*app).confirmDelete}}
	}
	return nil
}

// modelActions edit the draft of a Physical model or a Combo. Nothing reaches
// the daemon before Ctrl+S.
func (m *app) modelActions(w *mainWorkspace, open, edit, settings, details action) []action {
	var result []action
	if w.dirty || w.splitDraft != nil {
		result = append(result, action{key: "ctrl+s", name: "save", label: "save", run: (*app).saveWorkspace})
	}
	add := action{key: "a", name: "add source", label: "add source", draft: true, run: (*app).searchWorkspaceCandidates}
	if w.combo != nil {
		add.name, add.label = "add member", "add member"
	}
	result = append(result, add)
	if w.column == 0 {
		result = append(result,
			action{key: "d", name: "remove", label: "remove", draft: true, run: do((*app).removeWorkspaceMembers)},
			action{key: "ctrl+j", name: "move down", label: "move down", draft: true, run: do(func(m *app) { m.moveWorkspaceMember(true) })},
			action{key: "ctrl+k", name: "move up", label: "move up", draft: true, run: do(func(m *app) { m.moveWorkspaceMember(false) })})
		if w.physical != nil {
			result = append(result, action{key: "f", name: "fidelity", label: "fidelity", draft: true, run: do((*app).cycleWorkspaceFidelity)})
		} else if comboUsesWeights(*w.combo) {
			result = append(result,
				action{key: "+", name: "more weight", label: "more weight", draft: true, run: do(func(m *app) { m.weightWorkspaceMember(true) })},
				action{key: "-", name: "less weight", label: "less weight", draft: true, run: do(func(m *app) { m.weightWorkspaceMember(false) })})
		}
	} else if w.combo != nil {
		result = append(result, action{key: "A", name: "add all shown", label: "add all shown", draft: true, run: do((*app).addVisibleWorkspaceCandidates)})
	}
	result = append(result,
		action{key: "p", name: "expose or hide", label: "expose / hide", draft: true, run: do((*app).stageExposure)},
		settings,
		action{key: "x", name: "routes", label: "routes", run: (*app).explainWorkspaceRoutes},
		action{key: "t", name: "test", label: "test a request", run: (*app).openWorkspacePreflight},
		action{key: "s", name: "show models by", label: "task and cost", run: do((*app).openModelChoice)},
		open, details, edit)
	if w.physical != nil {
		result = append(result,
			action{key: "C", name: "matching or all candidates", label: "matches / all", run: do(func(m *app) {
				w.showAllCandidates = !w.showAllCandidates
				m.buildWorkspace(w)
			})},
			action{name: "split", label: "move the marked sources to a new model", run: (*app).beginPhysicalSplit})
	}
	return result
}

func (m *app) runAction(item action) tea.Cmd {
	if w := m.workspace; item.draft && m.focus == focusMain && w != nil && (w.busy || w.conflict || w.unavailable) {
		w.err = "workspace is saving, changed or unavailable; reload/discard before editing"
		return nil
	}
	return item.run(m)
}

// runKey runs the action of a key, if it has one here.
func (m *app) runKey(name string) (tea.Cmd, bool) {
	if name == "=" {
		name = "+" // the same key without Shift
	}
	available := m.actions()
	index := slices.IndexFunc(available, func(item action) bool { return item.key != "" && item.key == name })
	if index < 0 {
		return nil, false
	}
	return m.runAction(available[index]), true
}

// unknownKey explains a key that does nothing here instead of ignoring it.
func (m *app) unknownKey(name string) {
	if meaning := keyMeanings[name]; meaning != "" {
		m.status = name + " (" + meaning + ") does not apply here · : lists what you can do"
	}
}

// listKey reports the keys a list handles itself. Its other default keys would
// turn pages on someone who pressed an action that is missing here.
func listKey(name string) bool {
	return slices.Contains([]string{"j", "k", "up", "down", "home", "end", "g", "G", "/", "esc", "pgup", "pgdown"}, name)
}

// account is the account an action is about: the opened one or the selected row.
func (m *app) account() (connection, bool) {
	if m.focus == focusMain {
		return m.workspace.account()
	}
	if row := m.dashboardEntry(); row != nil {
		account, ok := row.payload.(connection)
		return account, ok
	}
	return connection{}, false
}

func onAccount(run func(*app, connection) tea.Cmd) func(*app) tea.Cmd {
	return func(m *app) tea.Cmd {
		account, ok := m.account()
		if !ok {
			m.status = "select an account first"
			return nil
		}
		return run(m, account)
	}
}

// openForm shows a form over the current view. nil means it cannot be edited.
func (m *app) openForm(form *formState) {
	if form == nil {
		m.status = "nothing to edit here"
		return
	}
	m.form, m.mode = form, modeForm
	m.resize()
}

func (m *app) readAgain() tea.Cmd {
	if m.focus == focusMain {
		return m.refreshWorkspace()
	}
	return m.refreshPane(m.activePanel)
}

// quit asks first when a draft would be lost.
func (m *app) quit() tea.Cmd {
	if m.focus == focusMain {
		for current := m.workspace; current != nil; current = current.parent {
			if current.busy {
				m.workspace.err = "a save is still pending; wait before quitting"
				return nil
			}
			if current.dirty || current.splitDraft != nil {
				if m.workspace != current { // ask where the draft is
					m.fenceWorkspaceInput()
					m.workspace = current
					m.resize()
				}
				current.leaving, current.quitAfterLeave = true, true
				return nil
			}
		}
	}
	return tea.Quit
}

func (m *app) openRow() tea.Cmd {
	if m.focus == focusMain {
		m.drill()
		return nil
	}
	if selected := m.selectedEntry(); selected != nil {
		if node, ok := selected.payload.(providerNode); ok {
			m.enterProvider(node)
			return nil
		}
	}
	m.focusWorkspace()
	return nil
}

func (m *app) reconcile() tea.Cmd {
	if m.loading {
		m.status = "still loading · try again in a moment"
		return nil
	}
	m.loading = true
	m.status = "Reconciling catalog into private Physical models…"
	return invoke(m, control.PhysicalModelsReconcile, control.None{})
}

func (m *app) explainRow() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil || !selected.exposed || selected.publicName == "" {
		m.status = "only an exposed model has routes to explain · p exposes it"
		return nil
	}
	m.status = "loading effective route order…"
	m.pendingPreviewKey = selected.key
	return invoke(m, control.RoutesExplain, control.ExplainInput{Model: selected.publicName})
}

// addHere creates what the open list holds.
func (m *app) addHere() {
	selected := m.selectedEntry()
	switch m.active().definition.view {
	case "providers":
		m.openForm(newResourceForm(int(sectionProviders), nil, ""))
	case "connections":
		m.addConnectionHere()
	case "physical":
		m.openForm(newPhysicalModelForm(nil))
	case "combos":
		m.openForm(newComboModelForm(nil))
	case "discovered":
		if selected != nil {
			if route, ok := selected.payload.(discoveredRoute); ok && route.ProviderNodeID != "" {
				m.openForm(newCustomModelForm(route.ProviderNodeID, nil, nil))
				return
			}
		}
		m.status = "select a route of the provider that serves the model"
	case "transform-catalog":
		if selected != nil {
			if descriptor, ok := selected.payload.(extensions.Descriptor); ok {
				m.openForm(newTransformBindingForm(descriptor, m.raw[sectionExtensionCatalog], nil))
				return
			}
		}
		m.status = "select a transform first"
	}
}

// composeMarked turns the marked rows into a model: routes into a Physical
// model, models into a Combo.
func (m *app) composeMarked() {
	if m.active().definition.view == "discovered" {
		m.openForm(m.physicalGroupingForm(m.selectedDiscoveredRoutes(), m.selectedRouteRefs()))
		return
	}
	form := newComboModelForm(m.selectedTypedModelRefs())
	form.title = "Create combo from selected models"
	m.openForm(form)
}

func (m *app) editRow() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil {
		m.status = "select a row first"
		return nil
	}
	return m.openEntryForm(*selected)
}

func (m *app) openUsageRecord() {
	selected := m.selectedEntry()
	if selected == nil {
		m.status = "select a request first"
		return
	}
	value, ok := selected.payload.(usageRecord)
	if !ok || value.ID <= 0 {
		m.status = "this request has no stored record"
		return
	}
	m.previewExtra, m.previewTitle, m.previewKey = "", "", ""
	m.usageDetailPreview = nil
	m.usageDetailEpoch++
	m.openForm(newUsageDetailForm(value.ID))
}

func (m *app) addModelID(account connection) tea.Cmd {
	m.openForm(newCustomModelForm(account.ProviderNodeID, []string{account.ID}, nil))
	return nil
}

// toggleConnection turns an account on or off at once; it is no model draft.
func (m *app) toggleConnection(account connection) tea.Cmd {
	params := map[string]any{"id": account.ID, "enabled": !account.Enabled}
	if m.focus == focusMain {
		return m.beginWorkspaceMutation(m.workspace, control.ConnectionsUpdate.Name(), params)
	}
	m.loading = true
	m.status = "updating " + account.Name + "…"
	return m.invoke(control.ConnectionsUpdate.Name(), params)
}

func (m *app) probeModel() {
	if m.focus == focusMain {
		m.probeWorkspaceRoute()
		return
	}
	if account, ok := m.account(); ok {
		m.openForm(newInferenceTestForm(account.ID))
		return
	}
	m.status = "select an account first"
}

func (m *app) probeOperation() {
	account, ok := m.account()
	if !ok {
		m.status = "select an account first"
		return
	}
	var definition *control.ProviderDefinition
	if node := slices.IndexFunc(m.providers, func(node providerNode) bool { return node.ID == account.ProviderNodeID }); node >= 0 {
		for index := range m.providerCatalog {
			if m.providerCatalog[index].ID == m.providers[node].DefinitionID && m.providerCatalog[index].ContractVersion == m.providers[node].DefinitionContractVersion {
				definition = &m.providerCatalog[index]
			}
		}
	}
	form := newOperationTestForm(account.ID, definition)
	if form == nil {
		m.status = "selected provider has no registered non-chat operation probe"
		return
	}
	m.openForm(form)
}

// stageExposure changes the draft; in a list p changes the model itself.
func (m *app) stageExposure() {
	w := m.workspace
	switch {
	case w.physical != nil:
		w.physical.Discoverable = !w.physical.Discoverable
	case w.combo != nil:
		w.combo.Discoverable = !w.combo.Discoverable
	}
	w.dirty = true
	m.status = "exposure changed in the draft · Ctrl+S saves · Esc discards"
}

func (m *app) showRowDetails() {
	row := m.workspace.selectedEntry()
	if row == nil {
		row = &m.workspace.owner
	}
	m.showDetails(*row)
}

// The command menu

func (m *app) openMenu() {
	m.mode, m.menuRow = modeCommand, 0
	m.command.Reset()
	m.command.Focus()
	m.resize()
}

// menuActions are the actions whose words contain everything that was typed.
// Names that start with it come first.
func (m *app) menuActions() []action {
	query := strings.ToLower(strings.TrimSpace(m.command.Value()))
	words := strings.Fields(query)
	var first, rest []action
	for _, item := range m.actions() {
		if item.key == ":" {
			continue
		}
		text := strings.ToLower(item.name + " " + item.label)
		switch {
		case slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }):
		case query != "" && strings.HasPrefix(item.name, query):
			first = append(first, item)
		default:
			rest = append(rest, item)
		}
	}
	return append(first, rest...)
}

func (m *app) updateMenuKey(msg tea.KeyPressMsg) tea.Cmd {
	available := m.menuActions()
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.mode = modeBrowse
		m.command.Blur()
	case "down", "ctrl+n", "tab":
		m.menuRow = min(m.menuRow+1, max(0, len(available)-1))
	case "up", "ctrl+p", "shift+tab":
		m.menuRow = max(0, m.menuRow-1)
	case "enter":
		if m.menuRow >= len(available) {
			return nil // nothing matches; keep what was typed
		}
		m.mode = modeBrowse
		m.command.Blur()
		owner, focus := m.workspace, m.focus
		cmd := m.runAction(available[m.menuRow])
		if focus == focusMain {
			return m.scopeWorkspaceCommand(cmd, owner)
		}
		return cmd
	default:
		var cmd tea.Cmd
		m.command, cmd = m.command.Update(msg)
		m.menuRow = 0
		return cmd
	}
	return nil
}

func (m *app) menuPopup() popup {
	available := m.menuActions()
	width := 0
	for _, item := range available {
		width = max(width, len(item.name))
	}
	rows := []string{m.command.View(), ""}
	for index, item := range available {
		label := ""
		if item.key == "" { // what has a key is known by it, the rest is explained
			label = item.label
		}
		text := padRight(item.key, 8) + padRight(item.name, width+2)
		if index == m.menuRow {
			rows = append(rows, selectedStyle.Render("› "+text+label))
		} else {
			rows = append(rows, "  "+text+muted.Render(label))
		}
	}
	if len(available) == 0 {
		rows = append(rows, muted.Render("  Nothing here matches. The menu lists what applies to the selected row."))
	}
	return popup{title: "What do you want to do?", rows: rows, focus: m.menuRow + 2, hints: "type to search · ↑/↓ choose · enter run · esc close", size: len(m.actions()) + 2}
}

// The help

var movementHelp = [][2]string{
	{"h / l", "previous / next block · columns of an open model"},
	{"1–4, 0", "go to a block · to the main view"},
	{"[ / ]", "previous / next tab"},
	{"j / k", "move in the list"},
	{"gg / G", "first / last row"},
	{", / .", "previous / next page"},
	{"J / K", "scroll the main view · also PgUp/PgDn, Ctrl+U/D and the wheel"},
	{"space", "mark a row · add or remove a candidate"},
	{"/", "search this list · n / N next and previous match"},
	{"esc", "back · a draft asks before it is lost"},
}

func (m *app) helpRows() []string {
	rows := []string{accentStyle.Render("Here")}
	for _, item := range m.actions() {
		if item.key != "" {
			rows = append(rows, "  "+boldStyle.Render(padRight(item.key, 10))+item.name)
		}
	}
	rows = append(rows, "", accentStyle.Render("Moving"))
	for _, line := range movementHelp {
		rows = append(rows, "  "+boldStyle.Render(padRight(line[0], 10))+line[1])
	}
	return append(rows, "", muted.Render("A key means the same everywhere. : also lists actions without a key."), muted.Render("Changes to an open model are a draft until Ctrl+S. GoBroom "+version))
}

// keyHints is the footer: the first actions that fit, then the way to the rest.
func (m *app) keyHints(width int) string {
	const rest = ": menu · ? keys"
	var hints []string
	switch w := m.workspace; {
	case m.focus == focusMain && w != nil && w.details:
		return "j/k scroll · esc back"
	case m.focus == focusMain && w != nil && w.focusedList().FilterState() == list.Filtering,
		m.focus == focusDashboard && m.active().list.FilterState() == list.Filtering:
		return "type to search · enter keep · esc cancel"
	case m.focus == focusMain:
		hints = append(hints, "esc back")
		if w != nil && (w.physical != nil || w.combo != nil) {
			if w.column == 1 {
				hints = append(hints, "space add/remove")
			}
			hints = append(hints, "h/l columns")
		}
	case m.insideProvider():
		hints = append(hints, "esc providers")
	}
	line := strings.Join(hints, " · ")
	for _, item := range m.actions() {
		if item.key == "" || item.key == ":" || item.key == "?" {
			continue
		}
		next := join(line, item.key+" "+item.label)
		if len([]rune(next))+len([]rune(rest))+3 > width {
			break
		}
		line = next
	}
	return join(line, rest)
}
