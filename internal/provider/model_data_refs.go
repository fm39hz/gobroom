package provider

import (
	"bytes"
	"fmt"
	"maps"
	"sort"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func cloneDefinitionOperations(definition ProviderDefinition) ProviderDefinition {
	ops := make(map[Operation]OperationBinding, len(definition.Operations))
	for operation, binding := range definition.Operations {
		binding.ModelDataRefs = append([]extensions.Ref(nil), binding.ModelDataRefs...)
		binding.TransportOptions = bytes.Clone(binding.TransportOptions)
		binding.ModelSourceOptions = bytes.Clone(binding.ModelSourceOptions)
		binding.RequestCodecOptions = bytes.Clone(binding.RequestCodecOptions)
		binding.QuotaSourceOptions = bytes.Clone(binding.QuotaSourceOptions)
		binding.EndpointOptions.Query = maps.Clone(binding.EndpointOptions.Query)
		if binding.TaskRef != nil {
			ref := *binding.TaskRef
			binding.TaskRef = &ref
		}
		ops[operation] = binding
	}
	definition.Operations = ops
	return definition
}

type ModelDataRefSource interface{ ModelDataRefs() []extensions.Ref }

func validateModelDataRefs(refs []extensions.Ref) error {
	if len(refs) > 32 {
		return fmt.Errorf("model data output declarations exceed their reference limit")
	}
	seen := make(map[extensions.Ref]bool, len(refs))
	for _, ref := range refs {
		if ref.Validate() != nil || ref.Kind != extensions.ModelExecutionKind || seen[ref] {
			return fmt.Errorf("model data outputs require distinct exact model-execution-data refs")
		}
		seen[ref] = true
	}
	return nil
}

func validateUsedModelDataRefs(declared, used []extensions.Ref) error {
	allowed := make(map[extensions.Ref]bool, len(declared))
	for _, ref := range declared {
		allowed[ref] = true
	}
	for _, ref := range used {
		if !allowed[ref] {
			return fmt.Errorf("model source uses undeclared execution data contract")
		}
	}
	return nil
}

func ValidateModelDataOutputs(declared []extensions.Ref, values map[string][]extensions.ModelExecutionValue) error {
	used := make([]extensions.Ref, 0)
	for _, model := range values {
		for _, value := range model {
			used = append(used, value.TypeRef)
		}
	}
	return validateUsedModelDataRefs(declared, used)
}

func (source StaticModelSource) ModelDataRefs() []extensions.Ref {
	seen := make(map[extensions.Ref]bool)
	for _, model := range source.Models {
		for _, value := range model.ExecutionData {
			seen[value.TypeRef] = true
		}
	}
	refs := make([]extensions.Ref, 0, len(seen))
	for ref := range seen {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Key() < refs[j].Key() })
	return refs
}
