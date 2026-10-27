package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/fm39hz/gobroom/internal/controlplane"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/store"
)

// This frontend disconnects once the durable network revision advances. It
// deterministically exercises cancellation on the post-commit reload boundary.
type networkCommitCancellation struct {
	context.Context
	store    *store.Store
	revision uint64
}

func (c networkCommitCancellation) Err() error {
	cfg, err := c.store.NetworkConfig(context.Background())
	if err == nil && cfg.Revision > c.revision {
		return context.Canceled
	}
	return c.Context.Err()
}

func TestNetworkBundleCommitPublishesDespiteFrontendCancellation(t *testing.T) {
	d := newNetworkControlDaemon(t)
	response := networkControlCall(t, d, "providers.create", map[string]any{"name": "Commit fixture", "prefix": "commit", "definitionID": "openai-compatible-chat", "protocol": "openai_chat", "baseUrl": "http://commit.invalid/v1"})
	if !response.OK {
		t.Fatal(response.Error)
	}
	nodes, err := d.store.ProviderNodes()
	if err != nil || len(nodes) != 1 {
		t.Fatal("provider not created")
	}
	connection, err := d.store.CreateConnection(store.CreateConnectionInput{ProviderNodeID: nodes[0].ID, Name: "commit account", CredentialType: "api_key", Secret: "fake-key"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.reloadNetworks(t.Context()); err != nil {
		t.Fatal(err)
	}
	old, err := d.connectionNetworkContext(t.Context(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := controlplane.ExportBundle(d.store, d.setupSchemas)
	if err != nil {
		t.Fatal(err)
	}
	bundle.Connections[0].Enabled = false
	cfg, err := d.store.NetworkConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := networkCommitCancellation{Context: t.Context(), store: d.store, revision: cfg.Revision}
	if err := d.applyNetworkBundle(ctx, bundle, d.strategyCatalog); err != nil {
		t.Fatalf("committed bundle publication depended on frontend: %v", err)
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("fixture did not reach post-commit cancellation")
	}
	if _, err := d.connectionNetworkContext(t.Context(), connection.ID); !errors.Is(err, netpolicy.ErrUnavailable) {
		t.Fatalf("disabled connection still admitted: %v", err)
	}
	if err := netpolicy.ValidateContext(old); err == nil {
		t.Fatal("old network binding survived committed disable")
	}
}
