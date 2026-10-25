package kernel

import (
	"bytes"
	"fmt"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/normalize"
)

type SnapshotInput struct {
	LossCeiling       LossPolicyCeiling
	PublicModels      []PublicModel
	Routes            []Route
	RouteGroups       map[string][]string
	WireRoutes        map[string][]string
	Nodes             []ModelNode
	TransformBindings []TransformBinding
}

// BuildSnapshot converts durable control-plane records into the immutable
// data-plane representation. Storage adapters stay outside the kernel.
func BuildSnapshot(input SnapshotInput, version uint64) (Snapshot, error) {
	snapshot := Snapshot{
		Version: version, LossCeiling: cloneLossCeiling(input.LossCeiling), PublicModels: map[string]PublicModel{}, Routes: map[string]Route{}, RouteGroups: map[string][]string{}, WireRoutes: map[string][]string{}, Nodes: map[string]ModelNode{},
		TransformBindings: cloneTransformBindings(input.TransformBindings),
	}
	for _, item := range input.PublicModels {
		if item.Name == "" {
			return Snapshot{}, fmt.Errorf("public model has empty name")
		}
		if _, exists := snapshot.PublicModels[item.Name]; exists {
			return Snapshot{}, fmt.Errorf("duplicate public model %q", item.Name)
		}
		snapshot.PublicModels[item.Name] = item
	}
	for _, item := range input.Routes {
		if item.ID == "" {
			return Snapshot{}, fmt.Errorf("route has empty ID")
		}
		if _, exists := snapshot.Routes[item.ID]; exists {
			return Snapshot{}, fmt.Errorf("duplicate route %q", item.ID)
		}
		snapshot.Routes[item.ID] = cloneRoute(item)
		snapshot.RouteGroups[item.ID] = []string{item.ID}
		if item.DisplayPrefix != "" && item.ExternalModel != "" {
			wireName := item.DisplayPrefix + "/" + item.ExternalModel
			snapshot.WireRoutes[wireName] = append(snapshot.WireRoutes[wireName], item.ID)
		}
	}
	for group, variants := range input.RouteGroups {
		if group == "" {
			return Snapshot{}, fmt.Errorf("route group has empty name")
		}
		snapshot.RouteGroups[group] = append([]string(nil), variants...)
	}
	for wireName, variants := range input.WireRoutes {
		if wireName == "" {
			return Snapshot{}, fmt.Errorf("wire route has empty name")
		}
		snapshot.WireRoutes[wireName] = append([]string(nil), variants...)
	}
	for _, node := range input.Nodes {
		if node.ID == "" {
			return Snapshot{}, fmt.Errorf("model node has empty ID")
		}
		if _, exists := snapshot.Nodes[node.ID]; exists {
			return Snapshot{}, fmt.Errorf("duplicate model node %q", node.ID)
		}
		snapshot.Nodes[node.ID] = cloneNode(node)
	}
	if err := ensureModelNodes(&snapshot); err != nil {
		return Snapshot{}, err
	}
	if err := ValidateSnapshot(snapshot); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func cloneRoute(route Route) Route {
	if route.ExecutionData != nil {
		values := make([]extensions.ModelExecutionValue, len(route.ExecutionData))
		for i, value := range route.ExecutionData {
			value.Value = bytes.Clone(value.Value)
			values[i] = value
		}
		route.ExecutionData = values
	}
	if route.OperationBindings != nil {
		bindings := make(map[normalize.Operation]RouteOperationBinding, len(route.OperationBindings))
		for operation, binding := range route.OperationBindings {
			binding.AdapterIDs = append([]string(nil), binding.AdapterIDs...)
			if binding.Idempotency != nil {
				policies := make(map[string]IdempotencyPolicy, len(binding.Idempotency))
				for adapterID, policy := range binding.Idempotency {
					policies[adapterID] = policy
				}
				binding.Idempotency = policies
			}
			bindings[operation] = binding
		}
		route.OperationBindings = bindings
	}
	if route.Profile != nil {
		profile := make(CapabilityProfile, len(route.Profile))
		for name, capability := range route.Profile {
			capability.Formats = append([]string(nil), capability.Formats...)
			capability.Constraints = append([]byte(nil), capability.Constraints...)
			profile[name] = capability
		}
		route.Profile = profile
	}
	if route.QuotaEndpointOptions.Query != nil {
		query := make(map[string]string, len(route.QuotaEndpointOptions.Query))
		for key, value := range route.QuotaEndpointOptions.Query {
			query[key] = value
		}
		route.QuotaEndpointOptions.Query = query
	}
	return route
}
