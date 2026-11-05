package opencodefree

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"strings"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type modelsSource struct{ base *provider.HTTPJSONModelSource }

func newModelsSource() (*modelsSource, error) {
	base, err := provider.NewHTTPJSONModelSource(provider.HTTPJSONModelSourceOptions{ItemsPath: "/data", IDPath: "/id", MetadataPaths: map[string]string{"nativeCapabilities": "/capabilities", "nativeLimit": "/limit", "nativeModalities": "/modalities"}, Completeness: provider.HTTPJSONModelCompleteness{Mode: "single-page"}, MaxModels: 4096})
	if err != nil {
		return nil, err
	}
	return &modelsSource{base: base}, nil
}
func (*modelsSource) ID() string { return "opencode-free-models" }
func (s *modelsSource) List(ctx context.Context, input provider.ModelSourceInput) ([]provider.ModelDescriptor, error) {
	result, err := s.ListSnapshot(ctx, input)
	return result.Models, err
}
func (s *modelsSource) Test(ctx context.Context, input provider.ModelSourceInput) ([]provider.ModelDescriptor, error) {
	return s.List(ctx, input)
}
func (s *modelsSource) TestSnapshot(ctx context.Context, input provider.ModelSourceInput) (provider.ModelCatalogSnapshot, error) {
	return s.ListSnapshot(ctx, input)
}
func (s *modelsSource) ListSnapshot(ctx context.Context, input provider.ModelSourceInput) (provider.ModelCatalogSnapshot, error) {
	snapshot, err := s.base.ListSnapshot(ctx, input)
	if err != nil {
		return snapshot, err
	}
	free := make([]provider.ModelDescriptor, 0, len(snapshot.Models))
	for _, model := range snapshot.Models {
		if strings.HasSuffix(model.ID, "-free") || model.ID == "big-pickle" {
			if err := bindProfile(&model); err != nil {
				return provider.ModelCatalogSnapshot{}, err
			}
			free = append(free, model)
		}
	}
	snapshot.Models = free
	return snapshot, nil
}

func bindProfile(model *provider.ModelDescriptor) error {
	var caps struct {
		Tools struct {
			Supported *bool `json:"supported"`
		} `json:"tools"`
		Reasoning struct {
			Supported *bool    `json:"supported"`
			Effort    []string `json:"effort,omitempty"`
			Toggle    *bool    `json:"toggle,omitempty"`
		} `json:"reasoning"`
	}
	var modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	}
	var limits struct {
		Context int64 `json:"context"`
		Output  int64 `json:"output"`
	}
	bind := func(key string, target any) error {
		raw, ok := model.Metadata[key]
		if !ok {
			return nil
		}
		data, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, target)
	}
	if err := bind("nativeCapabilities", &caps); err != nil {
		return fmt.Errorf("invalid catalog capability schema")
	}
	if err := bind("nativeLimit", &limits); err != nil || limits.Context < 0 || limits.Output < 0 {
		return fmt.Errorf("invalid catalog limit schema")
	}
	if err := bind("nativeModalities", &modalities); err != nil {
		return fmt.Errorf("invalid catalog modality schema")
	}
	profile := provider.CapabilityProfile{}
	if caps.Tools.Supported != nil {
		state := provider.SupportUnsupported
		if *caps.Tools.Supported {
			state = provider.SupportNative
		}
		profile["tools.function"] = provider.Capability{State: state}
	}
	if caps.Reasoning.Supported != nil {
		state := provider.SupportUnsupported
		if *caps.Reasoning.Supported {
			state = provider.SupportNative
		}
		constraints, _ := json.Marshal(caps.Reasoning)
		profile["reasoning"] = provider.Capability{State: state, Constraints: constraints}
	}
	for _, format := range modalities.Input {
		media, _, err := mime.ParseMediaType(format)
		if err != nil {
			continue
		}
		major, _, _ := strings.Cut(media, "/")
		key := ""
		switch major {
		case "image":
			key = "input.image"
		case "audio":
			key = "input.audio"
		case "video":
			key = "input.video"
		}
		if key != "" {
			capability := profile[key]
			capability.State = provider.SupportNative
			capability.Formats = append(capability.Formats, format)
			profile[key] = capability
		}
	}
	if len(profile) > 0 {
		model.Profile = profile
	}
	model.Limits = provider.TokenLimits{MaxTotalTokens: limits.Context, MaxOutputTokens: limits.Output}
	return nil
}
