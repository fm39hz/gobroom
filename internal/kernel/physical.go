package kernel

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fm39hz/gobroom/internal/jsonvalue"
	"github.com/fm39hz/gobroom/internal/normalize"
)

// SupportState describes capability evidence. Unknown is deliberately not
// silently treated as supported or unsupported.
type SupportState string

const (
	SupportUnknown     SupportState = "unknown"
	SupportUnsupported SupportState = "unsupported"
	SupportNative      SupportState = "native"
	SupportEmulated    SupportState = "emulated"
	SupportConditional SupportState = "conditional"
)

type Capability struct {
	State       SupportState    `json:"state"`
	Formats     []string        `json:"formats,omitempty"`
	MaxItems    int             `json:"maxItems,omitempty"`
	Constraints json.RawMessage `json:"constraints,omitempty"`
}

type CapabilityProfile map[string]Capability

type TokenLimits struct {
	MaxInputTokens  int64  `json:"maxInputTokens,omitempty"`
	MaxOutputTokens int64  `json:"maxOutputTokens,omitempty"`
	MaxTotalTokens  int64  `json:"maxTotalTokens,omitempty"`
	Tokenizer       string `json:"tokenizer,omitempty"`
	CountingMode    string `json:"countingMode,omitempty"`
}

type SourceFidelity string

const (
	FidelityExact      SourceFidelity = "exact"
	FidelityAlias      SourceFidelity = "alias"
	FidelityCompatible SourceFidelity = "compatible"
	FidelityDynamic    SourceFidelity = "dynamic"
	FidelityUnknown    SourceFidelity = "unknown"
)

type Evidence struct {
	Source     string    `json:"source"`
	Confidence float64   `json:"confidence,omitempty"`
	ObservedAt time.Time `json:"observedAt,omitempty"`
	ExpiresAt  time.Time `json:"expiresAt,omitempty"`
	Note       string    `json:"note,omitempty"`
}

type PhysicalIdentity struct {
	CanonicalName string `json:"canonicalName"`
	Family        string `json:"family,omitempty"`
	Revision      string `json:"revision,omitempty"`
	Pinned        bool   `json:"pinned,omitempty"`
}

type ProfileProjection struct {
	Declared          CapabilityProfile   `json:"declared"`
	Guaranteed        CapabilityProfile   `json:"guaranteed"`
	Available         CapabilityProfile   `json:"available"`
	Limits            TokenLimits         `json:"guaranteedLimits"`
	AvailableLimits   TokenLimits         `json:"availableLimits"`
	CapabilitySources map[string][]string `json:"capabilitySources,omitempty"`
	LimitSources      map[string][]string `json:"limitSources,omitempty"`
}

// ProjectProfiles derives semantic projections from active source routes. A
// guaranteed capability is present on every route; an available capability is
// present on at least one route. Limits are conservative for guaranteed use
// and optimistic only for the explicitly available view.
func ProjectProfiles(declared CapabilityProfile, routes []Route) ProfileProjection {
	projection := ProfileProjection{Declared: CapabilityProfile{}, Guaranteed: CapabilityProfile{}, Available: CapabilityProfile{}, CapabilitySources: map[string][]string{}, LimitSources: map[string][]string{}}
	if len(routes) == 0 {
		for name, capability := range declared {
			projection.Declared[name] = capability
		}
		return projection
	}
	for name, capability := range declared {
		projection.Declared[name] = capability
	}
	availableNames := map[string]bool{}
	for _, route := range routes {
		for name := range route.Profile {
			availableNames[name] = true
			projection.CapabilitySources[name] = append(projection.CapabilitySources[name], route.ID)
		}
	}
	for name := range declared {
		availableNames[name] = true
	}
	for name := range availableNames {
		available := SupportUnsupported
		guaranteed := SupportNative
		for _, route := range routes {
			capability, ok := route.Profile[name]
			state := SupportUnknown
			if ok && capability.State != "" {
				state = capability.State
			}
			if capabilityRank(state) > capabilityRank(available) {
				available = state
			}
			guaranteed = restrictiveSupport(guaranteed, state)
		}
		projection.Available[name] = Capability{State: available}
		projection.Guaranteed[name] = Capability{State: guaranteed}
	}
	projection.Limits, projection.AvailableLimits = projectLimits(routes)
	for _, route := range routes {
		if route.Limits.MaxInputTokens > 0 {
			projection.LimitSources["maxInputTokens"] = append(projection.LimitSources["maxInputTokens"], route.ID)
		}
		if route.Limits.MaxOutputTokens > 0 {
			projection.LimitSources["maxOutputTokens"] = append(projection.LimitSources["maxOutputTokens"], route.ID)
		}
		if route.Limits.MaxTotalTokens > 0 {
			projection.LimitSources["maxTotalTokens"] = append(projection.LimitSources["maxTotalTokens"], route.ID)
		}
	}
	return projection
}

func restrictiveSupport(left, right SupportState) SupportState {
	if left == SupportUnsupported || right == SupportUnsupported {
		return SupportUnsupported
	}
	if left == SupportUnknown || right == SupportUnknown {
		return SupportUnknown
	}
	if left == SupportConditional || right == SupportConditional {
		return SupportConditional
	}
	if left == SupportEmulated || right == SupportEmulated {
		return SupportEmulated
	}
	return SupportNative
}

func capabilityRank(state SupportState) int {
	switch state {
	case SupportNative:
		return 5
	case SupportEmulated:
		return 4
	case SupportConditional:
		return 3
	case SupportUnsupported:
		return -1
	default:
		return 0
	}
}

func projectLimits(routes []Route) (TokenLimits, TokenLimits) {
	var guaranteed, available TokenLimits
	if len(routes) > 0 {
		guaranteed = routes[0].Limits
	}
	for _, route := range routes {
		limits := route.Limits
		guaranteed.MaxInputTokens = min(guaranteed.MaxInputTokens, limits.MaxInputTokens)
		guaranteed.MaxOutputTokens = min(guaranteed.MaxOutputTokens, limits.MaxOutputTokens)
		guaranteed.MaxTotalTokens = min(guaranteed.MaxTotalTokens, limits.MaxTotalTokens)
		available.MaxInputTokens = max(available.MaxInputTokens, limits.MaxInputTokens)
		available.MaxOutputTokens = max(available.MaxOutputTokens, limits.MaxOutputTokens)
		available.MaxTotalTokens = max(available.MaxTotalTokens, limits.MaxTotalTokens)
	}
	guaranteed.Tokenizer, guaranteed.CountingMode = "", ""
	return guaranteed, available
}

func CapabilityNames(profile CapabilityProfile) []string {
	result := make([]string, 0, len(profile))
	for name := range profile {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

const (
	CapabilityVision    = "input.image"
	CapabilityAudio     = "input.audio"
	CapabilityVideo     = "input.video"
	CapabilityPDF       = "input.pdf"
	CapabilityTools     = "tools.function"
	CapabilityReasoning = "reasoning"
)

type RequestRequirements struct {
	Operation                normalize.Operation
	OperationContractVersion uint64
	Capabilities             []string
	Features                 []normalize.FeatureRequirement
	Streaming                bool
	Reasoning                bool
	MinimumContextTokens     int64
	RequireExactEffort       bool
	ReasoningEffort          string
	EstimatedInputTokens     int64
	ReservedOutputTokens     int64
}

func CompileRequirements(req NormalizedRequest) RequestRequirements {
	result := RequestRequirements{Operation: req.Operation, OperationContractVersion: req.OperationContractVersion, Features: append([]normalize.FeatureRequirement(nil), req.Requirements...), Streaming: req.Stream, Reasoning: req.Thinking.Effort != "" || req.Thinking.Mode == "level" || req.Thinking.Mode == "budget", EstimatedInputTokens: estimateInputTokens(req), ReservedOutputTokens: requestedOutputTokens(req)}
	result.MinimumContextTokens = req.MinimumContextTokens
	result.ReasoningEffort = req.Thinking.Effort
	result.RequireExactEffort = req.RequireExactEffort || (req.MinimumContextTokens > 0 && req.Thinking.Effort != "")
	if req.Modalities.Vision {
		result.Capabilities = append(result.Capabilities, CapabilityVision)
	}
	if req.Modalities.AudioInput {
		result.Capabilities = append(result.Capabilities, CapabilityAudio)
	}
	if req.Modalities.VideoInput {
		result.Capabilities = append(result.Capabilities, CapabilityVideo)
	}
	if req.Modalities.PDF {
		result.Capabilities = append(result.Capabilities, CapabilityPDF)
	}
	if len(req.Tools) > 0 {
		result.Capabilities = append(result.Capabilities, CapabilityTools)
	}
	return result
}

func estimateInputTokens(req NormalizedRequest) int64 {
	if len(req.Raw) == 0 {
		return int64(len(req.Messages) * 16)
	}
	data, _ := json.Marshal(req.Raw)
	count, size := inlineMedia(req.Raw)
	return int64((max(len(data)-size, 0)+3)/4 + count*mediaTokens)
}

func requestedOutputTokens(req NormalizedRequest) int64 {
	if value := req.Generation.MaxOutputTokens; value != nil && *value > 0 {
		return int64(*value)
	}
	return 0
}

// Eligible evaluates typed profile evidence. A typed profile is conservative:
// unknown, emulated and conditional cannot satisfy a hard requirement unless
// a future evaluator explicitly implements their translation/conditions.
func Eligible(route Route, requirements RequestRequirements) (bool, string) {
	if len(route.Profile) > 0 {
		for _, capability := range requirements.Capabilities {
			item, ok := route.Profile[capability]
			if !ok || item.State != SupportNative {
				return false, capability + " lacks a native, unconditional implementation"
			}
		}
	} else if len(requirements.Capabilities) > 0 {
		return false, "typed capability profile is unknown"
	}
	limits := route.Limits
	if requirements.MinimumContextTokens < 0 {
		return false, "minimum context tokens must be nonnegative"
	}
	if requirements.MinimumContextTokens > 0 {
		if limits.MaxTotalTokens <= 0 {
			return false, "route context window is unknown"
		}
		if limits.MaxTotalTokens < requirements.MinimumContextTokens {
			return false, "route context window is below requested minimum"
		}
	}
	if requirements.RequireExactEffort && !supportsExactEffort(route.Profile[CapabilityReasoning], requirements.ReasoningEffort) {
		return false, "route lacks native evidence for requested reasoning effort"
	}
	if limits.MaxInputTokens > 0 && requirements.EstimatedInputTokens > limits.MaxInputTokens {
		return false, "input exceeds route limit"
	}
	if limits.MaxOutputTokens > 0 && requirements.ReservedOutputTokens > limits.MaxOutputTokens {
		return false, "output exceeds route limit"
	}
	if limits.MaxTotalTokens > 0 && requirements.EstimatedInputTokens > limits.MaxTotalTokens-requirements.ReservedOutputTokens {
		return false, "total tokens exceed route limit"
	}
	return true, ""
}

func supportsExactEffort(capability Capability, effort string) bool {
	if capability.State != SupportNative || strings.TrimSpace(effort) == "" {
		return false
	}
	var constraints struct {
		Supported *bool    `json:"supported"`
		Effort    []string `json:"effort"`
		Toggle    *bool    `json:"toggle"`
	}
	if err := jsonvalue.UnmarshalStrict(capability.Constraints, &constraints); err != nil || (constraints.Supported != nil && !*constraints.Supported) {
		return false
	}
	return slices.Contains(constraints.Effort, effort)
}
