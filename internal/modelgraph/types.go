package modelgraph

import (
	"crypto/rand"
	"errors"
)

type ProviderID string
type ConnectionID string
type UpstreamModelID string
type PhysicalID string
type ComboID string
type ConfigRevision string

type ProviderModelKey struct {
	ProviderID ProviderID      `json:"providerId"`
	UpstreamID UpstreamModelID `json:"upstreamId"`
}

type SourceKey struct {
	Model        ProviderModelKey `json:"model"`
	ConnectionID ConnectionID     `json:"connectionId"`
}

type MembershipOwnership string

const (
	MembershipAutomatic MembershipOwnership = "automatic"
	MembershipExplicit  MembershipOwnership = "explicit"
)

type IdentityOverride struct {
	Source       ProviderModelKey `json:"source"`
	PhysicalID   PhysicalID       `json:"physicalId"`
	CanonicalKey string           `json:"canonicalKey"`
	Revision     ConfigRevision   `json:"revision"`
	Pinned       bool             `json:"pinned"`
}

type ModelReferenceKind string

const (
	ModelReferencePhysical ModelReferenceKind = "physical"
	ModelReferenceCombo    ModelReferenceKind = "combo"
)

// ModelReference is a tagged graph edge. Construct it with one of the checked constructors.
type ModelReference struct {
	Kind ModelReferenceKind `json:"kind"`
	ID   string             `json:"id"`
}

func NewPhysicalReference(id PhysicalID) (ModelReference, error) {
	if !validTaggedID(string(id), "phy_") {
		return ModelReference{}, errors.New("physical reference requires a phy_ ID")
	}
	return ModelReference{Kind: ModelReferencePhysical, ID: string(id)}, nil
}

func NewComboReference(id ComboID) (ModelReference, error) {
	if !validTaggedID(string(id), "cmb_") {
		return ModelReference{}, errors.New("combo reference requires a cmb_ ID")
	}
	return ModelReference{Kind: ModelReferenceCombo, ID: string(id)}, nil
}

func NewPhysicalID() PhysicalID { return PhysicalID("phy_" + rand.Text()) }
func NewComboID() ComboID       { return ComboID("cmb_" + rand.Text()) }

func (r ModelReference) Validate() error {
	switch r.Kind {
	case ModelReferencePhysical:
		if !validTaggedID(r.ID, "phy_") {
			return errors.New("physical reference requires a phy_ ID")
		}
	case ModelReferenceCombo:
		if !validTaggedID(r.ID, "cmb_") {
			return errors.New("combo reference requires a cmb_ ID")
		}
	default:
		return errors.New("unknown model reference kind")
	}
	return nil
}

func validTaggedID(id, prefix string) bool {
	if len(id) <= len(prefix) || id[:len(prefix)] != prefix {
		return false
	}
	suffix := id[len(prefix):]
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
