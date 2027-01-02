package daemon

import (
	"context"
	"fmt"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

func (d *Daemon) controlConnectionsList(_ context.Context, input control.ConnectionFilter) ([]control.ConnectionView, error) {
	nodeID := input.NodeID
	items, err := d.store.Connections(nodeID)
	if err != nil {
		return nil, err
	}
	unsigned, err := d.store.ConnectionsWithoutSecret("oauth2")
	if err != nil {
		return nil, err
	}
	views := make([]control.ConnectionView, len(items))
	for index, item := range items {
		views[index] = control.ConnectionView{Connection: item, NeedsSignIn: unsigned[item.ID]}
	}
	return views, nil
}

func (d *Daemon) controlAuthSetupStart(ctx context.Context, input control.AuthorizationSetupStartInput) (control.AuthorizationSetupView, error) {
	view, err := d.openSetupAuthorization(ctx, input.ConnectionID, input.Mode)
	if err != nil {
		return control.AuthorizationSetupView{}, err
	}
	return view, nil
}

func (d *Daemon) controlAuthSetupGet(_ context.Context, input control.AuthorizationSession) (control.AuthorizationSetupView, error) {
	view, err := d.setupAuthorizationStatus(input.SessionID)
	if err != nil {
		return control.AuthorizationSetupView{}, err
	}
	return view, nil
}

func (d *Daemon) controlAuthSetupAdvance(ctx context.Context, input control.AuthorizationAdvance) (control.AuthorizationSetupView, error) {
	view, err := d.advanceSetupAuthorization(ctx, input.SessionID, input.Revision, provider.AuthorizationEvent{Kind: provider.AuthorizationSubmit, ActionID: input.ActionID, Value: input.Value})
	if err != nil {
		return control.AuthorizationSetupView{}, err
	}
	return view, nil
}

func (d *Daemon) controlAuthSetupCancel(_ context.Context, input control.AuthorizationSession) (control.AuthorizationSetupView, error) {
	if !d.finishSetupAuthorization(input.SessionID, "cancelled", "authorization was cancelled") {
		return control.AuthorizationSetupView{}, control.Fail(control.CodeNotFound, "active authorization setup session not found")
	}
	return d.setupAuthorizationStatus(input.SessionID)
}

func (d *Daemon) controlConnectionsTest(ctx context.Context, input control.ConnectionKey) (control.ConnectionTestResult, error) {
	connectionID := input.ConnectionID
	nodeID, err := d.providerNodeForConnection(connectionID)
	if err != nil {
		return control.ConnectionTestResult{}, err
	}
	result, err := d.discoveryService(nil).TestConnection(ctx, nodeID, connectionID)
	if err != nil {
		return control.ConnectionTestResult{}, err
	}
	return result, nil
}

func (d *Daemon) controlConnectionsTestInference(ctx context.Context, input control.InferenceTestInput) (control.InferenceTestResult, error) {
	result, err := d.discoveryService(nil).TestInference(ctx, input.ConnectionID, input.ModelID)
	if err != nil {
		return control.InferenceTestResult{}, err
	}
	return result, nil
}

func (d *Daemon) controlConnectionsTestOperation(ctx context.Context, input control.OperationProbeInput) (control.OperationTestResult, error) {
	for _, artifact := range input.Artifacts {
		if artifact.Body != nil {
			return control.OperationTestResult{}, control.Fail(control.CodeInvalidParams, "operation-probe JSON cannot reference daemon body leases")
		}
	}
	if d.providerRegistry == nil {
		return control.OperationTestResult{}, control.Fail(control.CodeUnavailable, "provider runtime registry is unavailable")
	}
	operationSnapshot, err := d.providerRegistry.OperationSnapshot()
	if err != nil {
		return control.OperationTestResult{}, err
	}
	result, err := d.discoveryService(operationSnapshot).TestOperation(ctx, input)
	if err != nil {
		return control.OperationTestResult{}, err
	}
	return result, nil
}

func (d *Daemon) controlConnectionsPreviewModels(ctx context.Context, input control.ConnectionKey) (control.ModelsPreview, error) {
	connectionID := input.ConnectionID
	nodeID, err := d.providerNodeForConnection(connectionID)
	if err != nil {
		return control.ModelsPreview{}, err
	}
	result, err := d.discoveryService(nil).PreviewConnectionModels(ctx, nodeID, connectionID)
	if err != nil {
		return control.ModelsPreview{}, err
	}
	return result, nil
}

func (d *Daemon) controlConnectionsCreate(ctx context.Context, input control.CreateConnectionInput) (control.Connection, error) {
	if input.CredentialType == "" {
		if node, err := d.store.ProviderNode(input.ProviderNodeID); err == nil {
			input.CredentialType = node.AuthMode
		}
	}
	if err := d.validateConnectionSecret(ctx, input.ProviderNodeID, input.CredentialType, input.Secret); err != nil {
		return control.Connection{}, err
	}
	item, err := d.store.CreateConnection(input)
	if err != nil {
		return control.Connection{}, err
	}
	return published(d, item)
}

func (d *Daemon) controlConnectionsUpdate(ctx context.Context, input control.UpdateConnectionInput) (control.Connection, error) {
	if input.ID == "" {
		return control.Connection{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	connections, err := d.store.Connections("")
	if err != nil {
		return control.Connection{}, err
	}
	var existing *store.ConnectionRecord
	for index := range connections {
		if connections[index].ID == input.ID {
			existing = &connections[index]
			break
		}
	}
	if existing == nil {
		return control.Connection{}, control.Fail(control.CodeNotFound, fmt.Sprintf("connection %q not found", input.ID))
	}
	credentialTypeChanged := input.CredentialType != "" && input.CredentialType != existing.CredentialType
	resetHealth := input.Secret != "" || credentialTypeChanged || (input.Enabled != nil && *input.Enabled != existing.Enabled)
	if input.CredentialType == "" {
		input.CredentialType = existing.CredentialType
	}
	if input.Secret != "" || credentialTypeChanged {
		if err := d.validateConnectionSecret(ctx, existing.ProviderNodeID, input.CredentialType, input.Secret); err != nil {
			return control.Connection{}, err
		}
	}
	item, err := d.store.UpdateConnection(input)
	if err != nil {
		return control.Connection{}, err
	}
	if resetHealth {
		if err := d.resetConnectionRoutingState(item.ID); err != nil {
			return control.Connection{}, control.Fail(control.CodeFailed, fmt.Sprintf("connection updated but health reset failed: %v", err))
		}
		resetConnectionHealth(d.policy.Health, d.kernel.Snapshots.Load().Routes, item.ID, existing.ProviderNodeID)
	}
	return published(d, item)
}

func (d *Daemon) controlConnectionsDelete(ctx context.Context, input control.IDParams) (control.Deleted, error) {
	id := input.ID
	if id == "" {
		return control.Deleted{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	cfg, err := d.store.NetworkConfig(ctx)
	if err != nil {
		return control.Deleted{}, err
	}
	for _, group := range cfg.QuotaGroups {
		for _, connectionID := range group.Connections {
			if connectionID == id {
				return control.Deleted{}, control.Fail(control.CodeConflict, "connection is in quota group; remove membership before deleting the connection")
			}
		}
	}
	if err := d.store.DeleteConnection(id); err != nil {
		return control.Deleted{}, err
	}
	return published(d, control.Deleted{ID: id})
}
