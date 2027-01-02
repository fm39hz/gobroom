package controlplane

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/modelgraph"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

type ConfigBundle struct {
	Version                       int                            `json:"version"`
	Dependencies                  extensions.DependencyLock      `json:"dependencies"`
	Network                       *netpolicy.Requirements        `json:"network,omitempty"`
	LossCeiling                   *kernel.LossPolicyCeiling      `json:"compatibilityLossCeiling,omitempty"`
	ProviderDefinitions           []provider.ProviderDefinition  `json:"providerDefinitions,omitempty"`
	ExternalProviderDefinitions   []ExternalProviderDefinition   `json:"externalProviderDefinitions,omitempty"`
	UnresolvedProviderDefinitions []UnresolvedProviderDefinition `json:"unresolvedProviderDefinitions,omitempty"`
	Providers                     []store.ProviderNode           `json:"providers"`
	Connections                   []store.ConnectionRecord       `json:"connections"`
	Models                        []store.Model                  `json:"models"`
	Physical                      []store.PhysicalModel          `json:"physicalModels"`
	Combos                        []store.ComboModel             `json:"comboModels"`
	TransformBindings             []kernel.TransformBinding      `json:"transformBindings"`
}

// UnresolvedProviderDefinition marks a provider setup record that is not yet
// backed by an installed manifest. It is exportable only while no model route
// references that provider; active dependencies remain fail-closed.
type UnresolvedProviderDefinition struct {
	ProviderNodeID string         `json:"providerNodeId"`
	DefinitionRef  extensions.Ref `json:"definitionRef"`
	Reason         string         `json:"reason"`
}

// ExternalProviderDefinition pins an installed manifest whose opaque or
// potentially sensitive configuration prevents embedding it in a bundle.
type ExternalProviderDefinition struct {
	ProviderNodeID string         `json:"providerNodeId"`
	DefinitionRef  extensions.Ref `json:"definitionRef"`
	Reason         string         `json:"reason"`
}

type BundleDiff struct {
	ProvidersAdded             int      `json:"providersAdded"`
	ProvidersRemoved           int      `json:"providersRemoved"`
	ConnectionsAdded           int      `json:"connectionsAdded"`
	ConnectionsRemoved         int      `json:"connectionsRemoved"`
	ModelsAdded                int      `json:"modelsAdded"`
	ModelsRemoved              int      `json:"modelsRemoved"`
	PhysicalAdded              int      `json:"physicalAdded"`
	PhysicalRemoved            int      `json:"physicalRemoved"`
	CombosAdded                int      `json:"combosAdded"`
	CombosRemoved              int      `json:"combosRemoved"`
	TransformBindingsAdded     int      `json:"transformBindingsAdded"`
	TransformBindingsRemoved   int      `json:"transformBindingsRemoved"`
	TransformBindingsChanged   int      `json:"transformBindingsChanged"`
	LossCeilingChanged         bool     `json:"lossCeilingChanged"`
	ExternalProvidersChanged   bool     `json:"externalProviderDefinitionsChanged"`
	UnresolvedProvidersChanged bool     `json:"unresolvedProvidersChanged"`
	NetworkChanged             bool     `json:"networkChanged"`
	Changes                    []string `json:"changes"`
}

func ExportBundle(s *store.Store, catalog *extensions.Snapshot) (ConfigBundle, error) {
	providers, err := s.ProviderNodes()
	if err != nil {
		return ConfigBundle{}, err
	}
	connections, err := s.Connections("")
	if err != nil {
		return ConfigBundle{}, err
	}
	models, err := s.Models()
	if err != nil {
		return ConfigBundle{}, err
	}
	catalogRows, err := s.DiscoveredRoutes("")
	if err != nil {
		return ConfigBundle{}, err
	}
	physical, err := s.PhysicalModels()
	if err != nil {
		return ConfigBundle{}, err
	}
	combos, err := s.ComboModels()
	if err != nil {
		return ConfigBundle{}, err
	}
	transformBindings, err := s.TransformBindings()
	if err != nil {
		return ConfigBundle{}, err
	}
	lossCeiling, configured, err := s.CompatibilityLossCeiling()
	if err != nil {
		return ConfigBundle{}, err
	}
	network, err := s.NetworkConfig(context.Background())
	if err != nil {
		return ConfigBundle{}, err
	}
	bundle := ConfigBundle{Version: 10, Providers: providers, Connections: connections, Models: models, Physical: physical, Combos: combos, TransformBindings: transformBindings}
	requirements := network.Requirements()
	if len(requirements.Assignments) > 0 {
		bundle.Network = &requirements
		if err := validateBundleNetwork(bundle); err != nil {
			return ConfigBundle{}, err
		}
	}
	if catalog != nil {
		providerDefinitions := make(map[extensions.Ref]provider.ProviderDefinition)
		for _, item := range providers {
			if item.DefinitionID == "" {
				continue
			}
			ref := item.DefinitionRef()
			if _, installed := catalog.Descriptor(ref); installed {
				_, implementation, bindErr := catalog.Bind(ref, nil)
				if bindErr != nil {
					return ConfigBundle{}, fmt.Errorf("bind provider definition %q for bundle: %w", ref.Key(), bindErr)
				}
				definition, ok := implementation.(provider.ProviderDefinition)
				if !ok {
					return ConfigBundle{}, fmt.Errorf("provider definition %q has unexpected implementation type %T", ref.Key(), implementation)
				}
				if portable, reason := provider.ProviderDefinitionPortable(definition); portable {
					if current, exists := providerDefinitions[ref]; exists && !provider.SameProviderDefinition(current, definition) {
						return ConfigBundle{}, fmt.Errorf("provider definition %q has conflicting portable bindings", ref.Key())
					}
					providerDefinitions[ref] = definition
				} else {
					bundle.ExternalProviderDefinitions = append(bundle.ExternalProviderDefinitions, ExternalProviderDefinition{
						ProviderNodeID: item.ID, DefinitionRef: ref, Reason: reason,
					})
				}
				continue
			}
			if bundleProviderHasModels(bundle, item.ID) || bundleProviderHasPhysicalSources(bundle.Physical, catalogRows, item.ID) {
				continue
			}
			bundle.UnresolvedProviderDefinitions = append(bundle.UnresolvedProviderDefinitions, UnresolvedProviderDefinition{
				ProviderNodeID: item.ID,
				DefinitionRef:  ref,
				Reason:         "provider definition is not installed and has no model routes",
			})
		}
		for _, definition := range providerDefinitions {
			bundle.ProviderDefinitions = append(bundle.ProviderDefinitions, definition)
		}
		sort.Slice(bundle.ProviderDefinitions, func(i, j int) bool {
			left, right := bundle.ProviderDefinitions[i], bundle.ProviderDefinitions[j]
			if left.ID == right.ID {
				return left.ContractVersion < right.ContractVersion
			}
			return left.ID < right.ID
		})
	}
	if configured {
		bundle.LossCeiling = &lossCeiling
	}
	roots := bundleDependencyRoots(bundle)
	if catalog == nil {
		if len(roots) > 0 {
			return ConfigBundle{}, fmt.Errorf("extension catalog is required to export dependencies")
		}
		bundle.Dependencies = extensions.DependencyLock{Version: extensions.DependencyLockVersion}
	} else {
		bundle.Dependencies, err = catalog.LockDependencies(roots)
		if err != nil {
			return ConfigBundle{}, fmt.Errorf("lock bundle extension dependencies: %w", err)
		}
	}
	return bundle, nil
}

func ValidateBundle(bundle ConfigBundle) error {
	if bundle.Version != 10 {
		return fmt.Errorf("unsupported config bundle version %d", bundle.Version)
	}
	if bundle.Dependencies.Version != extensions.DependencyLockVersion {
		return fmt.Errorf("unsupported or missing extension dependency lock version %d", bundle.Dependencies.Version)
	}
	if err := validateBundleNetwork(bundle); err != nil {
		return err
	}
	if !sameExtensionRefs(bundle.Dependencies.Roots, bundleDependencyRoots(bundle)) {
		return fmt.Errorf("extension dependency lock roots do not match bundle contents")
	}
	if bundle.LossCeiling != nil {
		if bundle.LossCeiling.IsEmpty() {
			return fmt.Errorf("empty compatibility loss ceiling must be omitted")
		}
		if err := kernel.ValidateLossPolicyCeiling(*bundle.LossCeiling); err != nil {
			return fmt.Errorf("compatibility loss ceiling: %w", err)
		}
	}
	if err := validateUnresolvedProviderDefinitions(bundle); err != nil {
		return err
	}
	if err := validatePortableProviderDefinitions(bundle); err != nil {
		return err
	}
	if err := validateExternalProviderDefinitions(bundle); err != nil {
		return err
	}
	for _, physical := range bundle.Physical {
		if err := kernel.ValidateLossPolicy(physical.LossPolicy); err != nil {
			return fmt.Errorf("physical model %q loss policy: %w", physical.Name, err)
		}
		if err := validateStrategyReference(physical.Policy.Ref); err != nil {
			return fmt.Errorf("physical model %q strategy: %w", physical.Name, err)
		}
	}
	for _, combo := range bundle.Combos {
		if err := kernel.ValidateLossPolicy(combo.LossPolicy); err != nil {
			return fmt.Errorf("combo model %q loss policy: %w", combo.Name, err)
		}
		if err := validateStrategyReference(combo.Strategy.Ref); err != nil {
			return fmt.Errorf("combo model %q strategy: %w", combo.Name, err)
		}
	}
	transformBindingIDs := map[string]bool{}
	for _, binding := range bundle.TransformBindings {
		if err := kernel.ValidateTransformBinding(binding); err != nil {
			return err
		}
		if transformBindingIDs[binding.ID] {
			return fmt.Errorf("duplicate transform binding %q", binding.ID)
		}
		transformBindingIDs[binding.ID] = true
	}
	providers := map[string]bool{}
	for _, item := range bundle.Providers {
		if item.ID == "" {
			return fmt.Errorf("provider ID is required")
		}
		if item.DefinitionID != "" && item.DefinitionContractVersion == 0 {
			return fmt.Errorf("provider %q requires an exact provider-definition contract version", item.ID)
		}
		if providers[item.ID] {
			return fmt.Errorf("duplicate provider %q", item.ID)
		}
		providers[item.ID] = true
	}
	connections := map[string]string{}
	for _, item := range bundle.Connections {
		if item.ID == "" || !providers[item.ProviderNodeID] {
			return fmt.Errorf("connection %q references unknown provider", item.ID)
		}
		if _, exists := connections[item.ID]; exists {
			return fmt.Errorf("duplicate connection %q", item.ID)
		}
		connections[item.ID] = item.ProviderNodeID
	}
	models := map[string]bool{}
	customIdentities := map[string]string{}
	for _, item := range bundle.Models {
		if item.ID == "" {
			return fmt.Errorf("model ID is required")
		}
		if models[item.ID] {
			return fmt.Errorf("duplicate model %q", item.ID)
		}
		models[item.ID] = true
		if len(item.ConnectionIDs) != len(item.ConnectionAssignments) {
			return fmt.Errorf("model %q connection ID list does not match typed connection assignments", item.ID)
		}
		connectionAssignments := make(map[string]store.ModelAssignmentSource, len(item.ConnectionAssignments))
		for _, assignment := range item.ConnectionAssignments {
			if assignment.ConnectionID == "" {
				return fmt.Errorf("model %q has an empty connection assignment", item.ID)
			}
			if _, duplicate := connectionAssignments[assignment.ConnectionID]; duplicate {
				return fmt.Errorf("model %q assigns a connection more than once", item.ID)
			}
			connectionAssignments[assignment.ConnectionID] = assignment.Source
		}
		seenConnectionIDs := map[string]bool{}
		for _, connectionID := range item.ConnectionIDs {
			if seenConnectionIDs[connectionID] {
				return fmt.Errorf("model %q repeats connection ID %q", item.ID, connectionID)
			}
			seenConnectionIDs[connectionID] = true
			if _, exists := connectionAssignments[connectionID]; !exists {
				return fmt.Errorf("model %q connection IDs and typed assignments differ", item.ID)
			}
		}
		if item.Kind == "custom" {
			if item.NodeID == "" || !providers[item.NodeID] || item.ExternalID == "" || len(item.ConnectionIDs) == 0 {
				return fmt.Errorf("custom model %q requires a provider, exact upstream ID and at least one connection assignment", item.ID)
			}
			identityKey := item.NodeID + "\x00" + item.ExternalID
			if existingID, exists := customIdentities[identityKey]; exists {
				return fmt.Errorf("custom model %q duplicates upstream identity already assigned to catalog ID %q", item.ID, existingID)
			}
			customIdentities[identityKey] = item.ID
			seen := map[string]bool{}
			for _, assignment := range item.ConnectionAssignments {
				connectionID := assignment.ConnectionID
				if assignment.Source != store.ModelAssignmentUser {
					return fmt.Errorf("custom model %q has unsupported assignment source %q", item.ID, assignment.Source)
				}
				if seen[connectionID] || connections[connectionID] != item.NodeID {
					return fmt.Errorf("custom model %q connection %q is duplicated or belongs to another provider", item.ID, connectionID)
				}
				seen[connectionID] = true
			}
		} else if len(item.ConnectionIDs) > 0 {
			if item.Kind != "discovered" || item.NodeID == "" || !providers[item.NodeID] || item.ExternalID == "" {
				return fmt.Errorf("non-custom model %q may carry connection assignments only for a static provider catalog", item.ID)
			}
			seen := map[string]bool{}
			for _, assignment := range item.ConnectionAssignments {
				connectionID := assignment.ConnectionID
				if assignment.Source != store.ModelAssignmentStaticCatalog {
					return fmt.Errorf("discovered model %q has unsupported assignment source %q", item.ID, assignment.Source)
				}
				if seen[connectionID] || connections[connectionID] != item.NodeID {
					return fmt.Errorf("static catalog model %q connection %q is duplicated or belongs to another provider", item.ID, connectionID)
				}
				seen[connectionID] = true
			}
		}
	}
	physical := map[string]bool{}
	for _, item := range bundle.Physical {
		if item.Name == "" {
			return fmt.Errorf("physical model name is required")
		}
		if physical[item.Name] {
			return fmt.Errorf("duplicate physical model %q", item.Name)
		}
		physical[item.Name] = true
		if item.ID != "" {
			physical[item.ID] = true
		}
		for _, source := range item.Sources {
			if !models[source.RouteID] {
				return fmt.Errorf("physical %q references unknown route %q", item.Name, source.RouteID)
			}
			switch source.Fidelity {
			case "", "exact", "alias", "compatible", "dynamic", "unknown":
			default:
				return fmt.Errorf("physical %q has invalid fidelity %q", item.Name, source.Fidelity)
			}
			if source.Fidelity == "alias" && len(source.Evidence) == 0 {
				return fmt.Errorf("physical %q alias source %q needs evidence", item.Name, source.RouteID)
			}
		}
	}
	combos := map[string]store.ComboModel{}
	for _, item := range bundle.Combos {
		if item.Name == "" {
			return fmt.Errorf("combo model name is required")
		}
		if _, exists := combos[item.Name]; exists {
			return fmt.Errorf("duplicate combo %q", item.Name)
		}
		combos[item.Name] = item
		if item.ID != "" {
			combos[item.ID] = item
		}
		for _, member := range item.Members {
			if member.Kind == store.PhysicalReference && !physical[member.ID] {
				return fmt.Errorf("combo %q references unknown physical %q", item.Name, member.ID)
			}
			if member.Kind == store.ComboReference && member.ID == "" {
				return fmt.Errorf("combo %q has empty combo reference", item.Name)
			}
			if member.Kind != store.ComboReference && member.Kind != store.PhysicalReference {
				return fmt.Errorf("combo %q has invalid member kind %q", item.Name, member.Kind)
			}
		}
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if visiting[name] {
			return fmt.Errorf("combo graph cycle at %q", name)
		}
		if visited[name] {
			return nil
		}
		item, ok := combos[name]
		if !ok {
			return fmt.Errorf("combo references unknown combo %q", name)
		}
		visiting[name] = true
		for _, member := range item.Members {
			if member.Kind == store.ComboReference {
				if err := visit(member.ID); err != nil {
					return err
				}
			}
		}
		delete(visiting, name)
		visited[name] = true
		return nil
	}
	for name := range combos {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// validateBundleNetwork checks portable requirements only. Private schemas and
// runtime plans are validated by the host against its installed configuration.
// Rejected values are never included in diagnostics.
func validateBundleNetwork(bundle ConfigBundle) error {
	if bundle.Network == nil {
		return nil
	}
	requirements := bundle.Network
	const maxBytes = 1 << 20
	if len(requirements.Profiles) > 1024 || len(requirements.Assignments) > 65536 {
		return errors.New("bundle network requirements exceed their entry limit")
	}
	knownConnections := make(map[string]bool, len(bundle.Connections))
	for _, connection := range bundle.Connections {
		knownConnections[connection.ID] = true
	}
	profiles := make(map[string]bool, len(requirements.Profiles))
	total := 0
	for _, profile := range requirements.Profiles {
		if !bundleNetworkID(profile.ID) || profiles[profile.ID] {
			return errors.New("bundle network requirements contain invalid or duplicate profile IDs")
		}
		ref := profile.Transport
		if ref.Kind != netpolicy.NetworkTransportKind || ref.Validate() != nil || ref.ID != strings.TrimSpace(ref.ID) || !utf8.ValidString(ref.ID) {
			return errors.New("bundle network profile requires an exact network transport reference")
		}
		for _, size := range []int{len(profile.ID), len(ref.Kind), len(ref.ID)} {
			if size > maxBytes-total {
				return errors.New("bundle network requirements exceed 1 MiB")
			}
			total += size
		}
		profiles[profile.ID] = true
	}
	used := make(map[string]bool, len(profiles))
	for connectionID, profileID := range requirements.Assignments {
		if !bundleNetworkID(connectionID) || !bundleNetworkID(profileID) {
			return errors.New("bundle network assignments require trimmed IDs of at most 128 bytes")
		}
		if !knownConnections[connectionID] || !profiles[profileID] {
			return errors.New("bundle network assignment references an unavailable connection or profile requirement")
		}
		total += len(connectionID) + len(profileID)
		if total > maxBytes {
			return errors.New("bundle network requirements exceed 1 MiB")
		}
		used[profileID] = true
	}
	if len(used) != len(profiles) {
		return errors.New("bundle network requirements contain unreferenced profiles")
	}
	encoded, err := json.Marshal(requirements)
	if err != nil || len(encoded) > maxBytes {
		return errors.New("bundle network requirements exceed 1 MiB or cannot be encoded")
	}
	return nil
}

func bundleNetworkID(id string) bool {
	return id != "" && len(id) <= 128 && id == strings.TrimSpace(id) && utf8.ValidString(id) && !strings.ContainsAny(id, "\x00\r\n")
}

func ValidateBundleWithStrategies(bundle ConfigBundle, strategies *kernel.StrategyCatalog) error {
	if err := ValidateBundle(bundle); err != nil {
		return err
	}
	if strategies == nil {
		return fmt.Errorf("strategy catalog is unavailable")
	}
	if err := strategies.Extensions().ValidateDependencyLock(bundle.Dependencies); err != nil {
		return fmt.Errorf("validate extension dependency lock: %w", err)
	}
	for _, binding := range bundle.TransformBindings {
		descriptor, exists := strategies.Extensions().Descriptor(binding.TransformRef)
		if !exists {
			return fmt.Errorf("transform binding %q references missing descriptor %q", binding.ID, binding.TransformRef.Key())
		}
		if err := kernel.ValidateTransformBindingFailureMode(binding, descriptor.FailureModes); err != nil {
			return err
		}
	}
	for _, definition := range bundle.ProviderDefinitions {
		ref := provider.ProviderDefinitionRef(definition.ID, definition.ContractVersion)
		_, implementation, err := strategies.Extensions().Bind(ref, nil)
		if err != nil {
			return fmt.Errorf("bind portable provider definition %q: %w", ref.Key(), err)
		}
		registered, ok := implementation.(provider.ProviderDefinition)
		if !ok || !provider.SameProviderDefinition(registered, definition) {
			return fmt.Errorf("portable provider definition %q does not match its pinned runtime descriptor", ref.Key())
		}
	}
	for _, physical := range bundle.Physical {
		if err := strategies.Validate(physical.Policy.Ref, physical.Policy.Config); err != nil {
			return fmt.Errorf("physical model %q strategy: %w", physical.Name, err)
		}
	}
	for _, combo := range bundle.Combos {
		if err := strategies.Validate(combo.Strategy.Ref, combo.Strategy.Config); err != nil {
			return fmt.Errorf("combo model %q strategy: %w", combo.Name, err)
		}
	}
	return nil
}

func bundleDependencyRoots(bundle ConfigBundle) []extensions.Ref {
	roots := make([]extensions.Ref, 0, len(bundle.Providers)+len(bundle.Physical)+len(bundle.Combos)+len(bundle.TransformBindings))
	unresolved := make(map[string]bool, len(bundle.UnresolvedProviderDefinitions))
	for _, item := range bundle.UnresolvedProviderDefinitions {
		unresolved[item.ProviderNodeID] = true
	}
	for _, item := range bundle.Providers {
		if item.DefinitionID != "" && !unresolved[item.ID] {
			roots = append(roots, item.DefinitionRef())
		}
	}
	for _, definition := range bundle.ProviderDefinitions {
		roots = append(roots, provider.ProviderDefinitionRef(definition.ID, definition.ContractVersion))
	}
	for _, item := range bundle.Physical {
		roots = append(roots, item.Policy.Ref)
	}
	for _, item := range bundle.Combos {
		roots = append(roots, item.Strategy.Ref)
	}
	for _, item := range bundle.TransformBindings {
		roots = append(roots, item.TransformRef)
	}
	if bundle.Network != nil {
		for _, profile := range bundle.Network.Profiles {
			roots = append(roots, profile.Transport)
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].Key() < roots[j].Key() })
	result := roots[:0]
	for _, root := range roots {
		if len(result) == 0 || result[len(result)-1] != root {
			result = append(result, root)
		}
	}
	return result
}

func validatePortableProviderDefinitions(bundle ConfigBundle) error {
	definitions := make(map[extensions.Ref]bool, len(bundle.ProviderDefinitions))
	external := make(map[string]bool, len(bundle.ExternalProviderDefinitions))
	for _, item := range bundle.ExternalProviderDefinitions {
		external[item.ProviderNodeID] = true
	}
	for _, definition := range bundle.ProviderDefinitions {
		if definition.ContractVersion == 0 || definition.ID == "" || definition.Version == "" || definition.DisplayName == "" {
			return fmt.Errorf("portable provider definition requires positive contract version, ID, version and display name")
		}
		ref := provider.ProviderDefinitionRef(definition.ID, definition.ContractVersion)
		if definitions[ref] {
			return fmt.Errorf("duplicate portable provider definition %q", ref.Key())
		}
		if portable, reason := provider.ProviderDefinitionPortable(definition); !portable {
			return fmt.Errorf("provider definition %q contains non-portable configuration: %s", ref.Key(), reason)
		}
		definitions[ref] = true
		found := false
		for _, node := range bundle.Providers {
			found = found || node.DefinitionRef() == ref
		}
		if !found {
			return fmt.Errorf("portable provider definition %q has no provider node", ref.Key())
		}
	}
	for _, unresolved := range bundle.UnresolvedProviderDefinitions {
		if definitions[unresolved.DefinitionRef] {
			return fmt.Errorf("provider definition %q cannot be both portable and unresolved", unresolved.DefinitionRef.Key())
		}
	}
	for _, node := range bundle.Providers {
		if node.DefinitionID == "" || definitions[node.DefinitionRef()] {
			continue
		}
		if isUnresolvedProvider(bundle, node.ID) || external[node.ID] {
			continue
		}
		return fmt.Errorf("provider node %q definition %q has neither a portable payload, external dependency nor unresolved marker", node.ID, node.DefinitionRef().Key())
	}
	return nil
}

func validateExternalProviderDefinitions(bundle ConfigBundle) error {
	providers := make(map[string]store.ProviderNode, len(bundle.Providers))
	for _, node := range bundle.Providers {
		providers[node.ID] = node
	}
	seen := make(map[string]bool, len(bundle.ExternalProviderDefinitions))
	for _, external := range bundle.ExternalProviderDefinitions {
		if external.ProviderNodeID == "" || seen[external.ProviderNodeID] {
			return fmt.Errorf("external provider definitions contain an empty or duplicate provider node ID")
		}
		seen[external.ProviderNodeID] = true
		node, exists := providers[external.ProviderNodeID]
		if !exists || node.DefinitionRef() != external.DefinitionRef || external.DefinitionRef.Kind != "provider-definition" {
			return fmt.Errorf("external provider definition does not match provider node %q", external.ProviderNodeID)
		}
		if err := external.DefinitionRef.Validate(); err != nil {
			return fmt.Errorf("external provider definition for %q: %w", node.ID, err)
		}
		if isUnresolvedProvider(bundle, node.ID) {
			return fmt.Errorf("provider node %q cannot be both external and unresolved", node.ID)
		}
		if !containsRef(bundle.Dependencies.Roots, external.DefinitionRef) {
			return fmt.Errorf("external provider definition %q is not pinned in the dependency lock", external.DefinitionRef.Key())
		}
		for _, definition := range bundle.ProviderDefinitions {
			if provider.ProviderDefinitionRef(definition.ID, definition.ContractVersion) == external.DefinitionRef {
				return fmt.Errorf("provider definition %q cannot be both embedded and external", external.DefinitionRef.Key())
			}
		}
	}
	return nil
}

func containsRef(refs []extensions.Ref, target extensions.Ref) bool {
	for _, ref := range refs {
		if ref == target {
			return true
		}
	}
	return false
}

func isUnresolvedProvider(bundle ConfigBundle, providerNodeID string) bool {
	for _, item := range bundle.UnresolvedProviderDefinitions {
		if item.ProviderNodeID == providerNodeID {
			return true
		}
	}
	return false
}

func bundleProviderHasModels(bundle ConfigBundle, providerNodeID string) bool {
	for _, model := range bundle.Models {
		if model.NodeID == providerNodeID {
			return true
		}
	}
	return false
}

func bundleProviderHasPhysicalSources(physical []store.PhysicalModel, catalog []store.DiscoveredRoute, providerNodeID string) bool {
	routes := make(map[string]bool)
	for _, route := range catalog {
		if route.ProviderNodeID == providerNodeID {
			routes[route.ID] = true
		}
	}
	for _, model := range physical {
		for _, source := range model.Sources {
			if routes[source.RouteID] {
				return true
			}
		}
	}
	return false
}

func validateUnresolvedProviderDefinitions(bundle ConfigBundle) error {
	providers := make(map[string]store.ProviderNode, len(bundle.Providers))
	for _, item := range bundle.Providers {
		providers[item.ID] = item
	}
	seen := make(map[string]bool, len(bundle.UnresolvedProviderDefinitions))
	for _, unresolved := range bundle.UnresolvedProviderDefinitions {
		if unresolved.ProviderNodeID == "" || seen[unresolved.ProviderNodeID] {
			return fmt.Errorf("unresolved provider definitions contain an empty or duplicate provider node ID")
		}
		seen[unresolved.ProviderNodeID] = true
		item, exists := providers[unresolved.ProviderNodeID]
		if !exists {
			return fmt.Errorf("unresolved provider definition references missing provider node %q", unresolved.ProviderNodeID)
		}
		if err := unresolved.DefinitionRef.Validate(); err != nil || unresolved.DefinitionRef.Kind != "provider-definition" || unresolved.DefinitionRef != item.DefinitionRef() {
			return fmt.Errorf("unresolved provider definition does not match provider node %q", unresolved.ProviderNodeID)
		}
		if bundleProviderHasModels(bundle, unresolved.ProviderNodeID) {
			return fmt.Errorf("provider node %q has model routes but its definition is unresolved", unresolved.ProviderNodeID)
		}
	}
	return nil
}

func sameExtensionRefs(left, right []extensions.Ref) bool {
	left = append([]extensions.Ref(nil), left...)
	right = append([]extensions.Ref(nil), right...)
	sort.Slice(left, func(i, j int) bool { return left[i].Key() < left[j].Key() })
	sort.Slice(right, func(i, j int) bool { return right[i].Key() < right[j].Key() })
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func validateStrategyReference(ref extensions.Ref) error {
	if err := ref.Validate(); err != nil {
		return fmt.Errorf("exact versioned strategy ref is required: %w", err)
	}
	if ref.Kind != kernel.StrategyExtensionKind {
		return fmt.Errorf("strategy ref kind must be %q", kernel.StrategyExtensionKind)
	}
	return nil
}

func DiffBundle(current, desired ConfigBundle, strategyCatalogs ...*kernel.StrategyCatalog) (BundleDiff, error) {
	strategies, err := selectStrategyCatalog(strategyCatalogs)
	if err != nil {
		return BundleDiff{}, err
	}
	if err := ValidateBundleWithStrategies(desired, strategies); err != nil {
		return BundleDiff{}, err
	}
	if err := ValidateBundleWithStrategies(current, strategies); err != nil {
		return BundleDiff{}, err
	}
	result := BundleDiff{}
	result.ProvidersAdded, result.ProvidersRemoved = countDelta(providerIDs(current.Providers), providerIDs(desired.Providers), "provider", &result.Changes)
	result.ConnectionsAdded, result.ConnectionsRemoved = countDelta(connectionIDs(current.Connections), connectionIDs(desired.Connections), "connection", &result.Changes)
	result.ModelsAdded, result.ModelsRemoved = countDelta(modelIDs(current.Models), modelIDs(desired.Models), "discovered model", &result.Changes)
	result.PhysicalAdded, result.PhysicalRemoved = countDelta(physicalIDs(current.Physical), physicalIDs(desired.Physical), "physical model", &result.Changes)
	result.CombosAdded, result.CombosRemoved = countDelta(comboIDs(current.Combos), comboIDs(desired.Combos), "combo model", &result.Changes)
	result.TransformBindingsAdded, result.TransformBindingsRemoved = countDelta(transformBindingIDs(current.TransformBindings), transformBindingIDs(desired.TransformBindings), "transform binding", &result.Changes)
	result.TransformBindingsChanged = changedTransformBindings(current.TransformBindings, desired.TransformBindings, &result.Changes)
	if !reflect.DeepEqual(current.LossCeiling, desired.LossCeiling) {
		result.LossCeilingChanged = true
		result.Changes = append(result.Changes, "compatibility loss ceiling changed")
	}
	if !reflect.DeepEqual(current.UnresolvedProviderDefinitions, desired.UnresolvedProviderDefinitions) {
		result.UnresolvedProvidersChanged = true
		result.Changes = append(result.Changes, "unresolved provider definitions changed")
	}
	if !reflect.DeepEqual(current.ExternalProviderDefinitions, desired.ExternalProviderDefinitions) {
		result.ExternalProvidersChanged = true
		result.Changes = append(result.Changes, "external provider definition dependencies changed")
	}
	if !sameBundleNetwork(current.Network, desired.Network) {
		result.NetworkChanged = true
		result.Changes = append(result.Changes, "network requirements or assignments changed")
	}
	return result, nil
}

func sameBundleNetwork(left, right *netpolicy.Requirements) bool {
	// Omitted and explicitly empty requirements both desire no assignments.
	if left == nil || len(left.Assignments) == 0 {
		return right == nil || len(right.Assignments) == 0
	}
	if right == nil || !reflect.DeepEqual(left.Assignments, right.Assignments) || len(left.Profiles) != len(right.Profiles) {
		return false
	}
	refs := make(map[string]extensions.Ref, len(left.Profiles))
	for _, profile := range left.Profiles {
		refs[profile.ID] = profile.Transport
	}
	for _, profile := range right.Profiles {
		if refs[profile.ID] != profile.Transport {
			return false
		}
	}
	return true
}

func ApplyBundle(s *store.Store, bundle ConfigBundle, strategyCatalogs ...*kernel.StrategyCatalog) error {
	return applyBundle(s, bundle, true, strategyCatalogs...)
}

// includeNetwork is false only for the isolated model graph preview. Public
// apply always validates local requirements and persists desired assignments.
func applyBundle(s *store.Store, bundle ConfigBundle, includeNetwork bool, strategyCatalogs ...*kernel.StrategyCatalog) error {
	strategies, err := selectStrategyCatalog(strategyCatalogs)
	if err != nil {
		return err
	}
	current, err := ExportBundle(s, strategies.Extensions())
	if err != nil {
		return err
	}
	if err := bindBundleModelIDs(&bundle, current); err != nil {
		return err
	}
	if err := ValidateBundleWithStrategies(bundle, strategies); err != nil {
		return err
	}
	var networkRevision uint64
	if includeNetwork {
		local, err := s.NetworkConfig(context.Background())
		if err != nil {
			return err
		}
		networkRevision = local.Revision
		if bundle.Network != nil {
			installed := make(map[string]extensions.Ref, len(local.Profiles))
			for _, profile := range local.Profiles {
				installed[profile.ID] = profile.Transport
			}
			for _, required := range bundle.Network.Profiles {
				if ref, exists := installed[required.ID]; !exists || ref != required.Transport {
					return errors.New("bundle requires an unavailable exact local network profile")
				}
			}
		}
	}
	secrets := map[string]string{}
	for _, connection := range current.Connections {
		var secret string
		if err := s.DB.QueryRow(`SELECT secret_ref FROM connections WHERE id=?`, connection.ID).Scan(&secret); err == nil {
			secrets[connection.ID] = secret
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys=ON`); err != nil {
		return err
	}
	if includeNetwork {
		// Reserve the writer, then ensure the configuration validated above has
		// not changed. Read only the revision; private options stay host-local.
		var raw string
		var header struct {
			Revision uint64 `json:"revision"`
		}
		err := tx.QueryRow(`SELECT value_json FROM settings WHERE key='network_config'`).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return errors.New("read network configuration revision failed")
		}
		if err == nil && json.Unmarshal([]byte(raw), &header) != nil {
			return errors.New("stored network configuration is invalid")
		}
		if header.Revision != networkRevision {
			return store.ErrNetworkConfigConflict
		}
	}
	if bundle.LossCeiling == nil {
		if _, err = tx.Exec(`DELETE FROM settings WHERE key=?`, store.CompatibilityLossCeilingSetting); err != nil {
			return err
		}
	} else {
		encoded, marshalErr := json.Marshal(bundle.LossCeiling)
		if marshalErr != nil {
			return fmt.Errorf("encode compatibility loss ceiling: %w", marshalErr)
		}
		if _, err = tx.Exec(`INSERT INTO settings(key,value_json) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, store.CompatibilityLossCeilingSetting, string(encoded)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`DELETE FROM transform_bindings`); err != nil {
		return err
	}
	if err := store.ReplaceProviderDefinitionsInTx(tx, bundle.ProviderDefinitions); err != nil {
		return err
	}
	for _, binding := range bundle.TransformBindings {
		if err = store.UpsertTransformBindingInTx(tx, binding); err != nil {
			return err
		}
	}
	for _, provider := range bundle.Providers {
		if _, err = tx.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,definition_id,definition_contract_version,prefix,models_path,auth_mode,enabled,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(id) DO UPDATE SET name=excluded.name,base_url=excluded.base_url,protocol=excluded.protocol,definition_id=excluded.definition_id,definition_contract_version=excluded.definition_contract_version,prefix=excluded.prefix,models_path=excluded.models_path,auth_mode=excluded.auth_mode,enabled=excluded.enabled,updated_at=CURRENT_TIMESTAMP`, provider.ID, provider.Name, provider.BaseURL, provider.Protocol, provider.DefinitionID, provider.DefinitionContractVersion, provider.Prefix, provider.ModelsPath, provider.AuthMode, boolInt(provider.Enabled)); err != nil {
			return err
		}
	}
	for _, connection := range bundle.Connections {
		secret := secrets[connection.ID]
		if _, err = tx.Exec(`INSERT INTO connections(id,provider_node_id,name,email,credential_type,secret_ref,priority,enabled,state_json,billing,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(id) DO UPDATE SET provider_node_id=excluded.provider_node_id,name=excluded.name,email=excluded.email,credential_type=excluded.credential_type,priority=excluded.priority,enabled=excluded.enabled,billing=excluded.billing,updated_at=CURRENT_TIMESTAMP`, connection.ID, connection.ProviderNodeID, connection.Name, connection.Email, connection.CredentialType, secret, connection.Priority, boolInt(connection.Enabled), `{}`, connection.Billing); err != nil {
			return err
		}
	}
	if includeNetwork {
		var assignments map[string]string
		if bundle.Network != nil {
			assignments = bundle.Network.Assignments
		}
		if err := store.ReplaceNetworkAssignmentsInTx(context.Background(), tx, assignments); err != nil {
			return err
		}
	}
	for _, model := range bundle.Models {
		profile, _ := json.Marshal(model.Profile)
		limits, _ := json.Marshal(model.Limits)
		if _, err = tx.Exec(`INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name,capabilities_json,limits_json,overrides_json,raw_json,enabled,last_seen_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?, ?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP) ON CONFLICT(id) DO UPDATE SET provider_node_id=excluded.provider_node_id,kind=excluded.kind,external_id=excluded.external_id,display_name=excluded.display_name,capabilities_json=excluded.capabilities_json,limits_json=excluded.limits_json,enabled=excluded.enabled,updated_at=CURRENT_TIMESTAMP`, model.ID, model.NodeID, model.Kind, model.ExternalID, model.DisplayName, string(profile), string(limits), `{}`, `{}`, boolInt(true)); err != nil {
			return err
		}
		if _, err = tx.Exec(`DELETE FROM model_connection_assignments WHERE model_id=?`, model.ID); err != nil {
			return err
		}
		for _, assignment := range model.ConnectionAssignments {
			if _, err = tx.Exec(`INSERT INTO model_connection_assignments(model_id,connection_id,source) VALUES(?,?,?)`, model.ID, assignment.ConnectionID, assignment.Source); err != nil {
				return err
			}
		}
	}
	for _, item := range bundle.Physical {
		identity, _ := json.Marshal(item.Identity)
		reasoning, _ := json.Marshal(item.Reasoning)
		lossPolicy, _ := json.Marshal(item.LossPolicy)
		policy, _ := json.Marshal(item.Policy)
		profile, _ := json.Marshal(item.Profile)
		limits, _ := json.Marshal(item.Limits)
		if _, err = tx.Exec(`UPDATE physical_models SET name=? WHERE id=?`, item.Name, item.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE physical_model_sources SET physical_name=? WHERE physical_name=(SELECT name FROM physical_models WHERE id=?)`, item.Name, item.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO physical_models(name,identity_json,reasoning_json,loss_policy_json,allow_compatible_sources,allow_dynamic_sources,policy_json,capabilities_json,limits_json,discoverable,enabled,updated_at,id) VALUES(?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,identity_json=excluded.identity_json,reasoning_json=excluded.reasoning_json,loss_policy_json=excluded.loss_policy_json,allow_compatible_sources=excluded.allow_compatible_sources,allow_dynamic_sources=excluded.allow_dynamic_sources,policy_json=excluded.policy_json,capabilities_json=excluded.capabilities_json,limits_json=excluded.limits_json,discoverable=excluded.discoverable,enabled=excluded.enabled,updated_at=CURRENT_TIMESTAMP`, item.Name, string(identity), string(reasoning), string(lossPolicy), boolInt(item.AllowCompatibleSources), boolInt(item.AllowDynamicSources), string(policy), string(profile), string(limits), boolInt(item.Discoverable), boolInt(item.Enabled), item.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(`DELETE FROM physical_model_sources WHERE physical_name=?`, item.Name); err != nil {
			return err
		}
		for position, source := range item.Sources {
			evidence, _ := json.Marshal(source.Evidence)
			if source.Fidelity == "" {
				source.Fidelity = "unknown"
			}
			if _, err = tx.Exec(`INSERT INTO physical_model_sources(physical_name,position,route_id,fidelity,evidence_json) VALUES(?,?,?,?,?)`, item.Name, position, source.RouteID, source.Fidelity, string(evidence)); err != nil {
				return err
			}
		}
	}
	for _, item := range bundle.Combos {
		reasoning, _ := json.Marshal(item.Reasoning)
		lossPolicy, _ := json.Marshal(item.LossPolicy)
		strategy, _ := json.Marshal(item.Strategy)
		if _, err = tx.Exec(`UPDATE combo_model_members SET combo_name=? WHERE combo_name=(SELECT name FROM combo_models WHERE id=?)`, item.Name, item.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO combo_models(name,reasoning_json,loss_policy_json,strategy_json,discoverable,enabled,updated_at,id) VALUES(?,?,?,?,?,?,CURRENT_TIMESTAMP,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,reasoning_json=excluded.reasoning_json,loss_policy_json=excluded.loss_policy_json,strategy_json=excluded.strategy_json,discoverable=excluded.discoverable,enabled=excluded.enabled,updated_at=CURRENT_TIMESTAMP`, item.Name, string(reasoning), string(lossPolicy), string(strategy), boolInt(item.Discoverable), boolInt(item.Enabled), item.ID); err != nil {
			return err
		}
		if _, err = tx.Exec(`DELETE FROM combo_model_members WHERE combo_name=?`, item.Name); err != nil {
			return err
		}
		for position, member := range item.Members {
			if _, err = tx.Exec(`INSERT INTO combo_model_members(combo_name,position,ref_kind,ref_id) VALUES(?,?,?,?)`, item.Name, position, member.Kind, member.ID); err != nil {
				return err
			}
		}
	}
	// Remove objects absent from the desired bundle only after all references are rebuilt.
	for _, item := range current.Combos {
		if !containsComboID(bundle.Combos, item.ID) {
			if _, err = tx.Exec(`DELETE FROM combo_models WHERE name=?`, item.Name); err != nil {
				return err
			}
		}
	}
	for _, item := range current.Physical {
		if !containsPhysicalID(bundle.Physical, item.ID) {
			if _, err = tx.Exec(`DELETE FROM physical_models WHERE name=?`, item.Name); err != nil {
				return err
			}
		}
	}
	for _, item := range current.Models {
		if !containsModel(bundle.Models, item.ID) {
			if _, err = tx.Exec(`DELETE FROM model_catalog WHERE id=?`, item.ID); err != nil {
				return err
			}
		}
	}
	for _, item := range current.Connections {
		if !containsConnection(bundle.Connections, item.ID) {
			if _, err = tx.Exec(`DELETE FROM connections WHERE id=?`, item.ID); err != nil {
				return err
			}
		}
	}
	for _, item := range current.Providers {
		if !containsProvider(bundle.Providers, item.ID) {
			if _, err = tx.Exec(`DELETE FROM provider_nodes WHERE id=?`, item.ID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// bindBundleModelIDs carries existing identity across display-name edits and
// assigns IDs only to genuinely new graph objects. It also resolves readable
// name references to their typed stable IDs before validation and persistence.
func bindBundleModelIDs(bundle *ConfigBundle, current ConfigBundle) error {
	physicalIDs, comboIDs := map[string]string{}, map[string]string{}
	for _, model := range current.Physical {
		physicalIDs[model.Name] = model.ID
		physicalIDs[model.ID] = model.ID
	}
	for _, model := range current.Combos {
		comboIDs[model.Name] = model.ID
		comboIDs[model.ID] = model.ID
	}
	for i := range bundle.Physical {
		item := &bundle.Physical[i]
		if item.ID == "" {
			item.ID = physicalIDs[item.Name]
		}
		if item.ID == "" {
			item.ID = string(modelgraph.NewPhysicalID())
		}
		if old := physicalIDs[item.Name]; old != "" && old != item.ID {
			return fmt.Errorf("physical %q cannot change its stable ID", item.Name)
		}
		physicalIDs[item.Name], physicalIDs[item.ID] = item.ID, item.ID
	}
	for i := range bundle.Combos {
		item := &bundle.Combos[i]
		if item.ID == "" {
			item.ID = comboIDs[item.Name]
		}
		if item.ID == "" {
			item.ID = string(modelgraph.NewComboID())
		}
		if old := comboIDs[item.Name]; old != "" && old != item.ID {
			return fmt.Errorf("combo %q cannot change its stable ID", item.Name)
		}
		comboIDs[item.Name], comboIDs[item.ID] = item.ID, item.ID
	}
	for i := range bundle.Combos {
		for j := range bundle.Combos[i].Members {
			member := &bundle.Combos[i].Members[j]
			ids := physicalIDs
			if member.Kind == store.ComboReference {
				ids = comboIDs
			}
			if id := ids[member.ID]; id != "" {
				member.ID = id
			}
		}
	}
	return nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
func containsProvider(items []store.ProviderNode, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}
func containsConnection(items []store.ConnectionRecord, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}
func containsModel(items []store.Model, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}
func containsPhysical(items []store.PhysicalModel, id string) bool {
	for _, item := range items {
		if item.Name == id {
			return true
		}
	}
	return false
}
func containsCombo(items []store.ComboModel, id string) bool {
	for _, item := range items {
		if item.Name == id {
			return true
		}
	}
	return false
}
func containsPhysicalID(items []store.PhysicalModel, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}
func containsComboID(items []store.ComboModel, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func countDelta(current, desired map[string]bool, kind string, changes *[]string) (int, int) {
	added, removed := 0, 0
	for id := range desired {
		if !current[id] {
			added++
			*changes = append(*changes, "+ "+kind+" "+id)
		}
	}
	for id := range current {
		if !desired[id] {
			removed++
			*changes = append(*changes, "- "+kind+" "+id)
		}
	}
	return added, removed
}
func providerIDs(items []store.ProviderNode) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}
func connectionIDs(items []store.ConnectionRecord) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}
func modelIDs(items []store.Model) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}
func physicalIDs(items []store.PhysicalModel) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}
func comboIDs(items []store.ComboModel) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}

func transformBindingIDs(items []kernel.TransformBinding) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}

func changedTransformBindings(current, desired []kernel.TransformBinding, changes *[]string) int {
	currentByID := make(map[string]kernel.TransformBinding, len(current))
	for _, item := range current {
		currentByID[item.ID] = item
	}
	changed := 0
	for _, item := range desired {
		previous, exists := currentByID[item.ID]
		if exists && !reflect.DeepEqual(previous, item) {
			changed++
			*changes = append(*changes, "~ transform binding "+item.ID)
		}
	}
	return changed
}
