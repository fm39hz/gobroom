package extensions

import (
	"encoding/json"
	"fmt"
)

const ModelExecutionKind = "model-execution-data"

const (
	modelExecutionMaxValues     = 8
	modelExecutionMaxValueBytes = 64 << 10
	modelExecutionMaxTotalBytes = 256 << 10
)

// ModelExecutionValue carries provider-owned data under one exact registered
// model execution contract.
type ModelExecutionValue struct {
	TypeRef Ref             `json:"typeRef"`
	Value   json.RawMessage `json:"value"`
}

// ModelExecutionObservation is host-private context, not a control-plane DTO.
// Its fingerprint is an identity check, not a credential or authorization grant.
type ModelExecutionObservation struct {
	Values                []ModelExecutionValue `json:"-"`
	DefinitionFingerprint string                `json:"-"`
}

// BindModelExecutionValues is shared by snapshots and explicit connection
// probes. Stale observations are absent; current values must satisfy the exact
// frozen contracts and cannot share buffers with their consumer.
func (s *Snapshot) BindModelExecutionValues(observation ModelExecutionObservation, currentDefinitionFingerprint string) ([]ModelExecutionValue, error) {
	if len(observation.Values) == 0 || observation.DefinitionFingerprint == "" || currentDefinitionFingerprint == "" || observation.DefinitionFingerprint != currentDefinitionFingerprint {
		return nil, nil
	}
	owned, err := OwnModelExecutionValues(observation.Values)
	if err != nil {
		return nil, err
	}
	if err := s.ValidateModelExecutionValues(owned); err != nil {
		return nil, err
	}
	return owned, nil
}

// OwnModelExecutionValues validates exact refs, canonicalizes each envelope,
// and returns independently owned RawMessage buffers.
func OwnModelExecutionValues(values []ModelExecutionValue) ([]ModelExecutionValue, error) {
	if len(values) > modelExecutionMaxValues {
		return nil, fmt.Errorf("model execution data exceeds the distinct reference limit")
	}
	owned := make([]ModelExecutionValue, 0, len(values))
	seen := make(map[Ref]struct{}, len(values))
	var total int64 = 2 // JSON array brackets count toward the retained byte bound.
	for _, value := range values {
		if err := value.TypeRef.Validate(); err != nil || value.TypeRef.Kind != ModelExecutionKind {
			return nil, fmt.Errorf("model execution data requires an exact registered contract reference")
		}
		if len(value.TypeRef.Kind) > modelExecutionMaxValueBytes || len(value.TypeRef.ID) > modelExecutionMaxValueBytes || len(value.Value) == 0 || len(value.Value) > modelExecutionMaxValueBytes {
			return nil, fmt.Errorf("model execution value exceeds its encoded byte limit or is empty")
		}
		if _, exists := seen[value.TypeRef]; exists {
			return nil, fmt.Errorf("model execution data contains a duplicate contract reference")
		}
		seen[value.TypeRef] = struct{}{}
		envelope, err := json.Marshal(value)
		if err != nil || len(envelope) > modelExecutionMaxValueBytes {
			return nil, fmt.Errorf("model execution value exceeds its encoded byte limit or is invalid JSON")
		}
		var copy ModelExecutionValue
		if err := json.Unmarshal(envelope, &copy); err != nil {
			return nil, fmt.Errorf("model execution value cannot be owned")
		}
		if len(owned) > 0 {
			total++
		}
		total += int64(len(envelope))
		if total > modelExecutionMaxTotalBytes {
			return nil, fmt.Errorf("model execution data exceeds its aggregate encoded byte limit")
		}
		owned = append(owned, copy)
	}
	return owned, nil
}

// ValidateModelExecutionValues checks each owned encoded envelope against the
// exact frozen descriptor, its byte bound, and its registered input schema.
func (s *Snapshot) ValidateModelExecutionValues(values []ModelExecutionValue) error {
	if s == nil && len(values) > 0 {
		return fmt.Errorf("model execution catalog snapshot is unavailable")
	}
	owned, err := OwnModelExecutionValues(values)
	if err != nil {
		return err
	}
	for _, value := range owned {
		if s == nil {
			return fmt.Errorf("model execution catalog snapshot is unavailable")
		}
		item, ok := s.registrations[value.TypeRef]
		if !ok || item.descriptor.Ref.Kind != ModelExecutionKind || item.descriptor.InputSchemaRef == nil {
			return fmt.Errorf("model execution contract is not registered in the frozen catalog")
		}
		if int64(len(value.Value)) > item.descriptor.ResourceBounds.MaxInputBytes {
			return fmt.Errorf("model execution value exceeds its descriptor byte limit")
		}
		if err := s.ValidateSchema(*item.descriptor.InputSchemaRef, value.Value); err != nil {
			return fmt.Errorf("model execution value does not satisfy its registered schema")
		}
	}
	return nil
}

func prepareModelExecutionDescriptor(descriptor *Descriptor) error {
	if descriptor.Ref.Kind != ModelExecutionKind {
		return nil
	}
	if descriptor.InputSchemaRef == nil || descriptor.InputSchemaRef.Validate() != nil || descriptor.InputSchemaRef.Kind != SchemaKind {
		return fmt.Errorf("model execution descriptor requires an exact input schema reference")
	}
	if descriptor.ResourceBounds.MaxInputBytes <= 0 || descriptor.ResourceBounds.MaxInputBytes > modelExecutionMaxValueBytes {
		return fmt.Errorf("model execution descriptor requires a positive input bound at most 64 KiB")
	}
	return nil
}
