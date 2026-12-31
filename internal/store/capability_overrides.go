package store

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/fm39hz/gobroom/internal/kernel"
)

// modelOverrides is operator-owned evidence for one catalog route. Discovery
// never writes it, so assertions survive catalog refresh.
type modelOverrides struct {
	Capabilities map[string]kernel.SupportState `json:"capabilities,omitempty"`
}

// withCapabilityOverrides applies operator assertions over provider evidence,
// keeping provider constraints when both agree on the state.
func withCapabilityOverrides(profile kernel.CapabilityProfile, raw string) kernel.CapabilityProfile {
	var overrides modelOverrides
	if json.Unmarshal([]byte(raw), &overrides) != nil || len(overrides.Capabilities) == 0 {
		return profile
	}
	merged := maps.Clone(profile)
	if merged == nil {
		merged = kernel.CapabilityProfile{}
	}
	for name, state := range overrides.Capabilities {
		if merged[name].State != state {
			merged[name] = kernel.Capability{State: state}
		}
	}
	return merged
}

// SetModelCapability records or, with SupportUnknown, withdraws an operator
// assertion about one catalog route.
func (s *Store) SetModelCapability(id, capability string, state kernel.SupportState) error {
	switch capability {
	case kernel.CapabilityTools, kernel.CapabilityReasoning, kernel.CapabilityVision, kernel.CapabilityAudio, kernel.CapabilityVideo, kernel.CapabilityPDF:
	default:
		return fmt.Errorf("unknown model capability %q", capability)
	}
	switch state {
	case kernel.SupportNative, kernel.SupportUnsupported, kernel.SupportUnknown:
	default:
		return fmt.Errorf("capability state must be %q, %q or %q", kernel.SupportNative, kernel.SupportUnsupported, kernel.SupportUnknown)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRow(`SELECT overrides_json FROM model_catalog WHERE id=?`, id).Scan(&raw); err != nil {
		return fmt.Errorf("catalog route %q: %w", id, err)
	}
	var overrides modelOverrides
	if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
		return fmt.Errorf("catalog route %q overrides: %w", id, err)
	}
	if overrides.Capabilities == nil {
		overrides.Capabilities = map[string]kernel.SupportState{}
	}
	if state == kernel.SupportUnknown {
		delete(overrides.Capabilities, capability)
	} else {
		overrides.Capabilities[capability] = state
	}
	encoded, err := json.Marshal(overrides)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE model_catalog SET overrides_json=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, string(encoded), id); err != nil {
		return err
	}
	return tx.Commit()
}
