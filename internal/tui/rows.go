package tui

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/quota"
)

type providerNode struct {
	ID, Name, BaseURL, Protocol, DefinitionID, Prefix, ModelsPath, AuthMode string
	DefinitionContractVersion                                               uint64 `json:"definitionContractVersion"`
	Enabled                                                                 bool
}

type capability struct {
	State       string          `json:"state"`
	Formats     []string        `json:"formats,omitempty"`
	MaxItems    int             `json:"maxItems,omitempty"`
	Constraints json.RawMessage `json:"constraints,omitempty"`
}

type connection struct {
	ID, ProviderNodeID, Name, Email, CredentialType string
	Priority                                        int
	Enabled                                         bool
	NeedsSignIn                                     bool `json:"needsSignIn,omitempty"`
}

type catalogModel struct {
	ID, NodeID, Kind, ExternalID, DisplayName string
	Profile                                   map[string]capability `json:"profile,omitempty"`
	Limits                                    map[string]any        `json:"limits,omitempty"`
	ConnectionIDs                             []string              `json:"connectionIds,omitempty"`
}

type discoveredRoute struct {
	ID, ProviderNodeID, ProviderPrefix, Kind, ExternalID, DisplayName string
	Profile                                                           map[string]capability
	Limits                                                            map[string]any            `json:"limits,omitempty"`
	ConnectionAvailability                                            []connectionModelEvidence `json:"connectionAvailability,omitempty"`
	Enabled                                                           bool
	LastSeenAt                                                        string
}

type connectionModelEvidence struct {
	ConnectionID   string `json:"connectionId"`
	ConnectionName string `json:"connectionName"`
	Status         string `json:"status"`
	Source         string `json:"source,omitempty"`
	ObservedAt     string `json:"observedAt,omitempty"`
	Enabled        bool   `json:"enabled"`
}

type routeReference struct {
	RouteID  string           `json:"routeId"`
	Fidelity string           `json:"fidelity,omitempty"`
	Evidence []map[string]any `json:"evidence,omitempty"`
}
type modelReference struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Weight int    `json:"weight,omitempty"`
}
type strategySpec struct {
	Ref    extensions.Ref `json:"ref"`
	Config map[string]any `json:"config,omitempty"`
}

type physicalModel struct {
	ID                     string                `json:"id,omitempty"`
	Name                   string                `json:"name"`
	Identity               map[string]any        `json:"identity,omitempty"`
	Sources                []routeReference      `json:"sources"`
	Policy                 strategySpec          `json:"policy"`
	LossPolicy             kernel.LossPolicy     `json:"lossPolicy"`
	Profile                map[string]capability `json:"profile,omitempty"`
	Limits                 map[string]any        `json:"limits,omitempty"`
	Projection             map[string]any        `json:"projection,omitempty"`
	Reasoning              map[string]any        `json:"reasoning,omitempty"`
	Discoverable           bool                  `json:"discoverable"`
	Enabled                bool                  `json:"enabled"`
	AllowCompatibleSources bool                  `json:"allowCompatibleSources,omitempty"`
	AllowDynamicSources    bool                  `json:"allowDynamicSources,omitempty"`
}

type comboModel struct {
	ID           string            `json:"id,omitempty"`
	Name         string            `json:"name"`
	Members      []modelReference  `json:"members"`
	Strategy     strategySpec      `json:"strategy"`
	LossPolicy   kernel.LossPolicy `json:"lossPolicy"`
	Discoverable bool              `json:"discoverable"`
	Enabled      bool              `json:"enabled"`
	Reasoning    map[string]any    `json:"reasoning,omitempty"`
}

type routeHealth struct {
	Lane          string         `json:"lane"`
	OperationRef  extensions.Ref `json:"operationRef"`
	Failures      int
	Successes     int
	Invalid       bool
	CooldownUntil time.Time
	LastError     string
	LastCause     string
	LastScope     string
	LastEvidence  string
	Confidence    float64
	LastAttempt   time.Time
	LastSuccess   time.Time
}

type routeHealthView struct {
	routeHealth
	Operations     []routeHealth `json:"operations"`
	Authentication []routeHealth `json:"authentication"`
}

type quotaSnapshot struct {
	OperationRef   extensions.Ref `json:"operationRef"`
	ProviderNodeID string
	ConnectionID   string
	ModelRef       string
	WindowName     string
	Used           float64
	Limit          *float64
	Remaining      *float64
	ResetAt        *time.Time
	Source         string
	Authority      string    `json:"authority"`
	ObservedAt     time.Time `json:"observedAt"`
	RoutingEffect  string    `json:"routingEffect,omitempty"`
}

type usageRecord struct {
	ID                                                                           int64
	Timestamp, LogicalModel, ProviderNodeID, ExternalModel, ConnectionID, Status string
	LatencyMS, InputTokens, OutputTokens                                         *int64
	CachedReadTokens, CachedWriteTokens, ReasoningTokens                         *int64
	EstimatedCost                                                                *float64
	RequestClass, SessionID                                                      string
	TTFTMS                                                                       *int64
	OutputTokensPerSecond                                                        *float64
	AccountingIssues                                                             []kernel.UsageIssue              `json:"accountingIssues,omitempty"`
	CompatibilityPlan                                                            *kernel.CompatibilityPlanSummary `json:"compatibilityPlan,omitempty"`
}

type logRecord struct {
	At         time.Time `json:"at"`
	Level      string    `json:"level"`
	Message    string    `json:"message"`
	RequestID  string    `json:"requestId,omitempty"`
	Method     string    `json:"method,omitempty"`
	Path       string    `json:"path,omitempty"`
	Status     int       `json:"status,omitempty"`
	DurationMS int64     `json:"durationMs,omitempty"`
	Bytes      int64     `json:"bytes,omitempty"`
	Model      string    `json:"model,omitempty"`
	Operation  string    `json:"operation,omitempty"`
}

type entry struct {
	inUse                                 bool // exposed or referenced by a Combo
	key, title, summary, detail, parentID string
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
}

func (e entry) memberReference() modelReference {
	id := e.modelRef
	switch model := e.payload.(type) {
	case physicalModel:
		id = modelIdentity(model.ID, id)
	case comboModel:
		id = modelIdentity(model.ID, id)
	}
	return modelReference{Kind: e.modelKind, ID: id}
}

func modelIdentity(id, name string) string {
	if id != "" {
		return id
	}
	return name
}

func (c modelWorkspaceClient) Build(discoveredJSON, physicalJSON, comboJSON json.RawMessage) (modelWorkspace, error) {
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
		members := make([]string, 0, len(value.Sources))
		var sources []string
		unresolved := 0
		for _, source := range value.Sources {
			if route, ok := routes[source.RouteID]; ok {
				label := route.title
				sources = append(sources, route.summary)
				if !route.payload.(discoveredRoute).hasAvailableAccount() {
					unresolved++
				}
				if source.Fidelity != "" {
					label += " [" + source.Fidelity + "]"
				}
				if len(source.Evidence) > 0 {
					label += " {" + evidenceSummary(source.Evidence) + "}"
				}
				members = append(members, label+"\n    "+route.summary)
			} else {
				unresolved++
				members = append(members, "Missing route "+source.RouteID)
			}
		}
		visibility := "hidden from /models"
		if value.Discoverable {
			visibility = "exposed in /models"
		}
		status := fmt.Sprintf("%s · %d routes · %s", value.Policy.Ref.ID, len(value.Sources), visibility)
		if unresolved > 0 {
			status += fmt.Sprintf(" · %d unresolved", unresolved)
		}
		if len(value.Sources) == 0 {
			status += " · no sources"
		}
		limits := physicalLimits(value)
		summary := status + " · " + strings.ReplaceAll(limits, "\n", " · ")
		if len(sources) > 0 {
			summary += " · " + strings.Join(sources, " / ")
		}
		detail := fmt.Sprintf("Physical model  %s\n%s\n%s\n\nOrdered sources\n  %s\n\nSource policy %s\nCapabilities %s\nEnabled      %t\nReasoning    %s\nReferenced by %s\n\nEffective projection\n%s", value.Name, status, limits, strings.Join(members, "\n  ↓  "), value.Policy.Ref.Key(), capabilitySummary(value.Profile), value.Enabled, pretty(value.Reasoning), strings.Join(physicalUsers[value.Name], ", "), pretty(value.Projection))
		physical = append(physical, entry{key: value.Name, title: value.Name, summary: summary, detail: detail, modelRef: value.Name, modelKind: "physical", publicName: value.Name, exposed: value.Discoverable, inUse: value.Discoverable || len(physicalUsers[value.Name]) > 0, payload: value})
	}
	for _, value := range comboModels {
		members := make([]string, 0, len(value.Members))
		for _, member := range value.Members {
			label := member.Kind + ":" + modelIdentity(names[modelReferenceKey(member)], member.ID)
			if value.Strategy.Ref.ID == "weighted-fallback" {
				weight := member.Weight
				if weight < 1 {
					weight = 1
				}
				label += fmt.Sprintf(" (weight %d)", weight)
			}
			members = append(members, label)
		}
		visibility := "hidden from /models"
		if value.Discoverable {
			visibility = "exposed in /models"
		}
		detail := fmt.Sprintf("Combo model\n\nName       %s\nStrategy   %s\nExposure   %s\nEnabled    %t\nReasoning  %s\n\nOrdered members\n  %s", value.Name, value.Strategy.Ref.Key(), visibility, value.Enabled, pretty(value.Reasoning), strings.Join(members, "\n  ↓  "))
		combos = append(combos, entry{key: value.Name, title: value.Name, summary: fmt.Sprintf("%s · %d members · %s", value.Strategy.Ref.ID, len(value.Members), visibility), detail: detail, modelRef: value.Name, modelKind: "combo", publicName: value.Name, exposed: value.Discoverable, payload: value})
	}
	for index := range discovered {
		if route, ok := discovered[index].payload.(discoveredRoute); ok {
			discovered[index].detail += "\nPhysical models\n" + strings.Join(routePhysical[route.ID], ", ")
		}
	}
	sort.Slice(physical, func(i, j int) bool { return physical[i].title < physical[j].title })
	sort.Slice(combos, func(i, j int) bool { return combos[i].title < combos[j].title })
	return modelWorkspace{Discovered: discovered, Physical: physical, Combos: combos}, nil
}

func (route discoveredRoute) hasAvailableAccount() bool {
	return route.Enabled && slices.ContainsFunc(route.ConnectionAvailability, connectionEvidenceAllowsRoute)
}

func tokenSummary(limits map[string]any) string {
	size := func(key string) string {
		if n, ok := limits[key].(float64); ok && n > 0 {
			return fmt.Sprintf("%.0f", n)
		}
		return "unknown"
	}
	return "context " + size("maxTotalTokens") + " · output " + size("maxOutputTokens") + " · input " + size("maxInputTokens")
}

func physicalLimits(value physicalModel) string {
	guaranteed, _ := value.Projection["guaranteedLimits"].(map[string]any)
	available, _ := value.Projection["availableLimits"].(map[string]any)
	if guaranteed == nil && available == nil {
		return "Declared · " + tokenSummary(value.Limits)
	}
	return "Guaranteed · " + tokenSummary(guaranteed) + "\nAvailable · " + tokenSummary(available)
}

func effortSummary(profile map[string]capability) string {
	reasoning := profile[kernel.CapabilityReasoning]
	if reasoning.State == "unsupported" {
		return "unsupported"
	}
	if reasoning.State != "native" {
		return "unknown"
	}
	var constraints struct {
		Supported *bool    `json:"supported"`
		Effort    []string `json:"effort"`
	}
	if json.Unmarshal(reasoning.Constraints, &constraints) != nil {
		return "unknown"
	}
	if constraints.Supported != nil && !*constraints.Supported {
		return "unsupported"
	}
	if len(constraints.Effort) == 0 {
		return "unknown"
	}
	return strings.Join(constraints.Effort, ", ")
}

func capabilitySummary(value map[string]capability) string {
	var declared []string
	for name, item := range value {
		state := item.State
		if state == "" {
			state = "unknown"
		}
		declared = append(declared, name+"="+state)
	}
	sort.Strings(declared)
	if len(declared) == 0 {
		return "not declared"
	}
	return strings.Join(declared, ", ")
}

func evidenceSummary(items []map[string]any) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		source, _ := item["source"].(string)
		note, _ := item["note"].(string)
		if source != "" && note != "" {
			parts = append(parts, source+": "+note)
		} else if source != "" {
			parts = append(parts, source)
		}
	}
	return strings.Join(parts, "; ")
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
		return []entry{{key: "daemon", title: "Daemon", summary: value.Status, detail: daemonStatusDetail(value), payload: value}}, nil
	case "providers.list":
		var values []providerNode
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			state := "enabled"
			if !value.Enabled {
				state = "disabled"
			}
			detail := fmt.Sprintf("Provider\n\nName       %s\nPrefix     %s\nProtocol   %s\nEndpoint   %s\nModels     %s\nDefinition %s@%d\nAuth       %s\nState      %s\n\nNode ID\n%s", value.Name, value.Prefix, value.Protocol, value.BaseURL, value.ModelsPath, value.DefinitionID, value.DefinitionContractVersion, value.AuthMode, state, value.ID)
			entries = append(entries, entry{key: value.ID, title: value.Name, summary: fmt.Sprintf("%s  ·  %s  ·  %s", value.Prefix, value.Protocol, state), detail: detail, parentID: value.ID, payload: value})
		}
		return entries, nil
	case "connections.list":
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
			state := "enabled"
			if !value.Enabled {
				state = "disabled"
			}
			detail := fmt.Sprintf("Connection\n\nName       %s\nProvider   %s\nCredential %s\nPriority   %d\nState      %s\nEmail      %s\n\nConnection ID\n%s\n\nProvider node ID\n%s\n\nSecret material is never shown here.", value.Name, providerName, value.CredentialType, value.Priority, state, value.Email, value.ID, value.ProviderNodeID)
			title := value.Name
			if value.NeedsSignIn {
				title += " · not signed in"
			}
			entries = append(entries, entry{key: value.ID, title: title, summary: fmt.Sprintf("%s  ·  %s  ·  priority %d", providerName, value.CredentialType, value.Priority), detail: detail, parentID: value.ProviderNodeID, payload: value})
		}
		return entries, nil
	case "models.list":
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
			nodeName := nameByNode[value.NodeID]
			caps := capabilitySummary(value.Profile)
			detail := fmt.Sprintf("Model catalog entry\n\nModel       %s\nProvider    %s\nKind        %s\nCapabilities %s\n\nCatalog ID\n%s\n\nProvider node ID\n%s\n\nUpstream model ID\n%s\n\nAssigned connections\n%s", physical, nodeName, value.Kind, caps, value.ID, value.NodeID, value.ExternalID, strings.Join(value.ConnectionIDs, "\n"))
			entries = append(entries, entry{key: value.ID, title: physical, summary: fmt.Sprintf("%s  ·  %s  ·  %s", nodeName, value.Kind, caps), detail: detail, parentID: value.NodeID, routeRef: physical, payload: value})
		}
		return entries, nil
	case "health.list":
		var values map[string]routeHealthView
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for routeID, value := range values {
			state := "healthy"
			if value.Invalid {
				state = "invalid"
			} else if !value.CooldownUntil.IsZero() {
				state = "cooldown until " + value.CooldownUntil.Format(time.RFC3339)
			}
			detail := fmt.Sprintf("Route health\n\nState      %s\nFailures   %d\nSuccesses  %d\nCause      %s\nScope      %s\nEvidence   %s\nConfidence %.2f\nLast error\n%s\n\nInternal route ID\n%s", state, value.Failures, value.Successes, value.LastCause, value.LastScope, value.LastEvidence, value.Confidence, value.LastError, routeID)
			if len(value.Operations) > 0 {
				detail += "\n\nOperation health"
				for _, operation := range value.Operations {
					status := "healthy"
					if operation.Invalid {
						status = "invalid"
					} else if operation.CooldownUntil.After(time.Now()) {
						status = "cooldown until " + operation.CooldownUntil.Format(time.RFC3339)
					}
					detail += fmt.Sprintf("\n%s · %s · %s · %d failures", operation.OperationRef.Key(), status, operation.LastCause, operation.Failures)
				}
			}
			if len(value.Authentication) > 0 {
				detail += "\n\nAuthentication health (credential epoch)"
				for _, authentication := range value.Authentication {
					status := "healthy"
					if authentication.Invalid {
						status = "invalid"
					} else if authentication.CooldownUntil.After(time.Now()) {
						status = "cooldown until " + authentication.CooldownUntil.Format(time.RFC3339)
					}
					detail += fmt.Sprintf("\n%s · %s · %s · %d failures", authentication.LastScope, status, authentication.LastCause, authentication.Failures)
				}
			}
			entries = append(entries, entry{key: routeID, title: state, summary: fmt.Sprintf("%s · %d failures", value.LastCause, value.Failures), detail: detail, payload: value})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
		return entries, nil
	case "quota.list":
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
			name := value.ModelRef
			if name == "" {
				name = value.WindowName
			}
			remaining := "unknown"
			if value.Remaining != nil {
				remaining = fmt.Sprintf("%.0f remaining", *value.Remaining)
			}
			reset := "unknown"
			if value.ResetAt != nil {
				reset = value.ResetAt.Format(time.RFC3339)
			}
			observed := "unknown"
			if !value.ObservedAt.IsZero() {
				observed = value.ObservedAt.Format(time.RFC3339)
			}
			routingEffect := value.RoutingEffect
			if routingEffect == "" {
				routingEffect = "enforce"
			}
			if routingEffect == "observe" {
				remaining += " · observe only"
			}
			detail := fmt.Sprintf("Quota\n\nModel      %s\nWindow     %s\nUsed       %.2f\nRemaining  %s\nRouting    %s\nReset      %s\nAuthority  %s\nObserved   %s\nSource     %s\n\nProvider node ID\n%s\nConnection ID\n%s", value.ModelRef, value.WindowName, value.Used, remaining, routingEffect, reset, value.Authority, observed, value.Source, value.ProviderNodeID, value.ConnectionID)
			if value.OperationRef.ID != "" {
				detail += "\n\nOperation\n" + value.OperationRef.Key()
				name += " · " + value.OperationRef.Key()
			}
			identity := quota.Identity{Provider: value.ProviderNodeID, Connection: value.ConnectionID, Model: value.ModelRef, Window: value.WindowName, Operation: value.OperationRef}
			key, err := identity.MarshalText()
			if err != nil {
				return nil, err
			}
			entries = append(entries, entry{key: string(key), title: name, summary: remaining, detail: detail, parentID: value.ProviderNodeID, payload: value})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
		return entries, nil
	case "usage.list":
		var values []usageRecord
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			session := value.SessionID
			if session == "" {
				session = "none"
			}
			detail := fmt.Sprintf("Usage event\n\nModel      %s\nProvider   %s\nExternal   %s\nConnection %s\nStatus     %s\nClass      %s\nSession    %s\nLatency    %s\nTTFT       %s\nThroughput %s\nTokens     %s in / %s out\nCached     %s read / %s write\nReasoning  %s\nCost       %s\nTimestamp  %s", value.LogicalModel, providerLabel(value.ProviderNodeID, knownProviders), value.ExternalModel, value.ConnectionID, value.Status, requestClassLabel(value.RequestClass), session, formatInt64(value.LatencyMS, " ms"), formatInt64(value.TTFTMS, " ms"), formatFloat64(value.OutputTokensPerSecond, " tok/s", 2), formatInt64(value.InputTokens, ""), formatInt64(value.OutputTokens, ""), formatInt64(value.CachedReadTokens, ""), formatInt64(value.CachedWriteTokens, ""), formatInt64(value.ReasoningTokens, ""), formatFloat64(value.EstimatedCost, "", 6), localTime(value.Timestamp))
			if len(value.AccountingIssues) > 0 {
				detail += "\n\nAccounting incomplete"
				for _, issue := range value.AccountingIssues {
					detail += fmt.Sprintf("\n  %q", issue.Code)
				}
			}
			if value.CompatibilityPlan != nil {
				detail += "\n\nCompatibility  " + string(value.CompatibilityPlan.Fidelity)
				for _, mapping := range value.CompatibilityPlan.Mappings {
					detail += fmt.Sprintf("\n  %-24s %s", mapping.Facet, mapping.Disposition)
				}
				for _, step := range value.CompatibilityPlan.RequestTransformSteps {
					detail += fmt.Sprintf("\n  request transform  %s@%d (%s)", step.TransformRef.ID, step.TransformRef.ContractVersion, step.Scope.Kind)
				}
				for _, step := range value.CompatibilityPlan.ResponseTransformSteps {
					detail += fmt.Sprintf("\n  response transform %s@%d (%s)", step.TransformRef.ID, step.TransformRef.ContractVersion, step.Scope.Kind)
				}
				for _, transfer := range value.CompatibilityPlan.ArtifactTransfers {
					detail += fmt.Sprintf("\n  artifact transfer  %s → %s", transfer.TypeRef.ID, transfer.TargetProvider.ID)
				}
				for _, output := range value.CompatibilityPlan.ArtifactOutputs {
					detail += fmt.Sprintf("\n  artifact output    %s · %s · %d–%d", output.Role, output.TypeRef.ID, output.MinCount, output.MaxCount)
				}
				for _, failure := range value.CompatibilityPlan.TransformFailures {
					detail += fmt.Sprintf("\n  transform failure  %s · %s · %s", failure.BindingID, failure.Mode, failure.Reason)
				}
			}
			entries = append(entries, entry{key: fmt.Sprintf("%d", value.ID), title: value.LogicalModel, summary: fmt.Sprintf("%s · %s", value.Status, formatInt64(value.LatencyMS, " ms")), detail: detail, payload: value})
		}
		return entries, nil
	case "logs.list":
		var values []logRecord
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for index, value := range values {
			detail := fmt.Sprintf("%s [%s]\n\n%s", value.At.Format(time.RFC3339), value.Level, value.Message)
			title, summary := value.Level, value.Message
			if value.RequestID != "" {
				detail += fmt.Sprintf("\n\nRequest    %s\nMethod     %s\nPath       %s\nStatus     %d\nDuration   %d ms\nBytes      %d\nModel      %s\nOperation  %s", value.RequestID, value.Method, value.Path, value.Status, value.DurationMS, value.Bytes, value.Model, value.Operation)
				title = fmt.Sprintf("%d %s %s", value.Status, value.Method, value.Path)
				summary = fmt.Sprintf("%s · %d ms · %s", value.Model, value.DurationMS, value.RequestID)
			}
			entries = append(entries, entry{key: fmt.Sprintf("%d", index), title: title, summary: summary, detail: detail, payload: value})
		}
		return entries, nil
	case "transform_bindings.list":
		var values []kernel.TransformBinding
		if err := decode(&values); err != nil {
			return nil, err
		}
		entries := make([]entry, 0, len(values))
		for _, value := range values {
			scope := string(value.Scope.Kind)
			if value.Scope.ID != "" {
				scope += ":" + value.Scope.ID
			}
			state := "enabled"
			if !value.Enabled {
				state = "disabled"
			}
			options := "{}"
			if len(value.Options) > 0 {
				var formatted any
				if json.Unmarshal(value.Options, &formatted) == nil {
					options = indentedJSON(formatted)
				}
			}
			detail := fmt.Sprintf("Transform binding\n\nID          %s\nTransform   %s\nScope       %s\nOrder       %d\nState       %s\nFailure     %s\nOptions\n%s", value.ID, value.TransformRef.Key(), scope, value.Order, state, value.FailureMode, options)
			entries = append(entries, entry{key: value.ID, title: value.ID, summary: fmt.Sprintf("%s · %s · %s", value.TransformRef.ID, scope, state), detail: detail, payload: value})
		}
		return entries, nil
	case "extensions.catalog":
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
			if descriptor.Ref.Kind != kernel.RequestTransformKind && descriptor.Ref.Kind != kernel.ResponseTransformKind {
				continue
			}
			options := "none"
			if descriptor.OptionsSchemaRef != nil {
				options = descriptor.OptionsSchemaRef.Key()
				if schema, ok := schemas[*descriptor.OptionsSchemaRef]; ok {
					var document struct {
						Properties map[string]json.RawMessage `json:"properties"`
						Required   []string                   `json:"required"`
					}
					if json.Unmarshal(schema.Document, &document) == nil && len(document.Properties) > 0 {
						names := make([]string, 0, len(document.Properties))
						for name := range document.Properties {
							names = append(names, name)
						}
						sort.Strings(names)
						options += "\nOptions:"
						for _, name := range names {
							var field struct {
								Type        string `json:"type"`
								Description string `json:"description"`
							}
							_ = json.Unmarshal(document.Properties[name], &field)
							marker := ""
							if slices.Contains(document.Required, name) {
								marker = " required"
							}
							options += fmt.Sprintf("\n  %s · %s%s", name, field.Type, marker)
							if field.Description != "" {
								options += " — " + field.Description
							}
						}
					}
				}
			}
			failureModes := "fail_closed"
			if len(descriptor.FailureModes) > 0 {
				failureModes += " | " + strings.Join(descriptor.FailureModes, " | ")
			}
			detail := fmt.Sprintf("%s\n\n%s\n\nContract    %s\nVersion     %s\nEffects     %s\nFailure mode %s\nOptions     %s\nResource    input %d · output %d · buffer %d · deadline %d ms", descriptor.DisplayName, descriptor.Description, descriptor.Ref.Key(), descriptor.ImplementationVersion, strings.Join(descriptor.LifecycleCapabilities, ", "), failureModes, options, descriptor.ResourceBounds.MaxInputBytes, descriptor.ResourceBounds.MaxOutputBytes, descriptor.ResourceBounds.MaxBufferedBytes, descriptor.ResourceBounds.DeadlineMillis)
			entries = append(entries, entry{key: descriptor.Ref.Key(), title: descriptor.DisplayName, summary: fmt.Sprintf("%s · v%d", descriptor.Ref.Kind, descriptor.Ref.ContractVersion), detail: detail, filterValue: descriptor.DisplayName + " " + descriptor.Ref.Key() + " " + descriptor.Description, payload: descriptor})
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported TUI resource %q", method)
	}
}

func formatInt64(value *int64, suffix string) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprintf("%d%s", *value, suffix)
}

func formatFloat64(value *float64, suffix string, precision int) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.*f%s", precision, *value, suffix)
}

// indentedJSON shows options in the form their editor accepts.
func indentedJSON(value any) string {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

func findTransformDescriptor(raw json.RawMessage, ref extensions.Ref) (extensions.Descriptor, bool) {
	var catalog extensions.CatalogView
	if json.Unmarshal(raw, &catalog) != nil {
		return extensions.Descriptor{}, false
	}
	for _, descriptor := range catalog.Descriptors {
		if descriptor.Ref == ref && (ref.Kind == kernel.RequestTransformKind || ref.Kind == kernel.ResponseTransformKind) {
			return descriptor, true
		}
	}
	return extensions.Descriptor{}, false
}

func makeConnectionEntries(providerJSON, connectionJSON json.RawMessage, knownProviders []providerNode) ([]entry, error) {
	providers, err := makeEntries("providers.list", providerJSON, knownProviders)
	if err != nil {
		return nil, err
	}
	connections, err := makeEntries("connections.list", connectionJSON, knownProviders)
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
	items, err := makeEntries("models.list", catalogJSON, knownProviders)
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
		name := value.ProviderPrefix + "/" + value.ExternalID
		provider := providerNames[value.ProviderNodeID]
		if provider == "" {
			provider = value.ProviderPrefix
		}
		if provider == "" {
			provider = "unknown provider"
		}
		availability := "unknown (not yet checked per connection)"
		var accounts []string
		if value.Kind == "custom" {
			availability = "unassigned to connections"
		}
		if len(value.ConnectionAvailability) > 0 {
			states := make([]string, 0, len(value.ConnectionAvailability))
			for _, evidence := range value.ConnectionAvailability {
				label := evidence.ConnectionName
				if label == "" {
					label = evidence.ConnectionID
				}
				if label == "" {
					label = "unknown account"
				}
				if priority, ok := priorities[evidence.ConnectionID]; ok {
					label += fmt.Sprintf(" (priority %d)", priority)
				}
				status := evidence.Status
				if status == "" {
					status = "unknown"
				}
				state := label + "=" + status
				if !evidence.Enabled {
					state += " (disabled)"
				}
				accounts = append(accounts, state)
				if evidence.Source != "" {
					state += " via " + evidence.Source
				}
				if evidence.ObservedAt != "" {
					state += " @ " + evidence.ObservedAt
				}
				states = append(states, state)
			}
			availability = strings.Join(states, ", ")
		}
		accountSummary := strings.Join(accounts, ", ")
		if accountSummary == "" {
			accountSummary = availability
		}
		if !value.hasAvailableAccount() {
			accountSummary = "unresolved · " + accountSummary
		}
		if !value.Enabled {
			accountSummary = "disabled route · " + accountSummary
		}
		metadata := "efforts " + effortSummary(value.Profile) + " · " + tokenSummary(value.Limits)
		summary := provider + " · " + accountSummary + " · " + metadata
		detail := fmt.Sprintf("Discovered provider route\n\nProvider     %s\nPrefix       %s\nUpstream ID  %s\nKind         %s\nEnabled      %t\nRoute ID     %s\nConnection entitlement %s\n%s\nCapabilities %s", provider, value.ProviderPrefix, value.ExternalID, value.Kind, value.Enabled, value.ID, availability, metadata, capabilitySummary(value.Profile))
		items = append(items, entry{key: value.ID, title: name, summary: summary, detail: detail, parentID: value.ProviderNodeID, routeRef: name, modelRef: "", kind: "source", payload: value})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].title < items[j].title })
	return items, nil
}

func makeRuntimeEntries(healthJSON, quotaJSON json.RawMessage, providers []providerNode) ([]entry, error) {
	health, err := makeEntries("health.list", healthJSON, providers)
	if err != nil {
		return nil, err
	}
	quotaItems, err := makeEntries("quota.list", quotaJSON, providers)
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
