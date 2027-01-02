package daemon

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/discovery"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

func (d *Daemon) controlProvidersList(_ context.Context, _ control.None) ([]control.Provider, error) {
	items, err := d.store.ProviderNodes()
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (d *Daemon) controlProvidersCatalog(_ context.Context, _ control.None) ([]control.ProviderDefinition, error) {
	if d.providerRegistry == nil {
		return nil, control.Fail(control.CodeUnavailable, "provider definitions unavailable")
	}
	return d.providerCatalog, nil
}

func (d *Daemon) controlProvidersRefreshModels(ctx context.Context, input control.RefreshModelsInput) (control.RefreshResult, error) {
	if input.NodeID == "" {
		return control.RefreshResult{}, control.Fail(control.CodeInvalidParams, "nodeID is required")
	}
	service := d.discoveryService(nil)
	var result discovery.Result
	var err error
	if input.ConnectionID == "" {
		if input.ModelIDs != nil || input.EntitlementsOnly {
			return control.RefreshResult{}, control.Fail(control.CodeInvalidParams, "selective or entitlements-only model import requires a connection ID")
		}
		result, err = service.RefreshNode(ctx, input.NodeID)
	} else {
		result, err = service.ImportConnectionModels(ctx, input.NodeID, input.ConnectionID, discovery.ModelImportOptions{ModelIDs: input.ModelIDs, EntitlementsOnly: input.EntitlementsOnly})
	}
	if err != nil {
		return control.RefreshResult{}, err
	}
	if input.Reconcile && !input.EntitlementsOnly {
		report, err := d.store.ReconcilePhysicalModels()
		if err != nil {
			return control.RefreshResult{}, control.Fail(control.CodeFailed, "catalog refreshed; Physical reconciliation failed: "+err.Error())
		}
		result.Reconcile = &report
	}
	if result.Evidence == provider.ModelCatalogConnectionObserved {
		availableModels := make(map[string]struct{}, len(result.ModelIDs))
		for _, modelID := range result.ModelIDs {
			availableModels[modelID] = struct{}{}
		}
		for _, route := range d.kernel.Snapshots.Load().Routes {
			if route.NodeID != result.NodeID || route.CredentialID != result.ConnectionID || route.HealthGeneration.Connection != result.ConnectionGeneration {
				continue
			}
			if _, found := availableModels[route.ExternalModel]; !found {
				continue
			}
			d.policy.Health.ClearInvalid(route, kernel.ScopeRoute)
			d.policy.Health.ClearInvalid(route, kernel.ScopeRouteConnection)
		}
	}
	return published(d, result)
}

func (d *Daemon) controlProvidersCreate(_ context.Context, input control.CreateProviderInput) (control.Provider, error) {
	if err := d.applyProviderDefaults(&input); err != nil {
		return control.Provider{}, err
	}
	if err := d.validatePrefix(input.Prefix, input.DefinitionID, input.Protocol); err != nil {
		return control.Provider{}, err
	}
	item, err := d.store.CreateProviderNode(input)
	if err != nil {
		return control.Provider{}, err
	}
	return published(d, item)
}

func (d *Daemon) controlProvidersUpdate(_ context.Context, input control.UpdateProviderInput) (control.Provider, error) {
	if input.ID == "" {
		return control.Provider{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	previousProvider, err := d.store.ProviderNode(input.ID)
	if err != nil {
		return control.Provider{}, err
	}
	// A new protocol without a definition means that protocol's default one;
	// keeping the old definition would pair it with the wrong wire format.
	if input.DefinitionID == "" && input.Protocol != "" && input.Protocol != previousProvider.Protocol {
		input.DefinitionID = store.DefaultDefinitionForProtocol(input.Protocol)
	}
	definitionID := input.DefinitionID
	if definitionID == "" {
		definitionID = previousProvider.DefinitionID
	}
	definitionVersion := input.DefinitionContractVersion
	if definitionVersion == 0 {
		definitionVersion = previousProvider.DefinitionContractVersion
		if input.DefinitionID != "" {
			definitionVersion = 1
		}
		if definitionVersion == 0 {
			definitionVersion = 1
		}
	}
	definitionRef := provider.ProviderDefinitionRef(definitionID, definitionVersion)
	if input.AuthMode == "" && (input.DefinitionID != "" || input.DefinitionContractVersion != 0) {
		input.AuthMode = d.providerAuthModes[definitionRef]
	}
	if input.DefinitionContractVersion != 0 || input.DefinitionID != "" {
		input.DefinitionContractVersion = definitionVersion
	}
	if input.AuthMode != "" && d.authFlowID(definitionRef, input.AuthMode) == "" {
		return control.Provider{}, control.Fail(control.CodeInvalidParams, fmt.Sprintf("provider definition %q does not declare default credential type %q", definitionID, input.AuthMode))
	}
	if definitionRef != previousProvider.DefinitionRef() || (input.Protocol != "" && input.Protocol != previousProvider.Protocol) {
		if input.Protocol, err = d.definitionProtocol(definitionRef, input.Protocol); err != nil {
			return control.Provider{}, err
		}
	}
	// Built-in prefixes belong to one definition, so either half can conflict.
	if input.Prefix != "" || definitionID != previousProvider.DefinitionID {
		prefix := input.Prefix
		if prefix == "" {
			prefix = previousProvider.Prefix
		}
		if err := d.validatePrefixUpdate(input.ID, prefix, definitionID); err != nil {
			return control.Provider{}, err
		}
	}
	item, err := d.store.UpdateProviderNode(input)
	if err != nil {
		return control.Provider{}, err
	}
	if item.BaseURL != previousProvider.BaseURL || item.Protocol != previousProvider.Protocol || item.DefinitionID != previousProvider.DefinitionID || item.DefinitionContractVersion != previousProvider.DefinitionContractVersion || item.ModelsPath != previousProvider.ModelsPath || item.AuthMode != previousProvider.AuthMode {
		if err := d.resetProviderRoutingState(item.ID); err != nil {
			return control.Provider{}, control.Fail(control.CodeFailed, fmt.Sprintf("provider updated but health reset failed: %v", err))
		}
		connections, loadErr := d.store.Connections("")
		if loadErr != nil {
			slog.Error("load connections while clearing provider health", "provider", item.ID, "error", loadErr)
		} else {
			resetProviderHealth(d.policy.Health, d.kernel.Snapshots.Load().Routes, connections, item.ID)
		}
	}
	return published(d, item)
}

func (d *Daemon) controlProvidersDelete(ctx context.Context, input control.IDParams) (control.Deleted, error) {
	id := input.ID
	if id == "" {
		return control.Deleted{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	if err := d.server.Control().ValidateProviderDelete(id); err != nil {
		return control.Deleted{}, err
	}
	if cfg, err := d.store.NetworkConfig(ctx); err == nil {
		connections, loadErr := d.store.Connections(id)
		if loadErr != nil {
			return control.Deleted{}, loadErr
		}
		members := make(map[string]bool, len(connections))
		for _, connection := range connections {
			members[connection.ID] = true
		}
		for _, group := range cfg.QuotaGroups {
			for _, connectionID := range group.Connections {
				if members[connectionID] {
					return control.Deleted{}, control.Fail(control.CodeConflict, "provider has connections in quota group; remove membership before deleting the provider")
				}
			}
		}
	} else {
		return control.Deleted{}, err
	}
	if err := d.store.DeleteProviderNode(id); err != nil {
		return control.Deleted{}, err
	}
	return published(d, control.Deleted{ID: id})
}
