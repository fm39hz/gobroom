package discovery

import (
	"context"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

// Explicit connection probes can use observations without model inventory or a
// public graph. No fallback/discovery is performed; current schemas and scope
// are resolved by exactly the same binder used for normal serving snapshots.
func (s Service) probeModelExecutionValues(ctx context.Context, binding store.CredentialBinding, node store.ProviderNode, externalID string) ([]extensions.ModelExecutionValue, error) {
	observation, err := s.Store.ReadModelExecutionObservation(ctx, binding, node, externalID)
	if err != nil {
		return nil, err
	}
	modelsBinding := s.Bindings[provider.RuntimeBindingKey(node.DefinitionRef(), provider.OperationModels)]
	return s.Catalog.BindModelExecutionValues(observation, modelsBinding.DefinitionFingerprint)
}

func (s Service) validateProbeDispatch(ctx context.Context, lease *kernel.CredentialLease, route kernel.Route, binding store.CredentialBinding, node store.ProviderNode) error {
	if err := lease.ValidateForDispatch(ctx, kernel.CredentialLeaseScopeForRoute(route)); err != nil {
		return err
	}
	return s.Store.ValidateModelExecutionScope(ctx, binding, node)
}
