package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

type sectionID int

const (
	sectionStatus sectionID = iota
	sectionProviders
	sectionConnections
	sectionModels
	sectionHealth
	sectionQuota
	sectionUsage
	sectionLogs
	sectionDiscovered
	sectionPhysical
	sectionComboModels
	sectionStrategies
	sectionProviderCatalog
	sectionTransformBindings
	sectionExtensionCatalog
	sectionStandings
)

type section struct {
	id     sectionID
	label  string
	method string
	topic  control.Topic // the event that makes it old; empty for fixed catalogs
}

var sections = []section{
	{id: sectionStatus, label: "Status", method: "status", topic: control.TopicStatus},
	{id: sectionProviders, label: "Providers", method: control.ProvidersList.Name(), topic: control.TopicProviders},
	{id: sectionConnections, label: "Connections", method: control.ConnectionsList.Name(), topic: control.TopicProviders},
	{id: sectionModels, label: "Model sources", method: control.ModelsList.Name(), topic: control.TopicModels},
	{id: sectionHealth, label: "Health", method: control.HealthList.Name(), topic: control.TopicHealth},
	{id: sectionQuota, label: "Quota", method: control.QuotaList.Name(), topic: control.TopicQuota},
	{id: sectionUsage, label: "Usage", method: control.UsageList.Name(), topic: control.TopicUsage},
	{id: sectionLogs, label: "Logs", method: control.LogsList.Name(), topic: control.TopicLogs},
	{id: sectionDiscovered, label: "Discovered", method: control.DiscoveredModelsList.Name(), topic: control.TopicModels},
	{id: sectionPhysical, label: "Physical", method: control.PhysicalModelsList.Name(), topic: control.TopicPhysical},
	{id: sectionComboModels, label: "Combos", method: control.ComboModelsList.Name(), topic: control.TopicCombos},
	{id: sectionStrategies, label: "Strategies", method: control.StrategiesList.Name()},
	{id: sectionProviderCatalog, label: "Provider definition catalog", method: control.ProvidersCatalog.Name()},
	{id: sectionTransformBindings, label: "Transform bindings", method: control.TransformBindingsList.Name(), topic: control.TopicTransforms},
	{id: sectionExtensionCatalog, label: "Extension catalog", method: control.ExtensionsCatalog.Name()},
	{id: sectionStandings, label: "Model ranking", method: control.PhysicalModelsStandings.Name(), topic: control.TopicStandings},
}

type dashboardPaneID int

const (
	dashboardConnections dashboardPaneID = iota
	dashboardModels
	dashboardRequests
	dashboardSystem
)

type dashboardPaneDef struct {
	id      dashboardPaneID
	key     string
	label   string
	sources []sectionID
	view    string
	nested  bool // entered from a row of the block, never through [ and ]
}

type dashboardBlockDef struct {
	key, label string
	tabs       []dashboardPaneDef
}

// Blocks group related management tabs. Each flattened tab owns its own list
// model so filtering, cursor position and selection survive tab changes.
const (
	physicalTab = iota
	comboTab
	discoveredTab
)

var dashboardPanes = []dashboardBlockDef{
	{key: "1", label: "Providers", tabs: []dashboardPaneDef{
		{id: dashboardConnections, key: "providers", label: "Providers", sources: []sectionID{sectionProviders}, view: "providers"},
		{id: dashboardConnections, key: "connections", label: "Connections", sources: []sectionID{sectionProviders, sectionConnections}, view: "connections", nested: true},
	}},
	{key: "2", label: "Models", tabs: []dashboardPaneDef{
		{id: dashboardModels, key: "physical", label: "Physical", sources: []sectionID{sectionPhysical, sectionDiscovered, sectionComboModels, sectionConnections}, view: "physical"},
		{id: dashboardModels, key: "combos", label: "Combos", sources: []sectionID{sectionPhysical, sectionDiscovered, sectionComboModels, sectionConnections}, view: "combos"},
		{id: dashboardModels, key: "discovered", label: "Discovered", sources: []sectionID{sectionDiscovered}, view: "discovered"},
	}},
	{key: "3", label: "Requests", tabs: []dashboardPaneDef{
		{id: dashboardRequests, key: "usage", label: "Requests", sources: []sectionID{sectionUsage}, view: "usage"},
		{id: dashboardRequests, key: "logs", label: "Logs", sources: []sectionID{sectionLogs}, view: "logs"},
	}},
	{key: "4", label: "System", tabs: []dashboardPaneDef{
		{id: dashboardSystem, key: "health", label: "Health", sources: []sectionID{sectionHealth}, view: "health"},
		{id: dashboardSystem, key: "quota", label: "Quota", sources: []sectionID{sectionQuota}, view: "quota"},
		{id: dashboardSystem, key: "status", label: "Daemon", sources: []sectionID{sectionStatus}, view: "status"},
		{id: dashboardSystem, key: "bindings", label: "Transforms", sources: []sectionID{sectionTransformBindings}, view: "transform-bindings"},
		{id: dashboardSystem, key: "catalog", label: "Catalog", sources: []sectionID{sectionExtensionCatalog}, view: "transform-catalog"},
	}},
}

type appMode uint8

const (
	modeBrowse appMode = iota
	modeForm
	modeCommand
	modeConfirm
	modeHelp
	modeSourcePicker
	modeStrategyPicker
	modeModelImport
	modeNetworkPicker
	modeModelChoice
)

type focusPane uint8

const (
	focusDashboard focusPane = iota
	focusMain
)

type dashboardPanel struct {
	definition dashboardPaneDef
	list       list.Model
	items      []entry
	selected   map[string]bool
	loading    bool
	err        string
}

type fetchMsg struct {
	section sectionID
	result  json.RawMessage
	err     error
}

type actionMsg struct {
	method      string
	result      json.RawMessage
	err         error
	usageDetail usageDetailRequest
}

type authActivationResult = control.CredentialActivationView

func authActivationCompletion(flow, connectionID string, activation *authActivationResult) (message string, poll bool, retryHint string) {
	ready := flow + " completed · connection credential saved"
	if activation == nil {
		return flow + " completed · activation status unavailable", false, "Inspect with gobroom connections activation-get --connection-id " + connectionID
	}
	switch activation.Status {
	case "pending":
		if activation.CredentialCommitted {
			return flow + " completed · credential committed; activation pending", true, ""
		}
		return flow + " completed · credential commit status unavailable; activation pending", true, ""
	case "exhausted":
		command := "gobroom connections activation-retry --connection-id " + connectionID
		if activation.CredentialCommitted {
			return flow + " completed · credential committed; activation exhausted", false, "Retry activation with: " + command
		}
		return flow + " completed · activation exhausted", false, "Retry activation with: " + command
	case "active":
		if !activation.CredentialCommitted {
			return flow + " completed · credential commit status unavailable", true, ""
		}
		if !activation.Progress.ServingPublished {
			return flow + " completed · credential committed; waiting for serving publication", true, ""
		}
		return ready, false, ""
	}
	if !activation.CredentialCommitted {
		return flow + " completed · credential commit status unavailable", false, ""
	}
	return flow + " completed · activation " + activation.Status, false, ""
}

type setupPollTick struct {
	sessionID     string
	epoch, pollID uint64
}

type app struct {
	ipcPath string
	width   int
	height  int

	panels                []dashboardPanel
	activePanel           int
	activeTabs            []int
	screenMode            int
	sized                 frameLayout // the layout the panes were last sized for
	focus                 focusPane
	workspace             *mainWorkspace
	mode                  appMode
	dashboard             viewport.Model
	detail                viewport.Model
	picker                list.Model
	strategyPicker        list.Model
	importPicker          list.Model
	pendingStrategyPicker bool
	form                  *formState
	command               textinput.Model
	menuRow               int // the row under the cursor of the command menu
	helpTop               int
	refusedForms          []*formState // submitted forms the daemon did not accept

	standings           standings
	started, live       bool // whether the first load ran and the event stream is open
	fetching            map[sectionID]time.Time
	stale               map[sectionID]bool // changed since it was last read
	choosing            choosing           // the popup over the Physical list
	choiceFile          string             // where the choice is kept; empty keeps nothing
	built               builtWorkspace
	providers           []providerNode
	providerCatalog     []control.ProviderDefinition
	openProvider        providerNode // set while its connections fill the Providers block
	strategyCatalog     []control.StrategyDefinition
	importPreview       control.ModelsPreview
	importSelected      map[string]bool
	importExisting      map[string]bool
	importAssigned      map[string]bool
	importBaselineKnown bool
	raw                 map[sectionID]json.RawMessage
	pickerSelected      map[string]bool
	sourceItems         []entry
	pickerTarget        string

	status               string
	previewExtra         string
	previewTitle         string
	previewKey           string
	pendingPreviewKey    string
	usageDetailEpoch     uint64
	usageDetailPreview   *usageDetailRequest
	lastError            string
	loading              bool
	confirmTitle         string
	confirmMethod        string
	confirmParams        map[string]any
	confirmAction        string
	setupChanged         bool // the daemon reported progress that was not read yet
	setupSessionID       string
	setupEpoch           uint64
	setupView            control.AuthorizationSetupView
	setupSubmitting      bool
	setupCancelPending   bool
	setupStartPending    bool
	setupStartCancel     context.CancelFunc
	setupActionIndex     int
	setupInputNonce      uint64
	setupFormPending     bool
	pendingSetupInput    bool
	setupInputPane       int
	setupAutoOpen        bool
	setupAutoOpenRevoked bool
	setupConnectionID    string
	setupNeedsRefresh    bool
	setupPollID          uint64
	network              *networkPickerState
	networkEpoch         uint64
	networkAssignments   map[string]string
}

func newApp(ipcPath string) *app {
	var panels []dashboardPanel
	for _, block := range dashboardPanes {
		for _, definition := range block.tabs {
			selected := map[string]bool{}
			rows := list.New([]list.Item{}, itemDelegate{}, 40, 2)
			rows.Filter = contextFilter
			rows.SetShowTitle(false)
			rows.SetShowFilter(false)
			rows.SetShowStatusBar(false)
			rows.SetShowPagination(false)
			rows.SetShowHelp(false)
			rows.DisableQuitKeybindings()
			rows.InfiniteScrolling = false
			rows.Styles = list.DefaultStyles(true)
			rows.Styles.NoItems = muted
			panels = append(panels, dashboardPanel{definition: definition, list: rows, loading: len(definition.sources) > 0, selected: selected})
		}
	}
	pickerSelected := map[string]bool{}
	importSelected := map[string]bool{}
	importExisting := map[string]bool{}
	importAssigned := map[string]bool{}
	picker := list.New([]list.Item{}, itemDelegate{selected: pickerSelected, checks: true}, 60, 12)
	strategyPicker := list.New([]list.Item{}, itemDelegate{}, 60, 12)
	importPicker := list.New([]list.Item{}, itemDelegate{selected: importSelected, checks: true}, 60, 12)
	picker.Filter = contextFilter
	strategyPicker.Filter = contextFilter
	importPicker.Filter = contextFilter
	picker.SetShowTitle(false)
	strategyPicker.SetShowTitle(false)
	importPicker.SetShowTitle(false)
	picker.SetShowFilter(true)
	strategyPicker.SetShowFilter(true)
	importPicker.SetShowFilter(true)
	picker.SetShowStatusBar(false)
	strategyPicker.SetShowStatusBar(false)
	importPicker.SetShowStatusBar(false)
	picker.SetShowPagination(false)
	strategyPicker.SetShowPagination(false)
	importPicker.SetShowPagination(false)
	picker.SetShowHelp(false)
	strategyPicker.SetShowHelp(false)
	importPicker.SetShowHelp(false)
	picker.DisableQuitKeybindings()
	strategyPicker.DisableQuitKeybindings()
	importPicker.DisableQuitKeybindings()
	picker.Styles = list.DefaultStyles(true)
	strategyPicker.Styles = list.DefaultStyles(true)
	importPicker.Styles = list.DefaultStyles(true)
	command := textinput.New()
	command.Prompt = ":"
	command.CharLimit = 160
	command.Blur()
	activeTabs := make([]int, len(dashboardPanes))
	model := &app{
		ipcPath:        ipcPath,
		panels:         panels,
		activePanel:    int(dashboardConnections),
		activeTabs:     activeTabs,
		focus:          focusDashboard,
		dashboard:      viewport.New(),
		detail:         viewport.New(),
		picker:         picker,
		strategyPicker: strategyPicker,
		importPicker:   importPicker,
		command:        command,
		raw:            map[sectionID]json.RawMessage{},
		fetching:       map[sectionID]time.Time{},
		stale:          map[sectionID]bool{},
		pickerSelected: pickerSelected,
		importSelected: importSelected,
		importExisting: importExisting,
		importAssigned: importAssigned,
		status:         "connecting to daemon…",
		loading:        true,
	}
	return model
}

// contextFilter matches what was typed literally, names before other text.
// Fuzzy matching applies to names only, and only when nothing matches
// literally: over a whole inspector text almost any few letters match. A query
// with a slash is a route selector and is never fuzzy.
func contextFilter(term string, targets []string) []list.Rank {
	query := strings.ToLower(strings.TrimSpace(term))
	words := strings.Fields(query)
	containsAll := func(text string) bool {
		return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
	}
	const tiers = 4 // full name, name prefix, inside the name, other text
	var ranked [tiers][]list.Rank
	names := make([]string, len(targets))
	for index, target := range targets {
		text := strings.ToLower(target)
		name, _, _ := strings.Cut(text, "\n")
		names[index] = name
		tier := 0
		switch {
		case name == query || strings.HasPrefix(name, query+" "):
		case strings.HasPrefix(name, query):
			tier = 1
		case containsAll(name):
			tier = 2
		case containsAll(text):
			tier = 3
		default:
			continue
		}
		ranked[tier] = append(ranked[tier], list.Rank{Index: index})
	}
	result := slices.Concat(ranked[:]...)
	if len(result) == 0 && !strings.Contains(query, "/") {
		return list.DefaultFilter(query, names)
	}
	return result
}

// Init subscribes first: the first event names everything, so nothing that
// changes during the first read is missed.
func (m *app) Init() tea.Cmd { return m.listen(nil) }

func (m *app) fetch(id sectionID) tea.Cmd {
	if !m.claimFetch(id) {
		return nil
	}
	item := sections[id]
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		result, err := control.Fetch(ctx, m.ipcPath, control.Request{ID: "gobroom", Method: item.method})
		return fetchMsg{section: id, result: result, err: err}
	}
}

// invoke runs a method whose input is known here. Forms, which choose the method
// at run time, use app.invoke.
func invoke[P, R any](m *app, method control.Method[P, R], input P) tea.Cmd {
	params, err := control.EncodeParams(input)
	if err != nil {
		return func() tea.Msg { return actionMsg{method: method.Name(), err: err} }
	}
	return m.invoke(method.Name(), params)
}

func (m *app) invoke(method string, params map[string]any) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if method == control.ConnectionsTestOperation.Name() {
			request, files := operationProbeInput(params)
			response, err := control.CallOperationProbe(ctx, m.ipcPath, request, files)
			if err != nil {
				return actionMsg{method: method, err: err}
			}
			result, err := json.Marshal(response.Result)
			return actionMsg{method: method, result: result, err: err}
		}
		response, err := control.Do(ctx, m.ipcPath, control.Request{ID: "gobroom", Method: method, Params: params})
		if err != nil {
			return actionMsg{method: method, err: err}
		}
		result, err := json.Marshal(response.Result)
		return actionMsg{method: method, result: result, err: err}
	}
}

func operationProbeInput(params map[string]any) (control.OperationProbeInput, []control.ProbeFileSpec) {
	request := control.OperationProbeInput{}
	request.ConnectionID, _ = params["connectionId"].(string)
	request.OperationID, _ = params["operationId"].(string)
	request.ModelID, _ = params["modelId"].(string)
	request.Payload, _ = params["payload"].(json.RawMessage)
	files, _ := params["artifactFiles"].([]control.ProbeFileSpec)
	return request, files
}

func (m *app) rebuildStrategyPicker() {
	items := make([]list.Item, 0, len(m.strategyCatalog))
	for _, definition := range m.strategyCatalog {
		items = append(items, strategyEntry(definition))
	}
	_ = setSearchItems(&m.strategyPicker, items)
}

func strategyEntry(definition control.StrategyDefinition) entry {
	lines := []string{definition.Label, definition.Description}
	searchable := []string{definition.Label, definition.ID, definition.Ref.Key()}
	if len(definition.Options) == 0 {
		lines = append(lines, "Options: none")
	} else {
		lines = append(lines, "Options:")
		for _, option := range definition.Options {
			lines = append(lines, fmt.Sprintf("  %s (%s), default=%v, min=%d, max=%d — %s", option.Key, option.Type, option.Default, option.Minimum, option.Maximum, option.Description))
			searchable = append(searchable, option.Key, option.Label)
		}
	}
	return entry{key: definition.Ref.Key(), title: definition.Label, summary: definition.Ref.Key(), detail: strings.Join(lines, "\n"), filterValue: strings.Join(searchable, " "), payload: definition}
}

func (m *app) openStrategyPicker() tea.Cmd {
	if len(m.strategyCatalog) == 0 {
		m.status = "loading strategy catalog…"
		m.pendingStrategyPicker = true
		return m.fetch(sectionStrategies)
	}
	m.strategyPicker.GoToStart()
	if m.form != nil && m.form.active >= 0 && m.form.active < len(m.form.fields) {
		current := ""
		if ref, ok := m.form.extra["strategyRef"].(extensions.Ref); ok {
			current = ref.Key()
		}
		for index, raw := range m.strategyPicker.VisibleItems() {
			definition, ok := raw.(entry)
			if ok && definition.key == current {
				m.strategyPicker.Select(index)
				break
			}
		}
	}
	m.mode = modeStrategyPicker
	m.resize()
	return nil
}

func (m *app) updateStrategyPickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyText := msg.String()
	if m.strategyPicker.FilterState() == list.Filtering {
		updated, cmd := updateSearchList(m.strategyPicker, msg)
		m.strategyPicker = updated
		return m, cmd
	}
	switch keyText {
	case "esc", "q":
		m.mode = modeForm
		m.resize()
		return m, nil
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		selected, ok := m.strategyPicker.SelectedItem().(entry)
		if !ok || m.form == nil {
			return m, nil
		}
		definition := selected.payload.(control.StrategyDefinition)
		strategyField, optionsField := -1, -1
		for index, field := range m.form.fields {
			if field.key == "strategy" || field.key == "policy" {
				strategyField = index
				if field.key == "strategy" {
					optionsField = formFieldIndex(m.form, "strategyOptions")
				} else {
					optionsField = formFieldIndex(m.form, "policyOptions")
				}
				break
			}
		}
		if strategyField < 0 {
			return m, nil
		}
		previousRef, _ := m.form.extra["strategyRef"].(extensions.Ref)
		m.form.extra["strategyRef"] = definition.Ref
		m.form.inputs[strategyField].SetValue(definition.ID)
		if previousRef != definition.Ref && optionsField >= 0 {
			options := make(map[string]any)
			for _, option := range definition.Options {
				if option.Default != nil {
					options[option.Key] = option.Default
				}
			}
			data, err := json.Marshal(options)
			if err != nil {
				m.status = "encode strategy defaults: " + err.Error()
				return m, nil
			}
			m.form.inputs[optionsField].SetValue(string(data))
		}
		m.form.focus(strategyField)
		m.mode = modeForm
		m.status = "selected strategy: " + definition.ID
		m.resize()
		return m, nil
	}
	updated, cmd := updateSearchList(m.strategyPicker, msg)
	m.strategyPicker = updated
	return m, cmd
}

func formFieldIndex(form *formState, key string) int {
	for index, field := range form.fields {
		if field.key == key {
			return index
		}
	}
	return -1
}

func (m *app) updateModelImportKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyText := msg.String()
	if m.importPicker.FilterState() == list.Filtering {
		updated, cmd := updateSearchList(m.importPicker, msg)
		m.importPicker = updated
		return m, cmd
	}
	if msg.Key().Code == tea.KeySpace {
		if item, ok := m.importPicker.SelectedItem().(entry); ok {
			m.importSelected[item.key] = !m.importSelected[item.key]
		}
		return m, nil
	}
	switch keyText {
	case "esc", "q":
		m.mode = modeBrowse
		m.status = "model import cancelled; catalog unchanged"
		m.resize()
		return m, nil
	case "ctrl+c":
		return m, tea.Quit
	case "A":
		// Marks every shown row, or clears them when all are marked already.
		shown := m.importPicker.VisibleItems()
		all := !slices.ContainsFunc(shown, func(raw list.Item) bool { return !m.importSelected[raw.(entry).key] })
		for _, raw := range shown {
			if all {
				delete(m.importSelected, raw.(entry).key)
			} else {
				m.importSelected[raw.(entry).key] = true
			}
		}
		return m, nil
	case "enter":
		selected := make([]string, 0, len(m.importSelected))
		for _, model := range m.importPreview.Models {
			if m.importSelected[model.ID] {
				selected = append(selected, model.ID)
			}
		}
		m.mode, m.loading = modeBrowse, true
		if m.importPreview.Evidence == control.ModelCatalogProviderRegistry {
			m.status = fmt.Sprintf("syncing %d explicit model assignments to %s…", len(selected), m.importPreview.ConnectionID)
		} else if len(selected) == 0 {
			m.status = "applying account availability without importing route IDs…"
		} else {
			m.status = fmt.Sprintf("importing %d selected model IDs with %s…", len(selected), m.importPreview.ConnectionID)
		}
		m.resize()
		return m, m.scopeWorkspaceCommand(invoke(m, control.ProvidersRefreshModels, control.RefreshModelsInput{NodeID: m.importPreview.ProviderNodeID, ConnectionID: m.importPreview.ConnectionID, ModelIDs: selected, Reconcile: true}), m.workspace)
	}
	updated, cmd := updateSearchList(m.importPicker, msg)
	m.importPicker = updated
	return m, cmd
}

// applyFetch stores an answer and redraws what shows it. Answers that arrive by
// themselves keep the status line and, on failure, the rows already shown.
func (m *app) applyFetch(message fetchMsg) (tea.Model, tea.Cmd) {
	if message.section == sectionExtensionCatalog && m.pendingSetupInput {
		m.pendingSetupInput = false
		if message.err != nil {
			m.status = "setup schema catalog is unavailable; D retries"
			return m, nil
		}
		m.raw[message.section] = message.result
		if m.mode == modeBrowse && m.activeContextIndex() == m.setupInputPane && m.setupAutoOpen {
			return m, m.openSetupInput()
		}
	}
	if message.section == sectionProviderCatalog {
		if message.err != nil {
			m.status = "provider setup metadata unavailable: " + message.err.Error()
			return m, nil
		}
		if err := json.Unmarshal(message.result, &m.providerCatalog); err != nil {
			m.status = "decode provider setup metadata: " + err.Error()
		}
		return m, nil
	}
	if message.section == sectionStrategies {
		if message.err != nil {
			m.pendingStrategyPicker = false
			m.status = "strategy catalog unavailable: " + message.err.Error()
			return m, nil
		}
		if err := json.Unmarshal(message.result, &m.strategyCatalog); err != nil {
			m.pendingStrategyPicker = false
			m.status = "decode strategy catalog: " + err.Error()
			return m, nil
		}
		m.rebuildStrategyPicker()
		if m.pendingStrategyPicker {
			m.pendingStrategyPicker = false
			if m.form == nil || m.mode != modeForm {
				return m, nil
			}
			m.mode = modeStrategyPicker
			m.resize()
		}
		return m, nil
	}
	if message.section == sectionStandings {
		// The ranking only orders a list, so the list never waits for it.
		if message.err == nil {
			message.err = m.standings.load(message.result)
		}
		if message.err != nil {
			m.status = "model ranking unavailable: " + message.err.Error()
			return m, nil
		}
		return m, m.applyStandings()
	}
	indices := m.panelsForResource(message.section)
	asked := slices.ContainsFunc(indices, func(index int) bool { return m.panels[index].loading })
	if message.err != nil && !asked && len(m.raw[message.section]) > 0 {
		m.status = "could not update " + strings.ToLower(sections[message.section].label) + " · " + message.err.Error()
		return m, nil
	}
	if message.err != nil {
		for _, index := range indices {
			m.panels[index].loading = false
			m.panels[index].err = message.err.Error()
		}
		m.updateLoading()
		if containsIndex(indices, m.activeContextIndex()) {
			m.lastError = message.err.Error()
			m.status = "request failed: " + sections[message.section].label
			m.syncDetail()
		}
		return m, nil
	}
	m.raw[message.section] = message.result
	if message.section == sectionProviders {
		var values []providerNode
		if err := json.Unmarshal(message.result, &values); err == nil {
			m.providers = values
		}
	}
	if (message.section == sectionModels || message.section == sectionProviders) && len(m.raw[sectionProviders]) > 0 && len(m.raw[sectionModels]) > 0 {
		m.buildPickerSources()
	}
	var cmds []tea.Cmd
	for index := range m.panels {
		// Most panes print provider names, so new names redraw them all.
		if m.panelReady(index) && (message.section == sectionProviders || containsIndex(indices, index)) {
			cmds = append(cmds, m.rebuildDashboardPane(index))
		}
	}
	m.updateLoading()
	// Child dependencies belong to the main owner, not the sidebar tab.
	// E.g. Provider -> connections must update on sectionConnections too.
	if m.workspace != nil {
		m.syncWorkspace()
	}
	if containsIndex(indices, m.activeContextIndex()) {
		m.lastError = ""
		if asked {
			m.status = fmt.Sprintf("%d %s", len(m.active().items), strings.ToLower(m.active().definition.label))
		}
		m.syncDetail()
	}
	return m, tea.Batch(cmds...)
}

func (m *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch message := msg.(type) {
	case workspaceActionMsg:
		return m, m.handleWorkspaceAction(message)
	case workspaceCommandMsg:
		if message.workspace != m.workspace {
			m.loading = false
			m.status = doneText(message.result.method)
			if err := message.result.err; err != nil {
				m.status = "action failed: " + err.Error()
			}
			return m, m.refreshAfter(message.result.method)
		}
		if message.result.method == control.RoutesExplain.Name() {
			if message.base != "" && (message.base != string(m.workspace.base) || message.epoch != m.workspace.epoch) {
				return m, nil
			}
			m.showWorkspaceRoutes(message.result)
			return m, nil
		}
		return m.Update(message.result)
	case formResultMsg:
		return m, m.handleFormResult(message)
	case physicalSplitPreviewMsg:
		if message.workspace != m.workspace || message.form != m.form || m.mode != modeForm {
			return m, nil
		}
		if message.err != nil {
			message.form.extra["previewPending"] = false
			m.status = "split preview failed: " + message.err.Error()
			return m, nil
		}
		var draft physicalSplitDraft
		if err := json.Unmarshal(message.result, &draft); err != nil || draft.Source != message.source.Name || draft.ExpectedSourceRevision == "" || draft.Target.Name == "" {
			message.form.extra["previewPending"] = false
			m.status = "split preview returned an invalid draft"
			return m, nil
		}
		parent := message.workspace
		owner := entry{key: draft.Target.Name, title: draft.Target.Name, summary: fmt.Sprintf("%s · %d routes · split review", draft.Target.Policy.Ref.ID, len(draft.Target.Sources)), modelRef: draft.Target.Name, modelKind: "physical", publicName: draft.Target.Name, payload: draft.Target}
		m.form = nil
		m.mode = modeBrowse
		child := m.newWorkspace(owner, parent)
		child.splitDraft = &draft
		m.workspace = child
		m.focus = focusMain
		m.status = "review split target; Ctrl-S commits both Physical records"
		m.resize()
		return m, nil
	case networkResultMsg:
		return m, m.handleNetworkResult(message)
	case quotaGroupResultMsg:
		return m, m.handleQuotaGroupResultMessage(message)
	case setupResultMsg:
		return m, m.handleSetupResult(message)
	case setupFormMsg:
		return m, m.handleSetupForm(message)
	case setupPollTick:
		if message.epoch == m.setupEpoch && message.pollID == m.setupPollID && message.sessionID != "" && message.sessionID == m.setupSessionID && !m.setupSubmitting && !m.setupCancelPending {
			return m, m.invokeSetup(control.AuthSetupGet.Name(), map[string]any{"sessionId": message.sessionID})
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = message.Width, message.Height
		m.resize()
		return m, nil
	case fetchMsg:
		again := m.settleFetch(message.section)
		if m.unchanged(message) {
			return m, again
		}
		model, cmd := m.applyFetch(message)
		return model, tea.Batch(cmd, again)
	case eventMsg:
		return m, m.handleEvent(message)
	case reconnectMsg:
		return m, m.listen(nil)
	case standingsMsg:
		m.status = standingsSummary(message)
		if message.err != nil {
			return m, nil
		}
		return m, m.fetch(sectionStandings)
	case actionMsg:
		if m.network != nil {
			// A previous resource action may finish while this nested context
			// is open. Refresh its data without replacing the focused picker.
			if message.err != nil {
				m.status = "previous action failed · network selection unchanged"
				return m, nil
			}
			return m, m.refreshAfter(message.method)
		}
		if message.method == control.UsageDetail.Name() {
			if m.acceptsUsageDetail(message.usageDetail) {
				m.applyUsageDetail(message)
			}
			return m, nil
		}
		m.loading = false
		if message.err != nil {
			m.lastError = message.err.Error()
			m.status = "action failed"
			m.pendingPreviewKey = ""
			m.syncDetail()
			return m, nil
		}
		if message.method == control.ConnectionsPreviewModels.Name() {
			if m.mode != modeBrowse {
				m.status = "the model list arrived · press i again to review it"
				return m, nil
			}
			var preview control.ModelsPreview
			if err := json.Unmarshal(message.result, &preview); err != nil {
				m.status = "decode connection model preview: " + err.Error()
				m.syncDetail()
				return m, nil
			}
			m.importPreview = preview
			clear(m.importSelected)
			clear(m.importExisting)
			clear(m.importAssigned)
			m.importBaselineKnown = len(m.raw[sectionModels]) > 0
			for _, modelID := range preview.AssignedModelIDs {
				m.importAssigned[modelID] = true
			}
			known := map[string]bool{}
			var catalog []catalogModel
			if err := json.Unmarshal(m.raw[sectionModels], &catalog); err == nil {
				for _, model := range catalog {
					if model.NodeID == preview.ProviderNodeID {
						known[model.ExternalID] = true
					}
				}
			}
			items := make([]list.Item, 0, len(preview.Models))
			for _, model := range preview.Models {
				review := newReport(cmp.Or(model.DisplayName, model.ID))
				review.capabilities(model.Profile)
				review.ids("Upstream", model.ID)
				item := entry{key: model.ID, title: model.ID, summary: model.DisplayName, payload: model}
				item.show(review)
				if known[model.ID] {
					m.importExisting[model.ID] = true
					item.summary += " · already imported"
					item.title += "  · already imported"
				} else {
					item.summary += " · new route"
					item.title += "  · new"
				}
				if preview.Evidence == control.ModelCatalogProviderRegistry {
					if m.importAssigned[model.ID] {
						item.summary += " · assigned here"
						item.title += " · assigned here"
					} else {
						item.summary += " · not assigned here"
					}
				}
				items = append(items, item)
				if preview.Evidence != control.ModelCatalogProviderRegistry || m.importAssigned[model.ID] {
					m.importSelected[model.ID] = true
				}
			}
			_ = setSearchItems(&m.importPicker, items)
			m.importPicker.ResetFilter()
			m.importPicker.GoToStart()
			m.mode = modeModelImport
			m.loading = false
			m.lastError = ""
			if preview.Evidence == control.ModelCatalogProviderRegistry {
				m.status = fmt.Sprintf("static catalog · %d models already assigned · upstream availability unverified", len(preview.AssignedModelIDs))
			} else if m.importBaselineKnown {
				m.status = fmt.Sprintf("reviewing %d IDs · all checked; deselect routes not to import", len(preview.Models))
			} else {
				m.status = "catalog baseline not loaded · all returned IDs checked; verify before apply"
			}
			m.resize()
			return m, nil
		}
		m.lastError = ""
		m.status = doneText(message.method)
		m.previewExtra, m.previewTitle = "", ""
		m.usageDetailPreview = nil
		m.previewKey, m.pendingPreviewKey = m.pendingPreviewKey, ""
		if message.method == control.RoutesExplain.Name() {
			m.previewExtra = pretty(json.RawMessage(message.result))
			m.previewTitle = "Effective route order"
		}
		if message.method == control.ConnectionsTest.Name() {
			var result control.ConnectionTestResult
			if json.Unmarshal(message.result, &result) == nil {
				m.previewExtra = pretty(message.result)
				m.previewTitle = "Connection model-list test · no catalog changes"
				m.status = fmt.Sprintf("connection test passed · %d models from %s", result.ModelsFound, result.Endpoint)
				if result.Truncated {
					m.status += " · preview truncated"
				}
			}
		}
		if message.method == control.ConnectionsTestInference.Name() {
			var result control.InferenceTestResult
			if json.Unmarshal(message.result, &result) == nil {
				m.previewExtra = pretty(message.result)
				m.previewTitle = "Inference dry-run · one output token"
				m.status = fmt.Sprintf("inference probe passed · %s · HTTP %d · %d response bytes", result.ModelID, result.HTTPStatus, result.ResponseBytes)
			}
		}
		if message.method == control.ConnectionsTestOperation.Name() {
			var result control.OperationTestResult
			if json.Unmarshal(message.result, &result) == nil {
				m.previewExtra = pretty(message.result)
				m.previewTitle = "Provider operation probe · payload not retained"
				m.status = fmt.Sprintf("operation probe passed · %s / %s · HTTP %d · %d response bytes", result.Operation, result.ModelID, result.HTTPStatus, result.ResponseBytes)
				if result.ResponseTruncated {
					m.status += " · response capture truncated"
				}
			}
		}
		if message.method == control.PhysicalModelsReconcile.Name() {
			var result control.PhysicalReconcileResult
			if json.Unmarshal(message.result, &result) == nil {
				m.status = reconcileSummary(result) + " · updating leaderboards…"
			}
			m.syncDetail()
			return m, tea.Batch(m.refreshAfter(message.method), m.refreshStandings())
		}
		if message.method == control.PhysicalModelsPin.Name() {
			var result control.PinParams
			if json.Unmarshal(message.result, &result) == nil {
				m.status = "unpinned · back to its ranked place"
				if result.Pinned {
					m.status = "pinned to the top"
				}
			}
			m.syncDetail()
			return m, m.fetch(sectionStandings)
		}
		if message.method == control.ProvidersRefreshModels.Name() {
			var result control.RefreshResult
			if json.Unmarshal(message.result, &result) == nil {
				if result.Evidence == control.ModelCatalogProviderRegistry {
					m.status = fmt.Sprintf("assigned %d selected models to this connection · %d catalog candidates · upstream access unverified", result.Models, result.CatalogModels)
				} else {
					m.status = fmt.Sprintf("imported %d selected IDs · %d endpoint-listed for this connection", result.Models, result.Available)
				}
				if result.Reconcile != nil {
					m.status += " · " + reconcileSummary(*result.Reconcile)
				}
				if !result.Complete && result.Evidence != control.ModelCatalogProviderRegistry {
					m.status += " · incomplete catalog: absence remains unknown"
				}
			}
		}
		m.syncDetail()
		return m, m.refreshAfter(message.method)
	case tea.MouseWheelMsg:
		m.mouseWheel(message.Mouse())
		return m, nil
	case tea.MouseClickMsg:
		m.mouseClick(message.Mouse())
		return m, nil
	case tea.KeyPressMsg:
		model, cmd := m.updateKey(message)
		m.reopenRefusedForm()
		return model, cmd
	}

	if m.mode == modeNetworkPicker {
		updated, cmd := updateSearchList(m.picker, msg)
		m.picker = updated
		return m, cmd
	}
	if m.mode == modeForm && m.form != nil {
		updated, cmd, _, _, _ := m.form.Update(msg)
		m.form = updated
		return m, cmd
	}
	if m.focus == focusMain {
		updated, cmd := m.detail.Update(msg)
		m.detail = updated
		return m, cmd
	}
	return m, nil
}

func (m *app) updateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyText := msg.String()
	if m.mode == modeNetworkPicker {
		return m, m.updateNetworkPickerKey(msg)
	}
	if m.mode == modeConfirm && m.network != nil && (m.confirmMethod == control.NetworkAssignmentsClear.Name() || m.confirmMethod == control.NetworkQuotaGroupsDelete.Name()) {
		return m, m.updateNetworkConfirmKey(msg)
	}
	if keyText == "esc" && (m.setupFormPending || m.pendingSetupInput || m.setupStartPending) && m.mode == modeBrowse {
		m.discardSetupInput()
		m.status = "setup input closed; daemon session continues"
		return m, m.setupPoll()
	}
	if m.mode == modeForm {
		if m.form == nil {
			m.pendingStrategyPicker = false
			m.mode = modeBrowse
			return m, nil
		}
		if m.form.setup != nil {
			switch keyText {
			case "ctrl+n", "ctrl+p":
				delta := 1
				if keyText == "ctrl+p" {
					delta = -1
				}
				if choice := m.form.cycleSetupOption(delta); choice != "" {
					m.status = "declared setup option · " + choice
				}
				return m, nil
			case "esc":
				m.discardSetupInput()
				m.status = "setup input closed; daemon session continues · D resumes"
				return m, m.setupPoll()
			case "ctrl+x":
				return m, m.cancelSetup()
			case "ctrl+o":
				m.discardSetupInput()
				m.setupActionIndex++
				return m, m.openSetupInput()
			}
		}
		if m.form.method == control.UsageDetail.Name() {
			if keyText == "esc" {
				m.usageDetailEpoch++
				m.form = nil
				m.mode = modeBrowse
				m.syncDetail()
				return m, nil
			}
			if keyText == "ctrl+s" {
				params, err := usageDetailParams(m.form)
				if err != nil {
					m.status = err.Error()
					return m, nil
				}
				m.mode = modeBrowse
				m.loading = true
				m.status = "requesting usage detail…"
				return m, m.requestUsageDetail(params)
			}
		}
		if keyText == "a" && m.form.method == control.CustomModelsUpsert.Name() && m.form.memberMode {
			return m, m.openCustomConnectionPicker()
		}
		if keyText == "enter" && m.form.active >= 0 && m.form.active < len(m.form.fields) {
			key := m.form.fields[m.form.active].key
			if key == "strategy" || key == "policy" {
				return m, m.openStrategyPicker()
			}
		}
		updated, cmd, save, params, resultErr := m.form.Update(msg)
		m.form = updated
		if m.form == nil {
			m.mode = modeBrowse
			m.syncDetail()
			return m, cmd
		}
		if resultErr != nil {
			m.form.problem, m.status = resultErr.Error(), resultErr.Error()
			return m, nil
		}
		if save {
			m.form.problem = ""
			if m.form.method == "routes.preflight.input" {
				return m, m.submitWorkspacePreflight(params)
			}
			if m.form.method == "physical_models.split.input" {
				if pending, _ := m.form.extra["previewPending"].(bool); pending {
					return m, nil
				}
				sourceName, _ := m.form.extra["source"].(string)
				source := physicalModel{}
				if m.workspace != nil && m.workspace.physical != nil {
					source = *m.workspace.physical
				}
				routeIDs, _ := m.form.extra["routeIds"].([]string)
				req := map[string]any{"source": sourceName, "targetName": params["targetName"], "routeIds": routeIDs}
				if canonical, ok := params["canonicalName"]; ok {
					req["canonicalName"] = canonical
				}
				w, form := m.workspace, m.form
				form.extra["previewPending"] = true
				m.status = "previewing Physical split…"
				cmd := m.invoke(control.PhysicalModelsSplitPreview.Name(), req)
				return m, func() tea.Msg {
					result, ok := cmd().(actionMsg)
					if !ok {
						return physicalSplitPreviewMsg{workspace: w, form: form, source: source, err: fmt.Errorf("unexpected preview response")}
					}
					return physicalSplitPreviewMsg{workspace: w, form: form, source: source, result: result.result, err: result.err}
				}
			}
			if m.form.setup != nil {
				if !m.setupBindingCurrent(m.form.setup) {
					m.discardSetupInput()
					m.status = "setup action changed; values cleared · D resumes"
					return m, m.setupPoll()
				}
				m.discardSetupInput()
				m.setupSubmitting, m.loading, m.setupAutoOpen = true, true, true
				m.setupInputPane = m.activeContextIndex()
				m.status = "submitting setup input…"
				return m, m.invokeSetup(control.AuthSetupAdvance.Name(), params)
			}
			if ownerEdit, _ := m.form.extra["workspaceOwnerEdit"].(bool); ownerEdit {
				if err := m.stageWorkspaceMetadata(params); err != nil {
					m.status = err.Error()
				}
				return m, nil
			}
			return m, m.submitForm(params)
		}
		return m, cmd
	}
	if m.mode == modeSourcePicker {
		return m.updateSourcePickerKey(msg)
	}
	if m.mode == modeModelChoice {
		return m, m.updateModelChoiceKey(msg)
	}
	if m.mode == modeStrategyPicker {
		return m.updateStrategyPickerKey(msg)
	}
	if m.mode == modeModelImport {
		return m.updateModelImportKey(msg)
	}
	if m.mode == modeCommand {
		return m, m.updateMenuKey(msg)
	}
	if m.mode == modeConfirm {
		switch keyText {
		case "y", "Y", "enter":
			m.mode = modeBrowse
			m.loading = true
			m.status = m.confirmAction + "…"
			return m, m.invoke(m.confirmMethod, m.confirmParams)
		case "n", "N", "esc", "q":
			m.mode = modeBrowse
			m.status = "cancelled"
			return m, nil
		}
		return m, nil
	}
	if m.mode == modeHelp {
		switch keyText {
		case "?", "esc", "q", "enter":
			m.mode = modeBrowse
		case "j", "down":
			m.scrollHelp(1)
		case "k", "up":
			m.scrollHelp(-1)
		case "ctrl+c":
			return m, tea.Quit
		}
		return m, nil
	}
	if m.focus == focusMain && m.workspace != nil {
		owner := m.workspace
		model, cmd := m.updateWorkspaceKey(msg)
		return model, m.scopeWorkspaceCommand(cmd, owner)
	}
	current := m.active()
	if current.list.FilterState() == list.Filtering {
		updated, cmd := updateSearchList(current.list, msg)
		current.list = updated
		m.syncDetail()
		return m, cmd
	}
	switch keyText {
	case "ctrl+c":
		return m, tea.Quit
	case "0":
		m.focusWorkspace()
		return m, nil
	case "esc":
		if m.focus == focusMain {
			m.focus = focusDashboard
			m.syncDetail()
			return m, nil
		}
		if m.selectedCount() > 0 {
			clear(m.active().selected)
			m.status = "selection cleared"
			return m, nil
		}
		if m.insideProvider() && current.list.FilterState() == list.Unfiltered {
			m.leaveProvider()
			return m, nil
		}
	}
	if index := dashboardPaneForKey(keyText); index >= 0 {
		m.focusPanel(index)
		return m, nil
	}
	if m.focus == focusMain { // an empty main view
		if cmd, ok := m.runKey(keyText); ok {
			return m, cmd
		}
		updated, cmd := m.detail.Update(msg)
		m.detail = updated
		return m, cmd
	}
	switch keyText {
	case "[", "]":
		delta := -1
		if keyText == "]" {
			delta = 1
		}
		m.changeTab(delta)
		return m, m.catchUp()
	case "n", "N":
		if nextMatch(&current.list, keyText == "N") {
			m.syncDetail()
		} else {
			m.status = "n and N walk through the matches of / · a adds"
		}
		return m, nil
	case "h", "shift+tab":
		m.focusPanel((m.activePanel - 1 + len(dashboardPanes)) % len(dashboardPanes))
		return m, nil
	case "l", "tab":
		m.focusPanel((m.activePanel + 1) % len(dashboardPanes))
		return m, nil
	case ",", ".":
		if keyText == "," {
			current.list.PrevPage()
		} else {
			current.list.NextPage()
		}
		m.syncDetail()
		return m, nil
	}
	if m.scrollMainKey(keyText) {
		return m, nil
	}
	if msg.Key().Code == tea.KeySpace {
		if selected := m.selectedEntry(); selected != nil && current.selectable() {
			panel := m.active()
			panel.selected[selected.key] = !panel.selected[selected.key]
			if !panel.selected[selected.key] {
				delete(panel.selected, selected.key)
			}
			m.status = fmt.Sprintf("%d selected", m.selectedCount())
		}
		return m, nil
	}
	return m.updateFocusedAction(msg)
}

// nextMatch moves to the next row of a searched list.
func nextMatch(view *list.Model, back bool) bool {
	count := len(view.VisibleItems())
	if view.FilterState() == list.Unfiltered || count == 0 {
		return false
	}
	delta := 1
	if back {
		delta = -1
	}
	view.Select((view.Index() + delta + count) % count)
	return true
}

// updateFocusedAction runs the action of a key in the focused left list.
func (m *app) updateFocusedAction(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyText := msg.String()
	current := m.active()
	if cmd := m.signInKey(keyText); cmd != nil {
		return m, cmd
	}
	if cmd, ok := m.runKey(keyText); ok {
		return m, cmd
	}
	if !listKey(keyText) {
		m.unknownKey(keyText)
		return m, nil
	}
	updated, cmd := updateSearchList(current.list, msg)
	current.list = updated
	m.syncDetail()
	return m, cmd
}

func dashboardPaneForKey(value string) int {
	for index, pane := range dashboardPanes {
		if value == pane.key {
			return index
		}
	}
	return -1
}

func (m *app) focusPanel(index int) {
	if index < 0 || index >= len(dashboardPanes) {
		return
	}
	m.activePanel = index
	m.focus = focusDashboard
	panel := m.active()
	m.loading = panel.loading
	m.lastError = panel.err
	if m.loading {
		m.status = "loading " + panel.definition.label + "…"
	} else {
		m.status = fmt.Sprintf("%d %s", len(panel.items), strings.ToLower(panel.definition.label))
	}
	m.syncDetail()
}

func (m *app) contextIndex(block, tab int) int {
	if block < 0 || block >= len(dashboardPanes) {
		return 0
	}
	for index := 0; index < block; index++ {
		tab += len(dashboardPanes[index].tabs)
	}
	return tab
}

func (m *app) activeContextIndex() int {
	if m.activePanel < 0 || m.activePanel >= len(m.activeTabs) {
		return 0
	}
	return m.contextIndex(m.activePanel, m.activeTabs[m.activePanel])
}

func (m *app) active() *dashboardPanel { return &m.panels[m.activeContextIndex()] }

func (m *app) changeTab(delta int) {
	tabs := dashboardPanes[m.activePanel].tabs
	next := (m.activeTabs[m.activePanel] + delta + len(tabs)) % len(tabs)
	if len(tabs) < 2 || tabs[next].nested || m.insideProvider() {
		return
	}
	m.activeTabs[m.activePanel] = next
	panel := m.active()
	m.loading, m.lastError = panel.loading, panel.err
	m.status = fmt.Sprintf("%s · %d items", panel.definition.label, len(panel.items))
	m.syncDetail()
}

func (m *app) selectedEntry() *entry {
	if m.network != nil {
		return &m.network.owner
	}
	if m.focus == focusMain {
		if m.workspace == nil {
			return nil
		}
		return m.workspace.selectedEntry()
	}
	return m.dashboardEntry()
}

func (m *app) dashboardEntry() *entry {
	selected, ok := m.active().list.SelectedItem().(entry)
	if !ok {
		return nil
	}
	return &selected
}

func (m *app) selectedCount() int {
	if m.focus == focusMain && m.workspace != nil {
		return len(m.workspace.selected)
	}
	return len(m.active().selected)
}

func (m *app) selectedRouteRefs() []routeReference {
	panel := m.active()
	result := make([]routeReference, 0, len(panel.selected))
	for _, item := range panel.items {
		if panel.selected[item.key] {
			if route, ok := item.payload.(discoveredRoute); ok {
				result = append(result, userAssertedAlias(route.ID))
			}
		}
	}
	if len(result) == 0 {
		if selected := m.selectedEntry(); selected != nil {
			if route, ok := selected.payload.(discoveredRoute); ok {
				result = append(result, userAssertedAlias(route.ID))
			}
		}
	}
	return result
}

func userAssertedAlias(routeID string) routeReference {
	return routeReference{RouteID: routeID, Fidelity: "alias", Evidence: []control.Evidence{{Source: "user_assertion", Confidence: 0.5, Note: "manually grouped as the same Physical model"}}}
}

func (m *app) selectedTypedModelRefs() []modelReference {
	panel := m.active()
	result := make([]modelReference, 0, len(panel.selected))
	appendEntry := func(item entry) {
		switch item.payload.(type) {
		case physicalModel:
			result = append(result, modelReference{Kind: "physical", ID: item.modelRef})
		case comboModel:
			result = append(result, modelReference{Kind: "combo", ID: item.modelRef})
		}
	}
	for _, item := range panel.items {
		if panel.selected[item.key] {
			appendEntry(item)
		}
	}
	if len(result) == 0 {
		if selected := m.selectedEntry(); selected != nil {
			appendEntry(*selected)
		}
	}
	return result
}

func (m *app) panelsForResource(id sectionID) []int {
	result := make([]int, 0, 2)
	for index, pane := range m.panels {
		for _, source := range pane.definition.sources {
			if source == id {
				result = append(result, index)
				break
			}
		}
	}
	return result
}

func containsIndex(indices []int, wanted int) bool {
	for _, index := range indices {
		if index == wanted {
			return true
		}
	}
	return false
}

func (m *app) panelReady(index int) bool {
	for _, source := range m.panels[index].definition.sources {
		if m.panels[index].err != "" || len(m.raw[source]) == 0 {
			return false
		}
	}
	return true
}

func (m *app) updateLoading() {
	m.loading = false
	for index := range m.panels {
		if m.panels[index].loading {
			m.loading = true
			return
		}
	}
}

func (m *app) rebuildDashboardPane(index int) tea.Cmd {
	var items []entry
	var err error
	definition := m.panels[index].definition
	switch definition.view {
	case "status":
		items, err = makeEntries("status", m.raw[sectionStatus], m.providers)
	case "providers":
		items, err = makeEntries(control.ProvidersList.Name(), m.raw[sectionProviders], m.providers)
		for index := range items {
			items[index].kind = "provider"
		}
	case "connections":
		items, err = makeEntries(control.ConnectionsList.Name(), m.raw[sectionConnections], m.providers)
		for index := range items {
			items[index].kind = "connection"
		}
		items = m.connectionsOfOpenProvider(items)
	case "discovered":
		items, err = makeDiscoveredEntries(m.raw[sectionDiscovered], m.providers)
	case "physical", "combos":
		workspace, buildErr := m.modelClient().Build(m.raw[sectionDiscovered], m.raw[sectionPhysical], m.raw[sectionComboModels])
		err = buildErr
		if definition.view == "physical" {
			items = m.standings.visible(workspace.Physical)
			m.standings.inUseFirst(items)
		} else {
			items = workspace.Combos
		}
	case "quota":
		items, err = makeEntries(control.QuotaList.Name(), m.raw[sectionQuota], m.providers)
	case "usage":
		items, err = makeEntries(control.UsageList.Name(), m.raw[sectionUsage], m.providers)
	case "logs":
		items, err = makeEntries(control.LogsList.Name(), m.raw[sectionLogs], m.providers)
	case "health":
		items, err = makeEntries(control.HealthList.Name(), m.raw[sectionHealth], m.providers)
	case "transform-bindings":
		items, err = makeEntries(control.TransformBindingsList.Name(), m.raw[sectionTransformBindings], m.providers)
	case "transform-catalog":
		items, err = makeEntries(control.ExtensionsCatalog.Name(), m.raw[sectionExtensionCatalog], m.providers)
	case "unavailable-usage":
		items = []entry{{key: "usage-unavailable", title: "Usage API unavailable", summary: "daemon has no usage read endpoint", detail: "Usage data is not available through the current daemon IPC contract."}}
	}
	if err != nil {
		m.panels[index].err = err.Error()
		m.panels[index].loading = false
		return nil
	}
	m.panels[index].err = ""
	m.panels[index].loading = false
	return m.setPaneItems(index, items)
}

func (m *app) setPaneItems(index int, items []entry) tea.Cmd {
	panel := &m.panels[index]
	selectedKey := ""
	if selected, ok := panel.list.SelectedItem().(entry); ok {
		selectedKey = selected.key
	}
	converted := make([]list.Item, 0, len(items))
	for _, item := range items {
		converted = append(converted, item)
	}
	panel.items = items
	// A list nobody is moving in keeps showing its newest rows.
	follow := panel.list.Index() == 0 && index != m.activeContextIndex()
	cmd := setSearchItems(&panel.list, converted)
	if selectedKey != "" && !follow {
		for row, item := range items {
			if item.key == selectedKey {
				panel.list.Select(row)
				break
			}
		}
	}
	m.resize()
	if index == m.activeContextIndex() {
		m.syncDetail()
	}
	return cmd
}

func (m *app) setPickerItems(items []entry) {
	m.sourceItems = items
	if m.network != nil {
		return
	}
	converted := make([]list.Item, 0, len(items))
	for _, item := range items {
		converted = append(converted, item)
	}
	_ = setSearchItems(&m.picker, converted)
	if m.width > 0 {
		m.sizePicker()
	}
}

func (m *app) buildPickerSources() {
	if len(m.raw[sectionModels]) == 0 || len(m.raw[sectionProviders]) == 0 {
		return
	}
	items, err := makeSourceEntries(m.raw[sectionModels], m.providers)
	if err == nil {
		m.setPickerItems(items)
	}
}

func (m *app) syncDetail() {
	m.syncWorkspace()
	selected := m.selectedEntry()
	if selected != nil {
		m.detail.SetContent(m.mainPreview(*selected))
		return
	}
	panel := m.active()
	if panel.loading {
		m.detail.SetContent("Loading " + panel.definition.label + "…")
	} else if panel.err != "" {
		m.detail.SetContent("Request failed\n\n" + panel.err)
	} else {
		message := "This pane is empty."
		if m.insideProvider() {
			message = "No connections yet.\n\nPress a to add one, or Esc to go back to the providers."
		}
		m.detail.SetContent(message)
	}
}

func (m *app) mainPreview(selected entry) string {
	preview := selected.styled
	if preview == "" {
		preview = selected.detail
	}
	if value, ok := selected.payload.(connection); ok && m.networkAssignments != nil {
		if profileID := m.networkAssignments[value.ID]; profileID != "" {
			_, styled := reportRow("Network", profileID)
			preview += "\n" + styled
		}
	}
	if m.previewExtra != "" && (m.previewKey == "" || m.previewKey == selected.key) && (m.usageDetailPreview == nil || m.showsAcceptedUsageDetail(selected)) {
		title := m.previewTitle
		if title == "" {
			title = "Action result"
		}
		if m.usageDetailPreview != nil {
			preview = title + "\n" + m.previewExtra + "\n\n" + preview
		} else {
			preview += "\n\n" + title + "\n" + m.previewExtra
		}
	}
	return preview
}

// footerRows is fixed so that no status, hint or selection can move the panes
// above it. There is no header: the focused frame already says where you are.
const footerRows = 2

func (m *app) bodyHeight() int { return max(5, m.height-footerRows) }

func (m *app) resize() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	bodyHeight := m.bodyHeight()
	m.sized = m.layout()
	// A hidden side is sized for the full screen it gets when it is shown.
	leftWidth, rightWidth := m.sized.left, m.sized.right
	if leftWidth == 0 {
		leftWidth = m.width
	}
	if rightWidth == 0 {
		rightWidth = m.width
	}
	m.dashboard.SetWidth(max(1, leftWidth))
	m.dashboard.SetHeight(bodyHeight)
	m.detail.SetWidth(max(1, rightWidth-4))
	m.detail.SetHeight(bodyHeight - 2)
	m.detail.SoftWrap = true
	for index := range m.panels {
		m.panels[index].list.SetSize(max(1, leftWidth-4), 2)
	}
	width, height := m.popupInner()
	m.sizePicker()
	m.strategyPicker.SetSize(width, max(3, height/2))
	m.importPicker.SetSize(width, max(3, height-4))
	if m.form != nil {
		m.form.SetWidth(max(8, width-5))
	}
	m.command.SetWidth(max(8, width-3))
}

func (m *app) sizePicker() {
	width, height := m.popupInner()
	if m.network != nil {
		height -= 5 // the lines around its list
	}
	m.picker.SetSize(width, max(3, height-3))
}

func (m *app) openCustomConnectionPicker() tea.Cmd {
	if m.form == nil || m.form.method != control.CustomModelsUpsert.Name() {
		m.status = "custom model editor is unavailable"
		return nil
	}
	providerNodeID, _ := m.form.extra["providerNodeId"].(string)
	if providerNodeID == "" {
		m.status = "custom model must belong to a provider before connection assignment"
		return nil
	}
	items, err := makeEntries(control.ConnectionsList.Name(), m.raw[sectionConnections], m.providers)
	if err != nil {
		m.status = "load connection choices: " + err.Error()
		return nil
	}
	filtered := make([]entry, 0, len(items))
	for _, item := range items {
		if value, ok := item.payload.(connection); ok && value.ProviderNodeID == providerNodeID {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 {
		m.status = "create a connection for this provider before assigning a custom model"
		return nil
	}
	m.picker.ResetFilter()
	clear(m.pickerSelected)
	for _, id := range m.form.typedConnectionIDs {
		m.pickerSelected[id] = true
	}
	m.pickerTarget = "custom-connections"
	m.sourceItems = filtered
	m.setPickerItems(filtered)
	m.picker.GoToStart()
	m.picker.SetDelegate(itemDelegate{selected: m.pickerSelected, checks: true})
	m.mode = modeSourcePicker
	m.resize()
	return nil
}

func (m *app) updateSourcePickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyText := msg.String()
	if m.picker.FilterState() == list.Filtering {
		updated, cmd := updateSearchList(m.picker, msg)
		m.picker = updated
		return m, cmd
	}
	switch keyText {
	case "esc", "q":
		if m.pickerTarget == "custom-connections" {
			m.mode = modeForm
			m.pickerTarget = ""
			m.resize()
			return m, nil
		}
		m.mode = modeBrowse
		m.pickerTarget = ""
		return m, nil
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		if m.pickerTarget == "custom-connections" {
			connectionIDs := make([]string, 0, len(m.pickerSelected))
			for _, item := range m.sourceItems {
				if selected := m.pickerSelected[item.key]; selected {
					if value, ok := item.payload.(connection); ok {
						connectionIDs = append(connectionIDs, value.ID)
					}
				}
			}
			if len(connectionIDs) == 0 {
				m.status = "assign the custom model to at least one connection"
				return m, nil
			}
			m.form.typedConnectionIDs = connectionIDs
			m.pickerTarget = ""
			m.mode = modeForm
			m.status = fmt.Sprintf("custom model assigned to %d selected connection(s); review before save", len(connectionIDs))
			m.resize()
			return m, nil
		}
		refs := make([]string, 0, len(m.pickerSelected))
		for _, source := range m.sourceItems {
			if m.pickerSelected[source.key] && source.routeRef != "" {
				refs = append(refs, source.routeRef)
			}
		}
		if len(refs) == 0 {
			m.status = "select one or more provider variants with Space"
			return m, nil
		}
		sources := selectedRouteRefsFromEntries(m.sourceItems, m.pickerSelected)
		m.openForm(m.physicalGroupingForm(selectedDiscoveredRoutesFromEntries(m.sourceItems, m.pickerSelected), sources))
		return m, nil
	}
	if msg.Key().Code == tea.KeySpace {
		if source, ok := m.picker.SelectedItem().(entry); ok {
			selected := !m.pickerSelected[source.key]
			m.pickerSelected[source.key] = selected
			if !selected {
				delete(m.pickerSelected, source.key)
			}
		}
		return m, nil
	}
	updated, cmd := updateSearchList(m.picker, msg)
	m.picker = updated
	return m, cmd
}

func (m *app) selectedDiscoveredRoutes() []discoveredRoute {
	panel := m.active()
	routes := selectedDiscoveredRoutesFromEntries(panel.items, panel.selected)
	if len(routes) == 0 {
		if selected, ok := panel.list.SelectedItem().(entry); ok {
			if route, ok := selected.payload.(discoveredRoute); ok {
				routes = append(routes, route)
			}
		}
	}
	return routes
}

func selectedDiscoveredRoutesFromEntries(items []entry, selected map[string]bool) []discoveredRoute {
	routes := make([]discoveredRoute, 0, len(selected))
	for _, item := range items {
		if !selected[item.key] {
			continue
		}
		if route, ok := item.payload.(discoveredRoute); ok {
			routes = append(routes, route)
		}
	}
	return routes
}

func (m *app) physicalGroupingForm(routes []discoveredRoute, sources []routeReference) *formState {
	suggestion := suggestPhysicalName(routes)
	catalogMatches := 0
	if suggestion != "" {
		var catalog []discoveredRoute
		_ = json.Unmarshal(m.raw[sectionDiscovered], &catalog)
		matching := matchingDiscoveredRoutes(catalog, suggestion)
		catalogMatches = len(matching)
		seenRoutes := make(map[string]bool, len(routes))
		for _, route := range routes {
			seenRoutes[route.ID] = true
		}
		for _, route := range matching {
			if seenRoutes[route.ID] {
				continue
			}
			routes = append(routes, route)
			sources = append(sources, suggestedPhysicalSource(route, suggestion))
			seenRoutes[route.ID] = true
		}
		routesByID := make(map[string]discoveredRoute, len(routes))
		for _, route := range routes {
			routesByID[route.ID] = route
		}
		for index, source := range sources {
			if route, ok := routesByID[source.RouteID]; ok {
				sources[index] = suggestedPhysicalSource(route, suggestion)
			}
		}
	}
	var physicals []physicalModel
	_ = json.Unmarshal(m.raw[sectionPhysical], &physicals)
	if suggestion != "" {
		for _, existing := range physicals {
			if existing.Name != suggestion {
				continue
			}
			selected := entry{key: existing.Name, title: existing.Name, modelRef: existing.Name, modelKind: "physical", payload: existing}
			form := newResourceForm(int(sectionPhysical), &selected, "")
			if form == nil {
				break
			}
			seen := make(map[string]bool, len(form.typedSources)+len(sources))
			for _, source := range form.typedSources {
				seen[source.RouteID] = true
			}
			added := 0
			for _, source := range sources {
				if source.RouteID == "" || seen[source.RouteID] {
					continue
				}
				form.typedSources = append(form.typedSources, source)
				seen[source.RouteID] = true
				added++
			}
			form.title = fmt.Sprintf("Review %s · add %d provider source(s)", suggestion, added)
			m.status = fmt.Sprintf("identity suggestion %q matched an existing Physical; review merged sources before saving", suggestion)
			if catalogMatches > 0 {
				m.status = fmt.Sprintf("catalog matched %d route(s) for %q; review additions to the existing Physical before saving", catalogMatches, suggestion)
			}
			return form
		}
	}
	form := newPhysicalModelForm(sources)
	if suggestion != "" {
		for index, field := range form.fields {
			if field.key == "name" {
				form.inputs[index].SetValue(suggestion)
				break
			}
		}
		form.title = "Review suggested Physical · " + suggestion
		m.status = fmt.Sprintf("suggested %q from matching upstream IDs; verify identity before saving", suggestion)
		if catalogMatches > 0 {
			m.status = fmt.Sprintf("suggested %q; catalog matched %d equivalent route(s), review before saving", suggestion, catalogMatches)
		}
	} else if len(routes) > 1 {
		m.status = "selected upstream IDs differ; choose a canonical Physical name manually"
	}
	return form
}

func selectedRouteRefsFromEntries(items []entry, selected map[string]bool) []routeReference {
	refs := make([]routeReference, 0)
	for _, item := range items {
		if selected[item.key] {
			if route, ok := item.payload.(discoveredRoute); ok {
				refs = append(refs, userAssertedAlias(route.ID))
			}
		}
	}
	return refs
}

func modelReferenceKey(value modelReference) string { return string(value.Kind) + "\x00" + value.ID }

func comboUsesWeights(model any) bool {
	value, ok := model.(comboModel)
	if !ok {
		return false
	}
	return value.Strategy.Ref.ID == "weighted-fallback"
}

func (m *app) toggleExposure() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil || selected.modelRef == "" {
		m.status = "focus a model first"
		return nil
	}
	switch value := selected.payload.(type) {
	case physicalModel:
		value.Discoverable = !value.Discoverable
		m.loading = true
		m.status = "updating physical model exposure…"
		value.Projection = control.ProfileProjection{} // derived by the daemon
		value.ID = ""                                  // the name selects the model
		return invoke(m, control.PhysicalModelsUpsert, value)
	case comboModel:
		value.Discoverable = !value.Discoverable
		m.loading = true
		m.status = "updating combo model exposure…"
		value.ID = "" // the name selects the model
		return invoke(m, control.ComboModelsUpsert, value)
	}
	m.status = "focus a typed Physical or Combo model to toggle discoverable"
	return nil
}

func (m *app) testAndDiscover() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil {
		m.status = "focus a provider first"
		return nil
	}
	node, ok := selected.payload.(providerNode)
	if !ok {
		m.status = "focus a provider row first"
		return nil
	}
	m.loading = true
	m.status = "testing endpoint and importing model sources…"
	return invoke(m, control.ProvidersRefreshModels, control.RefreshModelsInput{NodeID: node.ID, Reconcile: true})
}

func (m *app) testConnection(value connection) tea.Cmd {
	m.loading = true
	m.status = "testing selected connection's model-list endpoint (no import)…"
	m.pendingPreviewKey = value.ID
	return invoke(m, control.ConnectionsTest, control.ConnectionKey{ConnectionID: value.ID})
}

func (m *app) previewConnectionModels(value connection) tea.Cmd {
	m.loading = true
	m.status = "loading model IDs for selective import review…"
	return invoke(m, control.ConnectionsPreviewModels, control.ConnectionKey{ConnectionID: value.ID})
}

func (m *app) confirmDelete() tea.Cmd {
	selected := m.selectedEntry()
	if selected == nil {
		m.status = "focus a row first"
		return nil
	}
	var method string
	params := map[string]any{}
	switch value := selected.payload.(type) {
	case providerNode:
		method, params = control.ProvidersDelete.Name(), map[string]any{"id": value.ID}
	case connection:
		method, params = control.ConnectionsDelete.Name(), map[string]any{"id": value.ID}
	case physicalModel:
		method, params = control.PhysicalModelsDelete.Name(), map[string]any{"name": value.Name}
	case comboModel:
		method, params = control.ComboModelsDelete.Name(), map[string]any{"name": value.Name}
	case control.TransformBinding:
		method, params = control.TransformBindingsDelete.Name(), map[string]any{"id": value.ID}
	default:
		m.status = "source catalog rows are managed through their provider"
		return nil
	}
	m.confirmMethod, m.confirmParams = method, params
	m.confirmTitle = "Delete “" + selected.title + "”?"
	m.confirmAction = "deleting"
	m.mode = modeConfirm
	return nil
}

func (m *app) refreshPane(index int) tea.Cmd {
	if index < 0 || index >= len(dashboardPanes) {
		return nil
	}
	panel := m.active()
	panel.loading = true
	panel.err = ""
	m.loading = true
	m.status = "refreshing " + panel.definition.label + "…"
	commands := make([]tea.Cmd, 0, len(panel.definition.sources))
	for _, resource := range panel.definition.sources {
		commands = append(commands, m.fetch(resource))
	}
	if panel.definition.id == dashboardModels {
		commands = append(commands, m.fetch(sectionStandings))
	}
	return tea.Batch(commands...)
}

func reconcileSummary(result control.PhysicalReconcileResult) string {
	return fmt.Sprintf("%d routes · %d new Physical · %d consolidated · %d need identity review · %d missing", result.Total, result.Created, result.Retired, result.Unresolved, result.Missing)
}

func (m *app) refreshAfter(method string) tea.Cmd {
	resources := []sectionID{}
	switch method {
	case control.ConnectionsTest.Name(), control.ConnectionsTestInference.Name(), control.ConnectionsTestOperation.Name():
		return nil
	case control.AuthSetupStart.Name(), control.AuthSetupGet.Name(), control.AuthSetupAdvance.Name(), control.AuthSetupCancel.Name():
		return nil
	case control.PhysicalModelsReconcile.Name():
		resources = []sectionID{sectionPhysical, sectionDiscovered, sectionStandings}
	case control.ProvidersRefreshModels.Name():
		resources = []sectionID{sectionProviders, sectionModels, sectionDiscovered, sectionPhysical, sectionStandings}
	case control.ProvidersCreate.Name(), control.ProvidersUpdate.Name(), control.ProvidersDelete.Name():
		resources = []sectionID{sectionProviders, sectionConnections, sectionModels}
	case control.ConnectionsCreate.Name(), control.ConnectionsUpdate.Name(), control.ConnectionsDelete.Name():
		resources = []sectionID{sectionConnections, sectionStandings}
	case control.CustomModelsUpsert.Name(), control.CustomModelsDelete.Name():
		resources = []sectionID{sectionModels, sectionDiscovered}
	case control.PhysicalModelsUpsert.Name(), control.PhysicalModelsDelete.Name():
		resources = []sectionID{sectionPhysical, sectionStandings}
	case control.ComboModelsUpsert.Name(), control.ComboModelsDelete.Name():
		resources = []sectionID{sectionComboModels}
	case control.TransformBindingsUpsert.Name(), control.TransformBindingsDelete.Name():
		resources = []sectionID{sectionTransformBindings}
	default:
		return m.refreshPane(m.activePanel)
	}
	commands := make([]tea.Cmd, 0, len(resources))
	for _, resource := range resources {
		for _, index := range m.panelsForResource(resource) {
			m.panels[index].loading = true
		}
		commands = append(commands, m.fetch(resource))
	}
	m.loading = true
	return tea.Batch(commands...)
}

func (m *app) View() tea.View {
	var view tea.View
	view.AltScreen = true
	// Without mouse reporting the terminal or tmux takes the wheel for itself.
	view.MouseMode = tea.MouseModeCellMotion
	view.WindowTitle = "GoBroom"
	if m.width <= 0 || m.height <= 0 {
		view.SetContent("Starting GoBroom…")
		return view
	}
	view.SetContent(m.render())
	return view
}

func (m *app) render() string {
	width := max(1, m.width)
	layout := m.layout()
	if layout != m.sized {
		m.resize()
	}
	bodyHeight := m.bodyHeight()
	var sides []string
	if layout.left > 0 {
		if layout.stacked {
			sides = append(sides, m.renderDashboard(layout.left, bodyHeight))
		} else {
			sides = append(sides, m.renderBlock(m.activePanel, layout.left, bodyHeight))
		}
	}
	if layout.right > 0 {
		focused := m.focus == focusMain || layout.left == 0
		content := m.renderMainView() // settles the scroll position read below
		sides = append(sides, frame(frameTitle(m.mainViewTitle(), focused), content, m.mainPosition(), layout.right, bodyHeight, focused))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, sides...)
	screen := strings.Join([]string{fitBlock(body, width, bodyHeight), fitBlock(m.renderFooter(width), width, footerRows)}, "\n")
	if p, ok := m.currentPopup(); ok {
		return m.renderPopup(screen, p)
	}
	if m.mode == modeModelChoice {
		// Beside the list, so its changes are seen.
		left, room := layout.left, layout.right
		if room < 60 {
			left, room = 0, width
		}
		return overlay(screen, m.renderModelChoice(room, bodyHeight), left, room, bodyHeight)
	}
	return screen
}

func (m *app) renderBlock(index, width, height int) string {
	item := &m.panels[m.contextIndex(index, m.activeTabs[index])]
	focused := m.focus == focusDashboard && index == m.activePanel
	rows := itemDelegate{selected: item.selected, checks: item.selectable(), summary: true, blurred: !focused}
	item.list.SetDelegate(rows)
	item.list.SetSize(max(1, width-4), max(1, height-2))
	return frame(m.blockTitle(index, item, focused), m.panelContent(item, rows, width), join(listPosition(&item.list), m.hiddenNote(item)), width, height, focused)
}

// selectable reports whether an action of this pane works on marked rows.
func (p *dashboardPanel) selectable() bool { return p.definition.id == dashboardModels }

func (m *app) blockTitle(index int, context *dashboardPanel, focused bool) string {
	block := dashboardPanes[index]
	label := "[" + block.key + "]"
	if len(block.tabs) < 2 || block.tabs[1].nested || block.tabs[0].label != block.label {
		label += " " + block.label // a first tab of the same name already says it
	}
	title := frameTitle(label, focused)
	if context.definition.nested {
		name := context.definition.label
		if node, ok := m.openedProvider(); ok {
			name = node.Name
		}
		title += muted.Render(" › ") + frameTitle(name, focused)
	}
	var tabs []string
	for _, tab := range block.tabs {
		switch {
		case tab.nested:
		case tab.key == context.definition.key:
			label := tab.label
			if need := m.standings.label(); need != "" && tab.view == "physical" {
				label += " ↓" + need
			}
			tabs = append(tabs, accentStyle.Render(label))
		default:
			tabs = append(tabs, muted.Render(tab.label))
		}
	}
	if len(tabs) > 1 {
		title += " " + strings.Join(tabs, muted.Render(" · "))
	}
	if context.list.FilterState() != list.Unfiltered {
		title += "  /" + context.list.FilterInput.Value()
	}
	return title
}

// hiddenNote says on the frame that the list is not the whole catalog.
func (m *app) hiddenNote(item *dashboardPanel) string {
	if count := m.standings.left(); item.definition.view == "physical" && count > 0 {
		return fmt.Sprintf("%d hidden", count)
	}
	return ""
}

func (m *app) panelContent(item *dashboardPanel, rows itemDelegate, width int) string {
	switch {
	case item.err != "":
		return errorStyle.Render(ansi.Truncate(item.err, max(8, width-8), "…"))
	case item.loading && len(item.items) == 0:
		return muted.Render("Loading…")
	case len(item.items) == 0:
		return muted.Render("(empty)")
	default:
		return listView(&item.list, rows)
	}
}

func (m *app) renderDashboard(width, height int) string {
	heights := m.dashboardFrameHeights(height)
	frames := make([]string, 0, len(dashboardPanes))
	for index := range dashboardPanes {
		frames = append(frames, m.renderBlock(index, width, heights[index]))
	}
	m.dashboard.SetContent(strings.Join(frames, "\n"))
	m.dashboard.SetWidth(width)
	m.dashboard.SetHeight(height)
	activeTop := 0
	for index := 0; index < m.activePanel; index++ {
		activeTop += heights[index]
	}
	activeHeight := heights[m.activePanel]
	offset := m.dashboard.YOffset()
	if activeTop < offset {
		offset = activeTop
	} else if activeTop+activeHeight > offset+height {
		offset = activeTop + activeHeight - height
	}
	m.dashboard.SetYOffset(offset)
	return m.dashboard.View()
}

// dashboardFrameHeights depends on the available height alone. Focus and
// content must not change it, or every pane moves while the user navigates.
func (m *app) dashboardFrameHeights(total int) []int {
	const minimum = 3 // one row inside a border
	heights := make([]int, len(dashboardPanes))
	for index := range heights {
		heights[index] = minimum
	}
	// Spare rows are dealt in this order until none are left.
	const providers, models, requests, system = int(dashboardConnections), int(dashboardModels), int(dashboardRequests), int(dashboardSystem)
	order := []int{models, providers, models, requests, models, providers, system, requests}
	for spare, turn := total-minimum*len(heights), 0; spare > 0; spare, turn = spare-1, turn+1 {
		heights[order[turn%len(order)]]++
	}
	return heights
}

func (m *app) renderMainView() string {
	if m.lastError != "" {
		return lipgloss.JoinVertical(lipgloss.Left, errorStyle.Bold(true).Render("Request error"), "", errorStyle.Render(m.lastError))
	}
	return m.renderWorkspace()
}

// renderFooter says what happened and what can be done. A popup carries its own
// keys on its frame.
func (m *app) renderFooter(width int) string {
	status := m.status
	if count := m.selectedCount(); count > 0 {
		status = fmt.Sprintf("%s · %d selected", status, count)
	}
	if m.loading {
		status = "●  " + status
	}
	status = muted.Render(ansi.Truncate(strings.ReplaceAll(status, "\n", " "), width, "…"))
	if _, open := m.currentPopup(); open || m.mode != modeBrowse {
		return status
	}
	return status + "\n" + muted.Render(m.keyHints(width))
}

// doneText says what a finished action did.
func doneText(method string) string {
	switch verb := method[strings.LastIndex(method, ".")+1:]; verb {
	case "create", "upsert", "update":
		return "saved"
	case "delete":
		return "deleted"
	}
	return "done"
}

func (m *app) String() string { return m.render() }
