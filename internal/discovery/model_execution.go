package discovery

import (
	"encoding/json"
	"fmt"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/provider"
)

// Native execution values never enter preview/control projections. The host's
// existing account-scoped catalog import assigns ownership, not provider data.
func (s Service) modelExecutionValues(models []provider.ModelDescriptor) (map[string][]extensions.ModelExecutionValue, error) {
	values := make(map[string][]extensions.ModelExecutionValue)
	seen := make(map[string]bool, len(models))
	encodedBytes := 2
	for _, model := range models {
		if seen[model.ID] && (len(model.ExecutionData) > 0 || len(values[model.ID]) > 0) {
			return nil, fmt.Errorf("duplicate model execution observation")
		}
		seen[model.ID] = true
		if len(model.ExecutionData) == 0 {
			continue
		}
		if model.ID == "" || len(model.ID) > 8<<20 || len(values) >= 2048 {
			return nil, fmt.Errorf("model execution catalog exceeds its entry bounds")
		}
		owned, err := extensions.OwnModelExecutionValues(model.ExecutionData)
		if err != nil {
			return nil, err
		}
		if err := s.Catalog.ValidateModelExecutionValues(owned); err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(owned)
		if err != nil {
			return nil, fmt.Errorf("model execution catalog encoding failed")
		}
		key, _ := json.Marshal(model.ID)
		if len(values) > 0 {
			encodedBytes++
		}
		encodedBytes += len(key) + 1 + len(encoded)
		if encodedBytes > 8<<20 {
			return nil, fmt.Errorf("model execution catalog exceeds its byte bound")
		}
		values[model.ID] = owned
	}
	return values, nil
}
