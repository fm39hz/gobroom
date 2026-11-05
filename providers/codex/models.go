package codex

import (
	"context"

	"github.com/fm39hz/gobroom/pkg/provider"
)

const modelsSourceID = "codex-static-candidates"

type candidateModels struct{}

func (candidateModels) ID() string { return modelsSourceID }

func (candidateModels) StaticCatalog() bool { return true }

func (candidateModels) List(ctx context.Context, _ provider.ModelSourceInput) ([]provider.ModelDescriptor, error) {
	snapshot, err := (candidateModels{}).ListSnapshot(ctx, provider.ModelSourceInput{})
	return snapshot.Models, err
}

func (candidateModels) ListSnapshot(ctx context.Context, _ provider.ModelSourceInput) (provider.ModelCatalogSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return provider.ModelCatalogSnapshot{}, err
	}
	models := []provider.ModelDescriptor{
		candidate("gpt-5.6-luna"),
		candidate("gpt-5.6-sol"),
		candidate("gpt-5.6-terra"),
	}
	return provider.ModelCatalogSnapshot{Models: models, Complete: true, Evidence: provider.ModelCatalogProviderRegistry}, nil
}

func candidate(id string) provider.ModelDescriptor {
	return provider.ModelDescriptor{
		ID:          id,
		DisplayName: id + " (static candidate; access unverified)",
		Profile: provider.CapabilityProfile{
			"tools.function": {State: provider.SupportNative},
			"reasoning":      {State: provider.SupportNative},
		},
		Metadata: map[string]any{"catalogEvidence": "static_candidate", "inferenceVerified": false},
	}
}
