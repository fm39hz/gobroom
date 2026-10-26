package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/store"
)

func networkBundleStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "network-bundle.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES('node','Original','https://provider.test','openai_chat','p');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('conn-a','node','A','api_key','connection-secret-marker'),('conn-b','node','B','api_key','connection-b-secret-marker');`); err != nil {
		t.Fatal(err)
	}
	return s
}

func networkBundlePrivateConfig() netpolicy.Config {
	return netpolicy.Config{
		Profiles: []netpolicy.Profile{
			{ID: "office", Name: "host-private-name-marker", Transport: netpolicy.HTTPProxyTransportRef, Options: json.RawMessage(`{"proxyUrl":"http://user:host-private-password-marker@proxy.test:8080"}`), Enabled: true},
			{ID: "spare-private-inventory", Name: "unused-private-name-marker", Transport: netpolicy.HTTPProxyTransportRef, Options: json.RawMessage(`{"token":"unused-private-token-marker"}`)},
		},
		Assignments: map[string]string{"conn-a": "office"},
	}
}

func saveNetworkBundleConfig(t *testing.T, s *store.Store, cfg netpolicy.Config) netpolicy.Config {
	t.Helper()
	current, err := s.NetworkConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.CompareAndSwapNetworkConfig(context.Background(), current.Revision, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func networkBundleRequirements() *netpolicy.Requirements {
	return &netpolicy.Requirements{
		Profiles:    []netpolicy.ProfileRequirement{{ID: "office", Transport: netpolicy.HTTPProxyTransportRef}},
		Assignments: map[string]string{"conn-a": "office"},
	}
}

func networkBundleGraph() ConfigBundle {
	return ConfigBundle{
		Version:     10,
		Providers:   []store.ProviderNode{{ID: "node", Name: "Desired", BaseURL: "https://provider.test", Protocol: "openai_chat", Prefix: "p", Enabled: true}},
		Connections: []store.ConnectionRecord{{ID: "conn-a", ProviderNodeID: "node", Name: "A", CredentialType: "api_key", Enabled: true}},
		Network:     networkBundleRequirements(),
	}
}

func TestNetworkBundleExportContainsOnlyAssignedExternalRequirements(t *testing.T) {
	s := networkBundleStore(t)
	saveNetworkBundleConfig(t, s, networkBundlePrivateConfig())
	catalog := bundleTestCatalog(t, netpolicy.HTTPProxyTransportRef)
	bundle, err := ExportBundle(s, catalog.Extensions())
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Version != 10 || !reflect.DeepEqual(bundle.Network, networkBundleRequirements()) {
		t.Fatal("export must carry v10 assigned profile IDs, exact refs and assignments")
	}
	if !reflect.DeepEqual(bundle.Dependencies.Roots, []extensions.Ref{netpolicy.HTTPProxyTransportRef}) {
		t.Fatal("assigned transport is not pinned as a dependency root")
	}
	if err := catalog.Extensions().ValidateDependencyLock(bundle.Dependencies); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"host-private-name-marker", "host-private-password-marker", "spare-private-inventory", "unused-private-name-marker", "unused-private-token-marker", "connection-secret-marker", "connection-b-secret-marker", `"options"`, `"proxyUrl"`} {
		if strings.Contains(string(encoded), marker) {
			t.Fatal("export leaked private network inventory or options")
		}
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(networkBundleRequirements())
	if err != nil {
		t.Fatal(err)
	}
	if string(document["network"]) != string(want) {
		t.Fatal("network JSON includes fields beyond external requirements")
	}
	var roundTrip ConfigBundle
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundTrip.Network, networkBundleRequirements()) {
		t.Fatal("external requirements did not survive JSON round trip")
	}
	if err := ValidateBundleWithStrategies(roundTrip, catalog); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkBundleUnassignedPrivateInventoryDoesNotRequireTransportDependency(t *testing.T) {
	s := networkBundleStore(t)
	cfg := networkBundlePrivateConfig()
	cfg.Assignments = nil
	cfg.Profiles[0].Transport.ID = "host-only-uninstalled-transport"
	saveNetworkBundleConfig(t, s, cfg)
	catalog := bundleTestCatalog(t)
	bundle, err := ExportBundle(s, catalog.Extensions())
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Dependencies.Roots) != 0 || (bundle.Network != nil && (len(bundle.Network.Profiles) != 0 || len(bundle.Network.Assignments) != 0)) {
		t.Fatal("unassigned private profiles became portable dependencies")
	}
}

func TestNetworkBundleApplyPreservesPrivateInventoryAndReplacesAssignments(t *testing.T) {
	s := networkBundleStore(t)
	before := saveNetworkBundleConfig(t, s, networkBundlePrivateConfig())
	catalog := bundleTestCatalog(t, netpolicy.HTTPProxyTransportRef)
	bundle := networkBundleGraph()
	// A new connection must exist before assignments are validated in the tx;
	// the removed connection's old assignment must disappear in the same apply.
	bundle.Connections[0].ID = "conn-new"
	bundle.Network.Assignments = map[string]string{"conn-new": "office"}
	bundle = bundleWithDependencyLock(t, bundle, catalog)
	if err := ApplyBundle(s, bundle, catalog); err != nil {
		t.Fatal(err)
	}
	after, err := s.NetworkConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Profiles, before.Profiles) || !reflect.DeepEqual(after.Assignments, map[string]string{"conn-new": "office"}) || after.Revision <= before.Revision {
		t.Fatal("apply must preserve private profiles and atomically replace desired assignments")
	}
	connections, err := s.Connections("")
	if err != nil || len(connections) != 1 || connections[0].ID != "conn-new" {
		t.Fatal("desired connection graph was not applied with network assignments")
	}
	for _, explicitEmpty := range []bool{false, true} {
		t.Run(fmt.Sprintf("clear-explicit-empty-%t", explicitEmpty), func(t *testing.T) {
			cfg := after.Owned()
			cfg.Assignments = map[string]string{"conn-new": "office"}
			saveNetworkBundleConfig(t, s, cfg)
			clear := bundle
			clear.Network = nil
			if explicitEmpty {
				clear.Network = &netpolicy.Requirements{}
			}
			clear = bundleWithDependencyLock(t, clear, catalog)
			if err := ApplyBundle(s, clear, catalog); err != nil {
				t.Fatal(err)
			}
			got, err := s.NetworkConfig(context.Background())
			if err != nil || len(got.Assignments) != 0 || !reflect.DeepEqual(got.Profiles, before.Profiles) {
				t.Fatal("absent or empty network must clear assignments while retaining private inventory")
			}
		})
	}
}

func TestNetworkBundleApplyRejectsMissingOrWrongExactLocalProfileWithoutMutation(t *testing.T) {
	for _, scenario := range []string{"missing", "wrong-transport-id", "wrong-contract-version"} {
		t.Run(scenario, func(t *testing.T) {
			s := networkBundleStore(t)
			cfg := networkBundlePrivateConfig()
			if scenario == "missing" {
				cfg.Profiles = cfg.Profiles[1:]
				cfg.Assignments = nil
			} else if scenario == "wrong-transport-id" {
				cfg.Profiles[0].Transport.ID = "other-local-transport"
			} else {
				cfg.Profiles[0].Transport.ContractVersion = 2
			}
			before := saveNetworkBundleConfig(t, s, cfg)
			catalog := bundleTestCatalog(t, netpolicy.HTTPProxyTransportRef, extensions.Ref{Kind: netpolicy.NetworkTransportKind, ID: "other-local-transport", ContractVersion: 1}, extensions.Ref{Kind: netpolicy.NetworkTransportKind, ID: "http-proxy", ContractVersion: 2})
			bundle := bundleWithDependencyLock(t, networkBundleGraph(), catalog)
			rawBefore, _, err := s.Setting("network_config")
			if err != nil {
				t.Fatal(err)
			}
			err = ApplyBundle(s, bundle, catalog)
			if err == nil {
				t.Fatal("apply accepted an unavailable exact local profile requirement")
			}
			if strings.Contains(err.Error(), "private-password-marker") || strings.Contains(err.Error(), "private-token-marker") {
				t.Fatal("profile validation error disclosed private options")
			}
			after, err := s.NetworkConfig(context.Background())
			if err != nil || !reflect.DeepEqual(after, before) {
				t.Fatal("rejected apply mutated private config or revision")
			}
			rawAfter, _, err := s.Setting("network_config")
			if err != nil || rawAfter != rawBefore {
				t.Fatal("rejected apply durably changed private setting bytes")
			}
			var name, secret string
			var connections int
			if err := s.DB.QueryRow(`SELECT name FROM provider_nodes WHERE id='node'`).Scan(&name); err != nil || name != "Original" {
				t.Fatal("rejected apply modified provider configuration")
			}
			if err := s.DB.QueryRow(`SELECT COUNT(*) FROM connections`).Scan(&connections); err != nil || connections != 2 {
				t.Fatal("rejected apply deleted connections")
			}
			if err := s.DB.QueryRow(`SELECT secret_ref FROM connections WHERE id='conn-a'`).Scan(&secret); err != nil || secret != "connection-secret-marker" {
				t.Fatal("rejected apply modified credentials")
			}
		})
	}
}

func TestNetworkBundleValidatesOnlyShapeAndKnownDesiredReferences(t *testing.T) {
	validate := func(bundle ConfigBundle) error {
		bundle.Dependencies = extensions.DependencyLock{Version: extensions.DependencyLockVersion, Roots: bundleDependencyRoots(bundle)}
		return ValidateBundle(bundle)
	}
	if err := validate(networkBundleGraph()); err != nil {
		t.Fatalf("shape validation required private host capabilities: %v", err)
	}
	cases := []struct {
		name string
		edit func(*ConfigBundle)
	}{
		{"duplicate profile", func(b *ConfigBundle) { b.Network.Profiles = append(b.Network.Profiles, b.Network.Profiles[0]) }},
		{"empty profile ID", func(b *ConfigBundle) { b.Network.Profiles[0].ID = "" }},
		{"untrimmed profile ID", func(b *ConfigBundle) { b.Network.Profiles[0].ID = " office" }},
		{"oversize profile ID", func(b *ConfigBundle) { b.Network.Profiles[0].ID = strings.Repeat("x", 129) }},
		{"invalid transport kind", func(b *ConfigBundle) { b.Network.Profiles[0].Transport.Kind = "strategy" }},
		{"empty transport ID", func(b *ConfigBundle) { b.Network.Profiles[0].Transport.ID = "" }},
		{"untrimmed transport ID", func(b *ConfigBundle) { b.Network.Profiles[0].Transport.ID = " http-proxy" }},
		{"nonexact transport", func(b *ConfigBundle) { b.Network.Profiles[0].Transport.ContractVersion = 0 }},
		{"dangling connection", func(b *ConfigBundle) { b.Network.Assignments["conn-not-in-bundle"] = "office" }},
		{"dangling profile", func(b *ConfigBundle) { b.Network.Assignments["conn-a"] = "absent" }},
		{"empty assignment profile", func(b *ConfigBundle) { b.Network.Assignments["conn-a"] = "" }},
		{"oversize assigned connection", func(b *ConfigBundle) {
			id := strings.Repeat("c", 129)
			b.Connections[0].ID = id
			b.Network.Assignments = map[string]string{id: "office"}
		}},
		{"oversize assigned profile", func(b *ConfigBundle) {
			id := strings.Repeat("p", 129)
			b.Network.Profiles[0].ID = id
			b.Network.Assignments["conn-a"] = id
		}},
		{"invalid transport control character", func(b *ConfigBundle) { b.Network.Profiles[0].Transport.ID = "private-value-marker\n" }},
		{"unreferenced profile", func(b *ConfigBundle) {
			b.Network.Profiles = append(b.Network.Profiles, netpolicy.ProfileRequirement{ID: "unused", Transport: netpolicy.HTTPProxyTransportRef})
		}},
		{"no assignments", func(b *ConfigBundle) { b.Network.Assignments = nil }},
		{"too many profiles", func(b *ConfigBundle) {
			b.Network.Profiles = nil
			b.Network.Assignments = map[string]string{}
			b.Connections = nil
			for i := 0; i < 1025; i++ {
				id := fmt.Sprintf("profile-%d", i)
				connection := fmt.Sprintf("connection-%d", i)
				b.Network.Profiles = append(b.Network.Profiles, netpolicy.ProfileRequirement{ID: id, Transport: netpolicy.HTTPProxyTransportRef})
				b.Network.Assignments[connection] = id
				b.Connections = append(b.Connections, store.ConnectionRecord{ID: connection, ProviderNodeID: "node"})
			}
		}},
		{"too many assignments", func(b *ConfigBundle) {
			b.Network.Assignments = map[string]string{}
			b.Connections = nil
			for i := 0; i < 65537; i++ {
				connection := fmt.Sprintf("connection-%d", i)
				b.Network.Assignments[connection] = "office"
				b.Connections = append(b.Connections, store.ConnectionRecord{ID: connection, ProviderNodeID: "node"})
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundle := networkBundleGraph()
			tc.edit(&bundle)
			if err := validate(bundle); err == nil {
				t.Fatal("invalid external network requirements accepted")
			}
		})
	}
}

func TestNetworkBundleShapeDiagnosticsDoNotReflectRawValues(t *testing.T) {
	bundle := networkBundleGraph()
	bundle.Network.Profiles[0].ID = " raw-private-value-marker "
	bundle.Network.Assignments = map[string]string{"conn-a": " raw-private-value-marker "}
	bundle.Dependencies = extensions.DependencyLock{Version: extensions.DependencyLockVersion, Roots: bundleDependencyRoots(bundle)}
	err := ValidateBundle(bundle)
	if err == nil {
		t.Fatal("invalid network requirement accepted")
	}
	if strings.Contains(err.Error(), "raw-private-value-marker") {
		t.Fatal("network shape diagnostic reflected the rejected value")
	}
}

func TestNetworkBundleDependencyRootsDeduplicateExactTransportRefs(t *testing.T) {
	bundle := networkBundleGraph()
	bundle.Connections = append(bundle.Connections, store.ConnectionRecord{ID: "conn-b", ProviderNodeID: "node"})
	bundle.Network.Profiles = append(bundle.Network.Profiles, netpolicy.ProfileRequirement{ID: "second", Transport: netpolicy.HTTPProxyTransportRef})
	bundle.Network.Assignments["conn-b"] = "second"
	if got := bundleDependencyRoots(bundle); !reflect.DeepEqual(got, []extensions.Ref{netpolicy.HTTPProxyTransportRef}) {
		t.Fatalf("network dependency roots=%v", got)
	}
	catalog := bundleTestCatalog(t, netpolicy.HTTPProxyTransportRef)
	bundle = bundleWithDependencyLock(t, bundle, catalog)
	bundle.Dependencies.Roots = nil
	if err := ValidateBundle(bundle); err == nil {
		t.Fatal("bundle accepted an unpinned network transport")
	}
}

func TestNetworkBundleDiffDetectsAssignmentAndRequirementChanges(t *testing.T) {
	catalog := bundleTestCatalog(t, netpolicy.HTTPProxyTransportRef, extensions.Ref{Kind: netpolicy.NetworkTransportKind, ID: "http-proxy", ContractVersion: 2})
	for _, scenario := range []string{"clear", "assign-other-connection", "exact-ref"} {
		t.Run(scenario, func(t *testing.T) {
			current := networkBundleGraph()
			current.Connections = append(current.Connections, store.ConnectionRecord{ID: "conn-b", ProviderNodeID: "node"})
			current = bundleWithDependencyLock(t, current, catalog)
			desired := current
			desired.Network = networkBundleRequirements()
			switch scenario {
			case "clear":
				desired.Network = nil
			case "assign-other-connection":
				desired.Network.Assignments = map[string]string{"conn-b": "office"}
			case "exact-ref":
				desired.Network.Profiles[0].Transport.ContractVersion = 2
			}
			desired = bundleWithDependencyLock(t, desired, catalog)
			diff, err := DiffBundle(current, desired, catalog)
			if err != nil {
				t.Fatal(err)
			}
			if len(diff.Changes) == 0 {
				t.Fatal("network-only desired change is invisible in bundle diff")
			}
		})
	}
}

func TestNetworkBundleRuntimePreviewDoesNotInventPrivateProfileCapability(t *testing.T) {
	base := extensions.NewCatalog()
	if err := kernel.RegisterBuiltinStrategyExtensions(base); err != nil {
		t.Fatal(err)
	}
	binds := 0
	if err := base.Register(extensions.Descriptor{Ref: netpolicy.HTTPProxyTransportRef, ImplementationVersion: "fixture-1", DisplayName: "External transport", Description: "Requires host private options."}, func(json.RawMessage) (any, error) {
		binds++
		return nil, errors.New("private capability must be compiled by the host")
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := base.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := kernel.NewStrategyCatalog(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	bundle := bundleWithDependencyLock(t, networkBundleGraph(), catalog)
	if err := ValidateBundleRuntime(bundle, catalog, nil); err != nil {
		t.Fatalf("model graph preview must leave external private validation to the host: %v", err)
	}
	if binds != 0 {
		t.Fatal("preview attempted to fabricate or compile a private network profile")
	}
	// Public ApplyBundle must still enforce actual local requirements even
	// after a successful model graph preview.
	s := networkBundleStore(t)
	if err := ApplyBundle(s, bundle, catalog); err == nil {
		t.Fatal("public apply bypassed required local private profile validation")
	}
}

func TestNetworkBundleRejectsVersionNineWithoutCompatibility(t *testing.T) {
	catalog := bundleTestCatalog(t)
	bundle := bundleWithDependencyLock(t, ConfigBundle{}, catalog)
	bundle.Version = 9
	if err := ValidateBundleWithStrategies(bundle, catalog); err == nil {
		t.Fatal("version 9 was accepted through a compatibility path")
	}
	s := networkBundleStore(t)
	if err := ApplyBundle(s, bundle, catalog); err == nil {
		t.Fatal("version 9 apply was accepted")
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM connections`).Scan(&count); err != nil || count != 2 {
		t.Fatal("rejected version 9 apply changed stored configuration")
	}
}
