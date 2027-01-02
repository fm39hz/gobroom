package tui

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

// Short names for the wire types this package renders.
type (
	providerNode            = control.Provider
	capability              = control.Capability
	connection              = control.ConnectionView
	catalogModel            = control.Model
	discoveredRoute         = control.DiscoveredRoute
	connectionModelEvidence = control.ConnectionModelEvidence
	routeReference          = control.RouteReference
	modelReference          = control.ModelReference
	strategySpec            = control.StrategySpec
	physicalModel           = control.PhysicalModel
	comboModel              = control.ComboModel
	quotaSnapshot           = control.QuotaSnapshot
	usageRecord             = control.UsageRecord
	logRecord               = control.LogRecord
)

type entry struct {
	inUse                                 bool // exposed or referenced by a Combo
	pinned                                bool
	mark                                  string // before the title, such as a score
	key, title, summary, detail, parentID string
	styled                                string // detail with its styles; empty when it has none
	filterValue                           string
	routeRef                              string
	modelRef                              string
	modelKind                             string
	publicName                            string
	kind                                  string
	exposed                               bool
	payload                               any
}

// modelWorkspace is the typed TUI-facing boundary over the daemon's separate
// discovered-route, physical-model and combo-model RPC contracts.
type modelWorkspace struct {
	Discovered []entry
	Physical   []entry
	Combos     []entry
}

type modelWorkspaceClient struct {
	providers   []providerNode
	connections json.RawMessage
	standings   standings
	last        *builtWorkspace // the previous result, when the owner keeps one
}

// builtWorkspace remembers one Build. A catalog has over a thousand rows and a
// single key press asks for it several times, while its inputs change only when
// a response arrives.
type builtWorkspace struct {
	inputs [4]json.RawMessage
	nodes  []providerNode
	epoch  int
	choice modelChoice
	result modelWorkspace
}

// sameSlice reports whether two slices are the same memory. Responses replace
// a slice as a whole and never write into it.
func sameSlice[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func (b *builtWorkspace) holds(inputs [4]json.RawMessage, c modelWorkspaceClient) bool {
	for index := range inputs {
		if b.inputs[index] == nil || !sameSlice(b.inputs[index], inputs[index]) {
			return false
		}
	}
	return sameSlice(b.nodes, c.providers) && b.epoch == c.standings.epoch && b.choice == c.standings.choice
}

func (e entry) memberReference() modelReference {
	id := e.modelRef
	switch model := e.payload.(type) {
	case physicalModel:
		id = modelIdentity(model.ID, id)
	case comboModel:
		id = modelIdentity(model.ID, id)
	}
	return modelReference{Kind: control.ModelReferenceKind(e.modelKind), ID: id}
}

func modelIdentity(id, name string) string {
	if id != "" {
		return id
	}
	return name
}

// Build returns rows that callers may reorder, and edit one by one, but whose
// payloads are shared.
func (c modelWorkspaceClient) Build(discoveredJSON, physicalJSON, comboJSON json.RawMessage) (modelWorkspace, error) {
	if c.last == nil {
		return c.build(discoveredJSON, physicalJSON, comboJSON)
	}
	inputs := [4]json.RawMessage{discoveredJSON, physicalJSON, comboJSON, c.connections}
	if !c.last.holds(inputs, c) {
		result, err := c.build(discoveredJSON, physicalJSON, comboJSON)
		if err != nil {
			return modelWorkspace{}, err
		}
		*c.last = builtWorkspace{inputs: inputs, nodes: c.providers, epoch: c.standings.epoch, choice: c.standings.choice, result: result}
	}
	built := c.last.result
	return modelWorkspace{Discovered: slices.Clone(built.Discovered), Physical: slices.Clone(built.Physical), Combos: slices.Clone(built.Combos)}, nil
}

func (c modelWorkspaceClient) build(discoveredJSON, physicalJSON, comboJSON json.RawMessage) (modelWorkspace, error) {
	discovered, err := makeDiscoveredEntries(discoveredJSON, c.providers, c.connections)
	if err != nil {
		return modelWorkspace{}, err
	}
	var physicalModels []physicalModel
	if err := json.Unmarshal(physicalJSON, &physicalModels); err != nil {
		return modelWorkspace{}, fmt.Errorf("decode physical models: %w", err)
	}
	var comboModels []comboModel
	if err := json.Unmarshal(comboJSON, &comboModels); err != nil {
		return modelWorkspace{}, fmt.Errorf("decode combo models: %w", err)
	}
	routes := make(map[string]entry, len(discovered))
	for _, row := range discovered {
		if route, ok := row.payload.(discoveredRoute); ok {
			routes[route.ID] = row
		}
	}
	physical, combos := make([]entry, 0, len(physicalModels)), make([]entry, 0, len(comboModels))
	routePhysical := map[string][]string{}
	physicalUsers := map[string][]string{}
	names := map[string]string{}
	for _, value := range physicalModels {
		names[modelReferenceKey(modelReference{Kind: "physical", ID: value.ID})] = value.Name
	}
	for _, value := range comboModels {
		names[modelReferenceKey(modelReference{Kind: "combo", ID: value.ID})] = value.Name
	}
	for _, value := range physicalModels {
		for _, source := range value.Sources {
			routePhysical[source.RouteID] = append(routePhysical[source.RouteID], value.Name)
		}
	}
	for _, value := range comboModels {
		for _, member := range value.Members {
			if member.Kind == "physical" {
				name := modelIdentity(names[modelReferenceKey(member)], member.ID)
				physicalUsers[name] = append(physicalUsers[name], value.Name)
			}
		}
	}
	for _, value := range physicalModels {
		physical = append(physical, physicalEntry(value, routes, physicalUsers[value.Name], c.providers, c.standings))
	}
	for _, value := range comboModels {
		combos = append(combos, comboEntry(value, names))
	}
	for index := range discovered {
		if route, ok := discovered[index].payload.(discoveredRoute); ok {
			if models := routePhysical[route.ID]; len(models) > 0 {
				discovered[index].note("Serves", strings.Join(models, ", "))
			}
		}
	}
	c.standings.sort(physical)
	sort.Slice(combos, func(i, j int) bool { return combos[i].title < combos[j].title })
	return modelWorkspace{Discovered: discovered, Physical: physical, Combos: combos}, nil
}

func hasAvailableAccount(route discoveredRoute) bool {
	return route.Enabled && slices.ContainsFunc(route.ConnectionAvailability, connectionEvidenceAllowsRoute)
}

func effortSummary(profile map[string]capability) string {
	reasoning := profile[control.CapabilityReasoning]
	if reasoning.State == "unsupported" {
		return ""
	}
	if reasoning.State != "native" {
		return ""
	}
	var constraints struct {
		Supported *bool    `json:"supported"`
		Effort    []string `json:"effort"`
	}
	if json.Unmarshal(reasoning.Constraints, &constraints) != nil {
		return ""
	}
	if constraints.Supported != nil && !*constraints.Supported {
		return ""
	}
	if len(constraints.Effort) == 0 {
		return ""
	}
	return strings.Join(constraints.Effort, ", ")
}

func (e entry) FilterValue() string {
	if e.filterValue != "" {
		return e.filterValue
	}
	// The first line is the name; contextFilter ranks it above everything else.
	return e.title + "\n" + strings.Join([]string{e.summary, e.detail, e.key, e.parentID}, " ")
}

func makeEntries(method string, raw json.RawMessage, knownProviders []providerNode) ([]entry, error) {
	decode := func(dst any) error { return json.Unmarshal(raw, dst) }
	switch method {
	case "status":
		var value daemonStatus
		if err := decode(&value); err != nil {
			return nil, err
		}
		item := entry{key: "daemon", title: "Daemon", summary: value.Status, payload: value}
		item.show(daemonStatusReport(value))
		return []entry{item}, nil
	case control.ProvidersList.Name():
		var values []providerNode
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			entries = append(entries, providerEntry(value))
		}
		return entries, nil
	case control.ConnectionsList.Name():
		var values []connection
		if err := decode(&values); err != nil {
			return nil, err
		}
		providerNames := make(map[string]string, len(knownProviders))
		for _, node := range knownProviders {
			providerNames[node.ID] = node.Name
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			providerName := providerNames[value.ProviderNodeID]
			if providerName == "" {
				providerName = value.ProviderNodeID
			}
			entries = append(entries, connectionEntry(value, providerName))
		}
		return entries, nil
	case control.ModelsList.Name():
		var values []catalogModel
		if err := decode(&values); err != nil {
			return nil, err
		}
		prefixByNode := make(map[string]string, len(knownProviders))
		nameByNode := make(map[string]string, len(knownProviders))
		for _, node := range knownProviders {
			prefixByNode[node.ID], nameByNode[node.ID] = node.Prefix, node.Name
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			physical := value.DisplayName
			if value.ExternalID != "" {
				physical = value.ExternalID
			}
			prefix := prefixByNode[value.NodeID]
			if prefix != "" {
				physical = prefix + "/" + strings.TrimPrefix(physical, prefix+"/")
			}
			entries = append(entries, catalogModelEntry(value, physical, nameByNode[value.NodeID]))
		}
		return entries, nil
	case control.HealthList.Name():
		var values map[string]control.RouteHealthView
		if err := decode(&values); err != nil {
			return nil, err
		}
		return healthEntries(values, knownProviders), nil
	case control.QuotaList.Name():
		var values []quotaSnapshot
		if err := decode(&values); err != nil {
			var byKey map[string]quotaSnapshot
			if mapErr := decode(&byKey); mapErr != nil {
				return nil, err
			}
			values = make([]quotaSnapshot, 0, len(byKey))
			for _, value := range byKey {
				values = append(values, value)
			}
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			item, err := quotaEntry(value, knownProviders)
			if err != nil {
				return nil, err
			}
			entries = append(entries, item)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
		return entries, nil
	case control.UsageList.Name():
		var values []usageRecord
		if err := decode(&values); err != nil {
			return nil, err
		}
		return usageEntries(values, knownProviders), nil
	case control.LogsList.Name():
		var values []logRecord
		if err := decode(&values); err != nil {
			return nil, err
		}
		return logEntries(values), nil
	case control.TransformBindingsList.Name():
		var values []control.TransformBinding
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			entries = append(entries, transformBindingEntry(value))
		}
		return entries, nil
	case control.ExtensionsCatalog.Name():
		var catalog extensions.CatalogView
		if err := decode(&catalog); err != nil {
			return nil, err
		}
		schemas := make(map[extensions.Ref]extensions.Schema, len(catalog.Schemas))
		for _, schema := range catalog.Schemas {
			schemas[schema.Ref] = schema
		}
		entries := make([]entry, 0)
		for _, descriptor := range catalog.Descriptors {
			if descriptor.Ref.Kind != control.RequestTransformKind && descriptor.Ref.Kind != control.ResponseTransformKind {
				continue
			}
			entries = append(entries, transformEntry(descriptor, schemas))
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported TUI resource %q", method)
	}
}

func findTransformDescriptor(raw json.RawMessage, ref extensions.Ref) (extensions.Descriptor, bool) {
	var catalog extensions.CatalogView
	if json.Unmarshal(raw, &catalog) != nil {
		return extensions.Descriptor{}, false
	}
	for _, descriptor := range catalog.Descriptors {
		if descriptor.Ref == ref && (ref.Kind == control.RequestTransformKind || ref.Kind == control.ResponseTransformKind) {
			return descriptor, true
		}
	}
	return extensions.Descriptor{}, false
}

func makeConnectionEntries(providerJSON, connectionJSON json.RawMessage, knownProviders []providerNode) ([]entry, error) {
	providers, err := makeEntries(control.ProvidersList.Name(), providerJSON, knownProviders)
	if err != nil {
		return nil, err
	}
	connections, err := makeEntries(control.ConnectionsList.Name(), connectionJSON, knownProviders)
	if err != nil {
		return nil, err
	}
	for index := range providers {
		providers[index].kind = "provider"
		providers[index].title = "Provider · " + providers[index].title
	}
	for index := range connections {
		connections[index].kind = "connection"
		connections[index].title = "Key · " + connections[index].title
	}
	result := append(providers, connections...)
	return result, nil
}

func makeSourceEntries(catalogJSON json.RawMessage, knownProviders []providerNode) ([]entry, error) {
	items, err := makeEntries(control.ModelsList.Name(), catalogJSON, knownProviders)
	if err != nil {
		return nil, err
	}
	for index := range items {
		items[index].kind = "source"
	}
	return items, nil
}

func makeDiscoveredEntries(raw json.RawMessage, knownProviders []providerNode, connectionJSON ...json.RawMessage) ([]entry, error) {
	var values []discoveredRoute
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	providerNames := make(map[string]string, len(knownProviders))
	for _, provider := range knownProviders {
		providerNames[provider.ID] = provider.Name
	}
	priorities := map[string]int{}
	if len(connectionJSON) > 0 {
		var accounts []connection
		if json.Unmarshal(connectionJSON[0], &accounts) == nil {
			for _, account := range accounts {
				priorities[account.ID] = account.Priority
			}
		}
	}
	items := make([]entry, 0, len(values))
	for _, value := range values {
		provider := providerNames[value.ProviderNodeID]
		if provider == "" {
			provider = value.ProviderPrefix
		}
		if provider == "" {
			provider = "unknown provider"
		}
		items = append(items, discoveredEntry(value, provider, priorities))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].title < items[j].title })
	return items, nil
}

func makeRuntimeEntries(healthJSON, quotaJSON json.RawMessage, providers []providerNode) ([]entry, error) {
	health, err := makeEntries(control.HealthList.Name(), healthJSON, providers)
	if err != nil {
		return nil, err
	}
	quotaItems, err := makeEntries(control.QuotaList.Name(), quotaJSON, providers)
	if err != nil {
		return nil, err
	}
	for index := range health {
		health[index].kind = "health"
		health[index].title = "Health · " + health[index].title
	}
	for index := range quotaItems {
		quotaItems[index].kind = "quota"
		quotaItems[index].title = "Quota · " + quotaItems[index].title
	}
	result := append(health, quotaItems...)
	return result, nil
}
