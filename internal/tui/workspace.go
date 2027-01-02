package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"charm.land/bubbles/v2/list"
	"github.com/fm39hz/gobroom/internal/control"
)

// A workspace pins its own entity, collection and draft. It never borrows a
// sidebar cursor to resolve an action. Parent pointers are UI-only navigation.
type mainWorkspace struct {
	showAllCandidates                                    bool
	owner                                                entry
	parent                                               *mainWorkspace
	title                                                string
	rows                                                 list.Model
	candidates                                           list.Model
	items, candidateItems                                []entry
	selected                                             map[string]bool
	included                                             map[string]bool
	column                                               int
	physical                                             *physicalModel
	splitDraft                                           *physicalSplitDraft
	combo                                                *comboModel
	base                                                 []byte
	dirty, busy, conflict, unavailable, leaving, details bool
	subject                                              string // what the open details are about
	detailsFromList                                      bool   // leaving the details returns to the left list
	quitAfterLeave                                       bool
	err                                                  string
	epoch                                                uint64
	leaf                                                 bool
}

type workspaceActionMsg struct {
	workspace *mainWorkspace
	epoch     uint64
	method    string
	result    json.RawMessage
	err       error
}

func newWorkspaceList() list.Model {
	view := list.New(nil, itemDelegate{}, 40, 12)
	view.Filter = contextFilter
	view.SetShowTitle(false)
	view.SetShowFilter(true)
	view.SetShowStatusBar(false)
	view.SetShowHelp(false)
	view.SetShowPagination(false)
	view.DisableQuitKeybindings()
	view.InfiniteScrolling = false
	return view
}

func cloneWorkspaceOwner(owner entry) entry {
	// Model drafts own nested maps/slices too: mutation/cancel cannot change
	// the source view retained in the sidebar or another context.
	data, _ := json.Marshal(owner.payload)
	switch owner.payload.(type) {
	case physicalModel:
		var v physicalModel
		_ = json.Unmarshal(data, &v)
		owner.payload = v
	case comboModel:
		var v comboModel
		_ = json.Unmarshal(data, &v)
		owner.payload = v
	}
	return owner
}

func (m *app) newWorkspace(owner entry, parent *mainWorkspace) *mainWorkspace {
	owner = cloneWorkspaceOwner(owner)
	w := &mainWorkspace{owner: owner, parent: parent, selected: map[string]bool{}, included: map[string]bool{}}
	w.rows = newWorkspaceList()
	w.candidates = newWorkspaceList()
	w.base, _ = json.Marshal(owner.payload)
	switch v := owner.payload.(type) {
	case physicalModel:
		w.physical = &v
	case comboModel:
		w.combo = &v
	}
	m.buildWorkspace(w)
	m.detail.GotoTop() // a new subject starts at its first line
	return w
}

// selectable reports whether Space marks the focused rows for an action:
// members and candidates of a model, or the routes f turns into a Physical.
func (w *mainWorkspace) selectable() bool {
	if w.physical != nil || w.combo != nil {
		return true
	}
	_, routes := w.owner.payload.(connection)
	return routes
}

func (m *app) buildWorkspace(w *mainWorkspace) {
	owner := w.owner
	if w.physical != nil {
		owner.payload = *w.physical
	}
	if w.combo != nil {
		owner.payload = *w.combo
	}
	switch owner.payload.(type) {
	case providerNode, connection, discoveredRoute, physicalModel, comboModel:
	default:
		w.leaf = true
		w.title = owner.title
		w.items = []entry{owner}
		return
	}
	catalog, err := buildWorkspaceCatalog(owner, m.raw, m.modelClient(), w.showAllCandidates)
	if err != nil {
		w.err = "workspace catalog unavailable"
		return
	}
	w.err = ""
	w.title = catalog.Title
	clear(w.included)
	valid := map[string]bool{}
	totalWeight := 0
	if w.combo != nil && comboUsesWeights(*w.combo) {
		for _, member := range w.combo.Members {
			totalWeight += max(1, member.Weight)
		}
	}
	for i := range catalog.Rows {
		row := &catalog.Rows[i]
		valid[row.key] = true
		w.included[row.key] = true
		if w.physical != nil {
			row.title = fmt.Sprintf("%d %s [%s]", i+1, row.title, w.physical.Sources[i].Fidelity)
		}
		if w.combo != nil {
			row.title = fmt.Sprintf("%d %s", i+1, row.title)
			if totalWeight > 0 {
				weight := max(1, w.combo.Members[i].Weight)
				share := 100 * float64(weight) / float64(totalWeight)
				row.title += fmt.Sprintf(" [w=%d · %.1f%%]", weight, share)
				row.note("Share", fmt.Sprintf("%.1f%% while every member is eligible", share))
			}
		}
	}
	for key := range w.selected {
		if !valid[key] {
			delete(w.selected, key)
		}
	}
	rowKey, candidateKey := "", ""
	if row, ok := w.rows.SelectedItem().(entry); ok {
		rowKey = row.key
	}
	if row, ok := w.candidates.SelectedItem().(entry); ok {
		candidateKey = row.key
	}
	w.items, w.candidateItems = catalog.Rows, catalog.Candidates
	bind := func(view *list.Model, items []entry, key string) {
		values := make([]list.Item, len(items))
		for i := range items {
			values[i] = items[i]
		}
		setSearchItems(view, values)
		for i, item := range view.VisibleItems() {
			if item.(entry).key == key {
				view.Select(i)
				break
			}
		}
	}
	bind(&w.rows, w.items, rowKey)
	bind(&w.candidates, w.candidateItems, candidateKey)
}

func sameWorkspaceEntity(a, b entry) bool {
	if reflect.TypeOf(a.payload) != reflect.TypeOf(b.payload) {
		return false
	}
	switch av := a.payload.(type) {
	case providerNode:
		bv, ok := b.payload.(providerNode)
		return ok && av.ID == bv.ID
	case connection:
		bv, ok := b.payload.(connection)
		return ok && av.ID == bv.ID
	case discoveredRoute:
		bv, ok := b.payload.(discoveredRoute)
		return ok && av.ID == bv.ID
	case physicalModel:
		bv, ok := b.payload.(physicalModel)
		return ok && av.Name == bv.Name && (av.ID == "" || bv.ID == "" || av.ID == bv.ID)
	case comboModel:
		bv, ok := b.payload.(comboModel)
		return ok && av.Name == bv.Name && (av.ID == "" || bv.ID == "" || av.ID == bv.ID)
	default:
		return a.key == b.key
	}
}

func (m *app) syncWorkspace() {
	if m.focus == focusDashboard {
		owner := m.dashboardEntry()
		if owner == nil {
			m.workspace = nil
			return
		}
		if m.workspace == nil || !sameWorkspaceEntity(m.workspace.owner, *owner) {
			m.workspace = m.newWorkspace(*owner, nil)
			return
		}
	}
	for w := m.workspace; w != nil; w = w.parent {
		m.reconcileWorkspace(w)
	}
}

func (m *app) currentWorkspaceOwner(owner entry) (entry, bool) {
	var method string
	var raw json.RawMessage
	switch owner.payload.(type) {
	case providerNode:
		method, raw = control.ProvidersList.Name(), m.raw[sectionProviders]
	case connection:
		method, raw = control.ConnectionsList.Name(), m.raw[sectionConnections]
	case discoveredRoute:
		if len(m.raw[sectionDiscovered]) == 0 {
			return owner, true
		}
		items, err := makeDiscoveredEntries(m.raw[sectionDiscovered], m.providers)
		if err != nil {
			return owner, true
		}
		for _, item := range items {
			if sameWorkspaceEntity(owner, item) {
				return item, true
			}
		}
		return entry{}, false
	case physicalModel, comboModel:
		resource := sectionPhysical
		if _, ok := owner.payload.(comboModel); ok {
			resource = sectionComboModels
		}
		if len(m.raw[resource]) == 0 {
			return owner, true
		}
		catalog, err := m.modelClient().Build(workspaceRaw(m.raw, sectionDiscovered), workspaceRaw(m.raw, sectionPhysical), workspaceRaw(m.raw, sectionComboModels))
		if err != nil {
			return owner, true
		}
		items := catalog.Physical
		if resource == sectionComboModels {
			items = catalog.Combos
		}
		for _, item := range items {
			if sameWorkspaceEntity(owner, item) {
				return item, true
			}
		}
		return entry{}, false
	default:
		if current := m.dashboardEntry(); current != nil && sameWorkspaceEntity(owner, *current) {
			return *current, true
		}
		return owner, true
	}
	if len(raw) == 0 {
		return owner, true
	}
	items, err := makeEntries(method, raw, m.providers)
	if err != nil {
		return owner, true
	}
	for _, item := range items {
		if sameWorkspaceEntity(owner, item) {
			return item, true
		}
	}
	return entry{}, false
}

func (m *app) modelClient() modelWorkspaceClient {
	return modelWorkspaceClient{providers: m.providers, connections: workspaceRaw(m.raw, sectionConnections), standings: m.standings, last: &m.built}
}

func workspaceRaw(raw map[sectionID]json.RawMessage, key sectionID) json.RawMessage {
	if len(raw[key]) == 0 {
		return json.RawMessage(`[]`)
	}
	return raw[key]
}

func (m *app) reconcileWorkspace(w *mainWorkspace) {
	if w.splitDraft != nil {
		// The target intentionally does not exist until the fenced split. A
		// background inventory refresh must not replace this local review draft.
		m.buildWorkspace(w)
		return
	}
	live, exists := m.currentWorkspaceOwner(w.owner)
	w.unavailable = !exists
	if !exists {
		w.err = "owner removed; no actions will target another object"
		return
	}
	encoded, _ := json.Marshal(live.payload)
	if !bytes.Equal(encoded, w.base) {
		if w.dirty || w.busy {
			w.conflict = true
			w.err = "owner changed; discard/reload this draft before saving"
			return
		}
		w.owner = cloneWorkspaceOwner(live)
		w.base = encoded
		switch v := w.owner.payload.(type) {
		case physicalModel:
			w.physical = &v
		case comboModel:
			w.combo = &v
		}
	}
	m.buildWorkspace(w)
}

func (w *mainWorkspace) focusedList() *list.Model {
	if w.column == 1 {
		return &w.candidates
	}
	return &w.rows
}
func (w *mainWorkspace) selectedEntry() *entry {
	if w.leaf {
		return &w.owner
	}
	v, ok := w.focusedList().SelectedItem().(entry)
	if !ok {
		return nil
	}
	return &v
}

func (w *mainWorkspace) saveParams() (map[string]any, error) {
	if w.conflict || w.unavailable {
		return nil, fmt.Errorf("workspace owner is unavailable or changed")
	}
	var value any
	switch {
	case w.physical != nil:
		if len(w.physical.Sources) == 0 {
			return nil, fmt.Errorf("at least one source is required")
		}
		value = w.physical
	case w.combo != nil:
		if len(w.combo.Members) == 0 {
			return nil, fmt.Errorf("at least one member is required")
		}
		value = w.combo
	default:
		return nil, fmt.Errorf("this context has no model draft")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var params map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	err = decoder.Decode(&params)
	return params, err
}

func (m *app) stageWorkspaceMetadata(params map[string]any) error {
	w := m.workspace
	if w == nil || w.conflict || w.unavailable || w.busy {
		return fmt.Errorf("workspace changed; reopen the settings")
	}
	name, _ := params["name"].(string)
	exposed, ok := params["discoverable"].(bool)
	if !ok {
		return fmt.Errorf("missing model exposure setting")
	}
	switch {
	case w.physical != nil && name == w.physical.Name:
		policy, ok := params["policy"].(strategySpec)
		if !ok {
			return fmt.Errorf("missing source policy")
		}
		w.physical.Policy = policy
		w.physical.Discoverable = exposed
		w.physical.AllowCompatibleSources, _ = params["allowCompatibleSources"].(bool)
		w.physical.AllowDynamicSources, _ = params["allowDynamicSources"].(bool)
	case w.combo != nil && name == w.combo.Name:
		strategy, ok := params["strategy"].(strategySpec)
		if !ok {
			return fmt.Errorf("missing combo strategy")
		}
		w.combo.Strategy = strategy
		w.combo.Discoverable = exposed
	default:
		return fmt.Errorf("settings belong to a different model")
	}
	w.dirty = true
	m.form = nil
	m.mode = modeBrowse
	m.buildWorkspace(w)
	m.resize()
	m.status = "Settings staged · Ctrl+S saves all changes"
	return nil
}
