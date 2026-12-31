package controlplane

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

type Loader struct {
	Store      store.SnapshotRepository
	Bindings   map[string]provider.RuntimeBinding
	Strategies *kernel.StrategyCatalog
}

func (l Loader) LoadSnapshot(version uint64) (kernel.Snapshot, error) {
	if l.Store == nil {
		return kernel.Snapshot{}, fmt.Errorf("store is required")
	}
	strategies := l.Strategies
	if strategies == nil {
		var err error
		strategies, err = kernel.NewBuiltinStrategyCatalog()
		if err != nil {
			return kernel.Snapshot{}, fmt.Errorf("build builtin strategy catalog: %w", err)
		}
	}
	routeRows, err := l.Store.Routes()
	if err != nil {
		return kernel.Snapshot{}, err
	}
	catalogRows, err := l.Store.DiscoveredRoutes("")
	if err != nil {
		return kernel.Snapshot{}, err
	}
	physicalRows, err := l.Store.PhysicalModels()
	if err != nil {
		return kernel.Snapshot{}, err
	}
	typedComboRows, err := l.Store.ComboModels()
	if err != nil {
		return kernel.Snapshot{}, err
	}
	transformBindings, err := l.Store.TransformBindings()
	if err != nil {
		return kernel.Snapshot{}, err
	}
	lossCeiling, _, err := l.Store.CompatibilityLossCeiling()
	if err != nil {
		return kernel.Snapshot{}, err
	}

	priorities := map[string]int{}
	input := kernel.SnapshotInput{RouteGroups: map[string][]string{}, TransformBindings: transformBindings, LossCeiling: lossCeiling}
	// Catalog identity must outlive current connection entitlement. A Physical
	// model may legitimately reference a discovered route before its account is
	// tested; represent that route group as empty until positive evidence adds
	// executable connection variants. Otherwise a failed entitlement state
	// makes snapshot publication fail and can block the very refresh that would
	// establish availability.
	for _, row := range catalogRows {
		if row.ID != "" {
			input.RouteGroups[row.ID] = []string{}
		}
	}
	for _, row := range routeRows {
		modelsBinding := l.Bindings[provider.RuntimeBindingKey(row.DefinitionRef(), provider.OperationModels)]
		values, err := strategies.Extensions().BindModelExecutionValues(extensions.ModelExecutionObservation{Values: row.ExecutionData, DefinitionFingerprint: row.ExecutionFingerprint}, modelsBinding.DefinitionFingerprint)
		if err != nil {
			return kernel.Snapshot{}, fmt.Errorf("route model execution contract unavailable: %w", err)
		}
		row.ExecutionData = values
		protocol := kernel.Protocol(row.Protocol)
		definitionRef := row.DefinitionRef()
		routeBindings, authMode, err := resolveRouteRuntime(l.Bindings, definitionRef, protocol, row.CredentialType)
		if err != nil {
			return kernel.Snapshot{}, err
		}
		var binding provider.RuntimeBinding
		operationBindings := make(map[normalize.Operation]kernel.RouteOperationBinding, len(routeBindings))
		if len(routeBindings) > 0 {
			binding = routeBindings[0]
			for _, routeBinding := range routeBindings {
				if routeBinding.TaskRef.ID != "" {
					operation := normalize.Operation(routeBinding.TaskRef.ID)
					operationBinding := operationBindings[operation]
					if operationBinding.ContractVersion != 0 && operationBinding.ContractVersion != routeBinding.TaskRef.ContractVersion {
						return kernel.Snapshot{}, fmt.Errorf("provider %q binds operation %q at mixed contract versions", row.DefinitionID, routeBinding.TaskRef.ID)
					}
					operationBinding.ContractVersion = routeBinding.TaskRef.ContractVersion
					operationBinding.AdapterIDs = append(operationBinding.AdapterIDs, routeBinding.AdapterID)
					if routeBinding.Idempotency != (kernel.IdempotencyPolicy{}) {
						if operationBinding.Idempotency == nil {
							operationBinding.Idempotency = make(map[string]kernel.IdempotencyPolicy)
						}
						operationBinding.Idempotency[routeBinding.AdapterID] = routeBinding.Idempotency
					}
					if operationBinding.ErrorClassifierRef.ID == "" {
						operationBinding.ErrorClassifierRef = routeBinding.ErrorClassifierRef
						operationBinding.UsageSourceRef = routeBinding.UsageSourceRef
						operationBinding.UsageOptions = routeBinding.UsageOptions
						operationBinding.SessionStoreRef = routeBinding.SessionStoreRef
					}
					operationBindings[operation] = operationBinding
				}
			}
		}
		quotaBinding := l.Bindings[provider.RuntimeBindingKey(definitionRef, provider.OperationQuota)]
		providerGeneration := combineHealthGeneration(row.ProviderGeneration, binding.DefinitionRef.Key(), binding.ErrorClassifierRef.Key(), authMode.FlowID, binding.DefinitionFingerprint)
		priorities[row.ID] = row.Priority
		input.Routes = append(input.Routes, kernel.Route{ID: row.ID, Priority: row.Priority, NodeID: row.NodeID, DefinitionID: row.DefinitionID, DefinitionRef: binding.DefinitionRef, AuthFlowID: authMode.FlowID, CredentialPresentation: authMode.Presentation, CredentialRecovery: authMode.Recovery, DisplayPrefix: row.Prefix, ExternalModel: row.ExternalModel, Protocol: protocol, OperationBindings: operationBindings, ErrorClassifierRef: binding.ErrorClassifierRef, QuotaSourceRef: quotaBinding.QuotaSourceRef, QuotaEndpointRef: quotaBinding.EndpointRef, QuotaTransportRef: quotaBinding.TransportRef, QuotaEndpointOptions: quotaBinding.EndpointOptions, QuotaWindowName: quotaBinding.QuotaWindowName, UsageSourceRef: binding.UsageSourceRef, UsageOptions: binding.UsageOptions, SessionStoreRef: binding.SessionStoreRef, Profile: row.Profile, Limits: row.Limits, Enabled: row.Enabled, BaseURL: row.BaseURL, CredentialID: row.CredentialID, CredentialType: row.CredentialType, HealthGeneration: kernel.RouteHealthGeneration{Provider: providerGeneration, Connection: row.ConnectionGeneration, Credential: row.CredentialGeneration, Model: row.ModelGeneration}})
		input.Routes[len(input.Routes)-1].ExecutionData = row.ExecutionData
		baseID := row.ID
		if at := strings.IndexByte(baseID, '@'); at >= 0 {
			baseID = baseID[:at]
		}
		input.RouteGroups[baseID] = append(input.RouteGroups[baseID], row.ID)
	}
	for _, row := range physicalRows {
		definition, stickyLimit, err := strategies.Resolve(row.Policy.Ref, row.Policy.Config)
		if err != nil {
			return kernel.Snapshot{}, fmt.Errorf("physical model %q: %w", row.Name, err)
		}
		strategyConfig, err := json.Marshal(row.Policy.Config)
		if err != nil {
			return kernel.Snapshot{}, fmt.Errorf("physical model %q strategy config: %w", row.Name, err)
		}
		if row.Policy.Config == nil {
			strategyConfig = json.RawMessage(`{}`)
		}
		nodeID := row.ID
		if nodeID == "" {
			return kernel.Snapshot{}, fmt.Errorf("physical model %q is missing its stable ID", row.Name)
		}
		node := kernel.ModelNode{ID: nodeID, Kind: kernel.ModelPhysical, Strategy: definition.Runtime, StrategyRef: row.Policy.Ref, StrategyConfig: strategyConfig, StickyLimit: stickyLimit, Identity: row.Identity, Reasoning: row.Reasoning, LossPolicy: row.LossPolicy, AllowCompatibleSources: row.AllowCompatibleSources, AllowDynamicSources: row.AllowDynamicSources}
		for _, source := range row.Sources {
			member := kernel.MemberRef{Kind: kernel.MemberRouteGroup, ID: source.RouteID, Fidelity: source.Fidelity, Evidence: source.Evidence}
			if node.Strategy == kernel.StrategyPriorityFallback {
				for _, id := range input.RouteGroups[source.RouteID] {
					account := member
					account.Kind, account.ID, account.Priority = kernel.MemberRoute, id, priorities[id]
					node.Members = append(node.Members, account)
				}
				continue
			}
			node.Members = append(node.Members, member)
		}
		input.Nodes = append(input.Nodes, node)
		if row.Discoverable {
			input.PublicModels = append(input.PublicModels, kernel.PublicModel{Name: row.Name, TargetRef: nodeID, OwnedBy: "gobroom"})
		}
	}
	for _, row := range typedComboRows {
		definition, stickyLimit, err := strategies.Resolve(row.Strategy.Ref, row.Strategy.Config)
		if err != nil {
			return kernel.Snapshot{}, fmt.Errorf("combo model %q: %w", row.Name, err)
		}
		strategyConfig, err := json.Marshal(row.Strategy.Config)
		if err != nil {
			return kernel.Snapshot{}, fmt.Errorf("combo model %q strategy config: %w", row.Name, err)
		}
		if row.Strategy.Config == nil {
			strategyConfig = json.RawMessage(`{}`)
		}
		nodeID := row.ID
		if nodeID == "" {
			return kernel.Snapshot{}, fmt.Errorf("combo model %q is missing its stable ID", row.Name)
		}
		node := kernel.ModelNode{ID: nodeID, Kind: kernel.ModelCombo, Strategy: definition.Runtime, StrategyRef: row.Strategy.Ref, StrategyConfig: strategyConfig, StickyLimit: stickyLimit, Reasoning: row.Reasoning, LossPolicy: row.LossPolicy}
		for _, member := range row.Members {
			node.Members = append(node.Members, kernel.MemberRef{Kind: kernel.MemberModel, ID: member.ID, Weight: member.Weight})
		}
		input.Nodes = append(input.Nodes, node)
		if row.Discoverable {
			input.PublicModels = append(input.PublicModels, kernel.PublicModel{Name: row.Name, TargetRef: nodeID, OwnedBy: "gobroom"})
		}
	}
	input.TransformBindings, err = resolveModelScopes(input.TransformBindings, physicalRows, typedComboRows)
	if err != nil {
		return kernel.Snapshot{}, err
	}
	return kernel.BuildSnapshot(input, version)
}

// resolveModelScopes maps model-scoped transform bindings onto graph node IDs.
// Operators address models by name or stable ID, while execution matches scopes
// by stable ID only; an untranslated name would silently disable the transform.
// Bindings for models that do not exist yet are kept and stay inert.
func resolveModelScopes(bindings []kernel.TransformBinding, physical []store.PhysicalModel, combos []store.ComboModel) ([]kernel.TransformBinding, error) {
	ids := make(map[string]bool, len(physical)+len(combos))
	byName := make(map[string][]string, len(physical)+len(combos))
	for _, model := range physical {
		ids[model.ID] = true
		byName[model.Name] = append(byName[model.Name], model.ID)
	}
	for _, model := range combos {
		ids[model.ID] = true
		byName[model.Name] = append(byName[model.Name], model.ID)
	}
	resolved := append([]kernel.TransformBinding(nil), bindings...)
	for index := range resolved {
		scope := &resolved[index].Scope
		if scope.Kind != kernel.TransformScopeModel || ids[scope.ID] {
			continue
		}
		switch matches := byName[scope.ID]; len(matches) {
		case 0:
		case 1:
			scope.ID = matches[0]
		default:
			return nil, fmt.Errorf("transform binding %q: model name %q is ambiguous; use its stable ID", resolved[index].ID, scope.ID)
		}
	}
	return resolved, nil
}

func combineHealthGeneration(parts ...string) string {
	hasher := sha256.New()
	for _, part := range parts {
		var length [8]byte
		for index := range length {
			length[index] = byte(uint64(len(part)) >> (8 * index))
		}
		_, _ = hasher.Write(length[:])
		_, _ = hasher.Write([]byte(part))
	}
	return hex.EncodeToString(hasher.Sum(nil))
}
