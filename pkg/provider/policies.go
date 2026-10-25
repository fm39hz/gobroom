package provider

import "github.com/fm39hz/gobroom/internal/kernel"

// Policy modules use the same exact contracts as built-in strategies. Aliases
// preserve method identity; no parallel SDK model or scheduler is introduced.
type Strategy = kernel.Strategy
type StrategyDefinition = kernel.StrategyDefinition
type StrategyPrimitive = kernel.StrategyPrimitive
type StrategyOptionDefinition = kernel.StrategyOptionDefinition
type StrategyOptionType = kernel.StrategyOptionType
type StrategyState = kernel.StrategyState
type StrategyFailure = kernel.StrategyFailure
type FailureAction = kernel.FailureAction
type MemberRef = kernel.MemberRef
type MemberKind = kernel.MemberKind
type SourceFidelity = kernel.SourceFidelity
type Evidence = kernel.Evidence

const (
	StrategyExtensionKind = kernel.StrategyExtensionKind
	StrategyOptionInteger = kernel.StrategyOptionInteger
	MemberModel           = kernel.MemberModel
	MemberRoute           = kernel.MemberRoute
	MemberRouteGroup      = kernel.MemberRouteGroup
	FailureContinue       = kernel.FailureContinue
	FailureStop           = kernel.FailureStop
	FeatureEvaluatorKind  = kernel.FeatureEvaluatorKind
)

func StrategyRef(id string, version uint64) Ref { return kernel.StrategyRef(id, version) }
func AppendFeatureRequirement(request *NormalizedRequest, requirement FeatureRequirement) error {
	return kernel.AppendFeatureRequirement(request, requirement)
}
