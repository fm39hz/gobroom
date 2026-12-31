package provider

import (
	"math"
	"slices"

	"github.com/fm39hz/gobroom/internal/kernel"
)

// publishedModelEvidence reads the capability fields that OpenRouter-style
// catalogs add to an OpenAI model row. Only an explicit list is evidence: a
// parameter absent from a published list is unsupported, while an absent or
// malformed list leaves every capability it would describe unknown.
func publishedModelEvidence(row map[string]any) (kernel.CapabilityProfile, kernel.TokenLimits) {
	profile := kernel.CapabilityProfile{}
	declare := func(values []string, value, capability string) {
		state := kernel.SupportUnsupported
		if slices.Contains(values, value) {
			state = kernel.SupportNative
		}
		profile[capability] = kernel.Capability{State: state}
	}
	if parameters, ok := stringList(row["supported_parameters"]); ok {
		declare(parameters, "tools", kernel.CapabilityTools)
		declare(parameters, "reasoning", kernel.CapabilityReasoning)
	}
	if architecture, ok := row["architecture"].(map[string]any); ok {
		if modalities, ok := stringList(architecture["input_modalities"]); ok {
			declare(modalities, "image", kernel.CapabilityVision)
			declare(modalities, "audio", kernel.CapabilityAudio)
			declare(modalities, "video", kernel.CapabilityVideo)
		}
	}
	var limits kernel.TokenLimits
	if context, ok := row["context_length"].(float64); ok && context > 0 && context == math.Trunc(context) && context <= 1<<53 {
		limits.MaxTotalTokens = int64(context)
	}
	if len(profile) == 0 {
		return nil, limits
	}
	return profile, limits
}

func stringList(value any) ([]string, bool) {
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return nil, false
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		result = append(result, text)
	}
	return result, true
}
