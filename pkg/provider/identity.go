package provider

import "github.com/fm39hz/gobroom/internal/modelgraph"

// Identity contracts are shared with the domain resolver. A provider module can
// supply exact identity evidence without parsing display prefixes or importing
// internal packages. Runtime registration and reconciliation use separate APIs.
type ProviderID = modelgraph.ProviderID
type ConnectionID = modelgraph.ConnectionID
type UpstreamModelID = modelgraph.UpstreamModelID
type PhysicalID = modelgraph.PhysicalID
type ProviderModelKey = modelgraph.ProviderModelKey
type SourceKey = modelgraph.SourceKey
type IdentityOverride = modelgraph.IdentityOverride
type IdentityResolver = modelgraph.IdentityResolver
type DefaultIdentityResolver = modelgraph.DefaultIdentityResolver
type IdentityInput = modelgraph.IdentityInput
type IdentityResolution = modelgraph.IdentityResolution
type IdentityEvidence = modelgraph.IdentityEvidence
type IdentityVariant = modelgraph.IdentityVariant
type IdentityRuleRef = modelgraph.IdentityRuleRef
type IdentityRuleBinding = modelgraph.IdentityRuleBinding
type IdentityRuleMetadata = modelgraph.IdentityRuleMetadata
type ResolutionState = modelgraph.ResolutionState

const (
	ResolutionResolved   = modelgraph.ResolutionResolved
	ResolutionUnresolved = modelgraph.ResolutionUnresolved
	ResolutionDynamic    = modelgraph.ResolutionDynamic
)
