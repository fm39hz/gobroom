package modelgraph

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

// IdentityResolver resolves one exact provider source without performing I/O.
type IdentityResolver interface {
	Resolve(IdentityInput) (IdentityResolution, error)
}

type ResolutionState string

const (
	ResolutionResolved   ResolutionState = "resolved"
	ResolutionUnresolved ResolutionState = "unresolved"
	ResolutionDynamic    ResolutionState = "dynamic"
)

type IdentityFidelity string

const (
	IdentityFidelityExplicit  IdentityFidelity = "explicit"
	IdentityFidelityDeclared  IdentityFidelity = "provider-declared"
	IdentityFidelityRule      IdentityFidelity = "versioned-rule"
	IdentityFidelitySingleton IdentityFidelity = "singleton"
)

type IdentityReason string

const (
	IdentityReasonOverride  IdentityReason = "pinned-override"
	IdentityReasonDeclared  IdentityReason = "provider-declaration"
	IdentityReasonRule      IdentityReason = "exact-rule-match"
	IdentityReasonDynamic   IdentityReason = "dynamic-source"
	IdentityReasonSingleton IdentityReason = "no-authoritative-identity-evidence"
)

type IdentityEvidence struct {
	Kind       string `json:"kind"`
	Reference  string `json:"reference"`
	Version    string `json:"version"`
	Confidence string `json:"confidence"`
}

type IdentityRuleRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// Variant fields participate in singleton identity; dynamic models are never
// merged using declarations or aliases.
type IdentityVariant struct {
	Revision     string `json:"revision"`
	Quantization string `json:"quantization"`
	Variant      string `json:"variant"`
	Dynamic      bool   `json:"dynamic"`
}

type IdentityRuleBinding struct {
	Source          ProviderModelKey `json:"source"`
	CanonicalKey    string           `json:"canonicalKey"`
	Evidence        IdentityEvidence `json:"evidence"`
	Variant         IdentityVariant  `json:"variant"`
	VariantAttested bool             `json:"variantAttested"`
}

// Bindings are exact typed source identities, never display-name heuristics.
type IdentityRuleMetadata struct {
	Reference IdentityRuleRef       `json:"reference"`
	Bindings  []IdentityRuleBinding `json:"bindings"`
}

type IdentityInput struct {
	Source               SourceKey             `json:"source"`
	Override             *IdentityOverride     `json:"override,omitempty"`
	ProviderCanonicalKey string                `json:"providerCanonicalKey,omitempty"`
	ProviderEvidence     *IdentityEvidence     `json:"providerEvidence,omitempty"`
	ProviderVariant      *IdentityVariant      `json:"providerVariant,omitempty"`
	Rule                 *IdentityRuleMetadata `json:"rule,omitempty"`
	RuleReference        *IdentityRuleRef      `json:"ruleReference,omitempty"`
	Variant              IdentityVariant       `json:"variant"`
}

type IdentityResolution struct {
	CanonicalKey string              `json:"canonicalKey"`
	GroupingKey  string              `json:"groupingKey"`
	Variant      IdentityVariant     `json:"variant"`
	PhysicalID   PhysicalID          `json:"physicalId,omitempty"`
	State        ResolutionState     `json:"state"`
	Ownership    MembershipOwnership `json:"ownership"`
	Rule         IdentityRuleRef     `json:"rule"`
	Evidence     []IdentityEvidence  `json:"evidence"`
	Fidelity     IdentityFidelity    `json:"fidelity"`
	Reason       IdentityReason      `json:"reason"`
}

var ErrInvalidIdentityInput = errors.New("invalid identity input")
var ErrConflictingIdentityBindings = errors.New("conflicting exact identity bindings")

// DefaultIdentityResolver is pure and deterministic.
type DefaultIdentityResolver struct{}

func (DefaultIdentityResolver) Resolve(in IdentityInput) (IdentityResolution, error) {
	if strings.TrimSpace(string(in.Source.Model.ProviderID)) == "" || strings.TrimSpace(string(in.Source.Model.UpstreamID)) == "" || strings.TrimSpace(string(in.Source.ConnectionID)) == "" {
		return IdentityResolution{}, ErrInvalidIdentityInput
	}
	out := IdentityResolution{CanonicalKey: singletonKey(in.Source.Model, in.Variant), Variant: in.Variant, State: ResolutionUnresolved, Ownership: MembershipAutomatic, Fidelity: IdentityFidelitySingleton, Reason: IdentityReasonSingleton}
	if in.Variant.Dynamic {
		out.State, out.Reason = ResolutionDynamic, IdentityReasonDynamic
	}
	if in.Override != nil && in.Override.Source == in.Source.Model && in.Override.Pinned {
		if strings.TrimSpace(in.Override.CanonicalKey) == "" || !validTaggedID(string(in.Override.PhysicalID), "phy_") || strings.TrimSpace(string(in.Override.Revision)) == "" {
			return IdentityResolution{}, ErrInvalidIdentityInput
		}
		out.CanonicalKey, out.PhysicalID = in.Override.CanonicalKey, in.Override.PhysicalID
		if !in.Variant.Dynamic {
			out.State = ResolutionResolved
		}
		out.Ownership, out.Fidelity, out.Reason = MembershipExplicit, IdentityFidelityExplicit, IdentityReasonOverride
		return finalizeIdentity(in, out), nil
	}
	if !in.Variant.Dynamic && in.ProviderEvidence != nil && meaningfulEvidence(*in.ProviderEvidence) && strings.TrimSpace(in.ProviderCanonicalKey) != "" && variantAttested(in.Variant, in.ProviderVariant) {
		out.CanonicalKey, out.State, out.Fidelity, out.Reason = in.ProviderCanonicalKey, ResolutionResolved, IdentityFidelityDeclared, IdentityReasonDeclared
		out.Evidence = []IdentityEvidence{*in.ProviderEvidence}
		return finalizeIdentity(in, out), nil
	}
	if !in.Variant.Dynamic && in.Rule != nil && validRuleRef(in.Rule.Reference) && (in.RuleReference == nil || *in.RuleReference == in.Rule.Reference) {
		var match *IdentityRuleBinding
		var exactCanonical string
		for i := range in.Rule.Bindings {
			binding := &in.Rule.Bindings[i]
			if binding.Source != in.Source.Model || strings.TrimSpace(binding.CanonicalKey) == "" {
				continue
			}
			if exactCanonical != "" && exactCanonical != binding.CanonicalKey {
				return IdentityResolution{}, ErrConflictingIdentityBindings
			}
			exactCanonical = binding.CanonicalKey
			if !variantAttested(in.Variant, identityVariantPtr(binding)) {
				continue
			}
			if match != nil && match.Evidence != binding.Evidence {
				return IdentityResolution{}, ErrConflictingIdentityBindings
			}
			match = binding
		}
		if match != nil {
			out.CanonicalKey, out.State, out.Rule = match.CanonicalKey, ResolutionResolved, in.Rule.Reference
			evidence := match.Evidence
			if !meaningfulEvidence(evidence) {
				evidence = IdentityEvidence{Kind: "identity-rule", Reference: in.Rule.Reference.ID, Version: in.Rule.Reference.Version}
			}
			out.Fidelity, out.Reason, out.Evidence = IdentityFidelityRule, IdentityReasonRule, []IdentityEvidence{evidence}
			return finalizeIdentity(in, out), nil
		}
	}
	return finalizeIdentity(in, out), nil
}

// GroupingKey is authoritative for automatic membership lookup. CanonicalKey
// remains an asserted human/provider label and must never be used as that key.
func finalizeIdentity(in IdentityInput, out IdentityResolution) IdentityResolution {
	namespace := "canonical"
	if out.Fidelity == IdentityFidelitySingleton {
		namespace = "unresolved-singleton"
	}
	if in.Variant.Dynamic && out.Fidelity != IdentityFidelityExplicit {
		namespace = "dynamic-singleton"
	}
	identity := struct {
		Namespace    string           `json:"namespace"`
		Source       ProviderModelKey `json:"source,omitempty"`
		CanonicalKey string           `json:"canonicalKey"`
		Variant      IdentityVariant  `json:"variant"`
	}{Namespace: namespace, CanonicalKey: out.CanonicalKey, Variant: in.Variant}
	if namespace != "canonical" {
		identity.Source = in.Source.Model
	}
	encoded, _ := json.Marshal(identity)
	digest := sha256.Sum256(encoded)
	out.GroupingKey = hex.EncodeToString(digest[:])
	return out
}

func validRuleRef(ref IdentityRuleRef) bool {
	return strings.TrimSpace(ref.ID) != "" && strings.TrimSpace(ref.Version) != ""
}

func meaningfulEvidence(evidence IdentityEvidence) bool {
	return strings.TrimSpace(evidence.Kind) != "" && strings.TrimSpace(evidence.Reference) != ""
}

func singletonKey(model ProviderModelKey, variant IdentityVariant) string {
	identity := struct {
		Provider     ProviderID      `json:"provider"`
		Upstream     UpstreamModelID `json:"upstream"`
		Variant      string          `json:"variant"`
		Revision     string          `json:"revision"`
		Quantization string          `json:"quantization"`
	}{model.ProviderID, model.UpstreamID, variant.Variant, variant.Revision, variant.Quantization}
	encoded, _ := json.Marshal(identity)
	digest := sha256.Sum256(encoded)
	return "singleton:" + hex.EncodeToString(digest[:])
}

func variantAttested(requested IdentityVariant, attested *IdentityVariant) bool {
	if requested.Variant == "" && requested.Revision == "" && requested.Quantization == "" {
		return true
	}
	return attested != nil && attested.Variant == requested.Variant && attested.Revision == requested.Revision && attested.Quantization == requested.Quantization && !attested.Dynamic
}

func identityVariantPtr(binding *IdentityRuleBinding) *IdentityVariant {
	if !binding.VariantAttested {
		return nil
	}
	return &binding.Variant
}
