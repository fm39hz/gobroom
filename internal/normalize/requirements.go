package normalize

// ExplicitFeatureRequirements keeps caller/transform intent while discarding
// requirements previously derived by operation preparation. The private origin
// flag survives canonical cloning but is never a client JSON field.
func ExplicitFeatureRequirements(requirements []FeatureRequirement) []FeatureRequirement {
	var result []FeatureRequirement
	for _, requirement := range requirements {
		if !requirement.derived {
			requirement.Constraints = append([]byte(nil), requirement.Constraints...)
			result = append(result, requirement)
		}
	}
	return result
}

// CompiledFeatureRequirements binds freshly generated facts to this preparation
// while preserving any equal explicit intent. A later preparation can replace
// generated facts without deleting constraints declared by a caller/module.
func CompiledFeatureRequirements(compiled, explicit []FeatureRequirement) []FeatureRequirement {
	if len(compiled) == 0 && len(explicit) == 0 {
		return nil
	}
	key := func(requirement FeatureRequirement) string {
		return requirement.Ref.Key() + "\x00" + string(requirement.Constraints)
	}
	seen := make(map[string]bool, len(compiled)+len(explicit))
	result := make([]FeatureRequirement, 0, len(compiled)+len(explicit))
	appendRequirement := func(requirement FeatureRequirement, derived bool) {
		identity := key(requirement)
		if seen[identity] {
			return
		}
		seen[identity] = true
		requirement.derived = derived
		requirement.Constraints = append([]byte(nil), requirement.Constraints...)
		result = append(result, requirement)
	}
	for _, requirement := range explicit {
		appendRequirement(requirement, false)
	}
	for _, requirement := range compiled {
		appendRequirement(requirement, true)
	}
	return result
}
