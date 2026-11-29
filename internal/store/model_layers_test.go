package store

import (
	"errors"
	"reflect"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestTypedModelLayersReuseCatalog(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES
('node-a','A','https://a.test','openai_chat','orca'),
('node-b','B','https://b.test','openai_chat','g4f')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES
('conn-a','node-a','A key','api_key','a'),('conn-b','node-b','B key','api_key','b')`); err != nil {
		t.Fatal(err)
	}
	for _, route := range []UpsertCatalogModelInput{
		{ID: "route-a", ProviderNodeID: "node-a", Kind: "discovered", ExternalID: "vendor/qwen:free", DisplayName: "Qwen", Profile: map[string]kernel.Capability{"input.image": {State: kernel.SupportNative}}},
		{ID: "route-b", ProviderNodeID: "node-b", Kind: "custom", ExternalID: "Qwen/Qwen", DisplayName: "Qwen", Profile: map[string]kernel.Capability{"input.image": {State: kernel.SupportNative}}, ConnectionIDs: []string{"conn-b"}},
	} {
		if err := s.UpsertCatalogModel(route); err != nil {
			t.Fatal(err)
		}
	}
	discovered, err := s.DiscoveredRoutes("")
	if err != nil || len(discovered) != 2 || discovered[0].ID != "route-b" || discovered[1].ProviderPrefix != "orca" {
		t.Fatalf("discovered=%#v err=%v", discovered, err)
	}
	if discovered[1].Profile["input.image"].State != kernel.SupportNative {
		t.Fatalf("typed capability profile was not persisted: %#v", discovered[1].Profile)
	}

	physical := PhysicalModel{
		Name:       "qwen-3.7-max",
		Identity:   kernel.PhysicalIdentity{CanonicalName: "qwen-3.7-max"},
		Sources:    []RouteReference{{RouteID: "route-b", Fidelity: kernel.FidelityUnknown}, {RouteID: "route-a", Fidelity: kernel.FidelityUnknown}},
		Policy:     StrategySpec{Ref: kernel.StrategyRef("round-robin-fallback", 1), Config: map[string]any{"stickyLimit": 2}},
		LossPolicy: kernel.LossPolicy{Allow: []string{"reasoning.clamped"}, Deny: []string{"tool.arguments.dropped"}},
		Profile:    map[string]kernel.Capability{"reasoning": {State: kernel.SupportNative}}, Discoverable: false, Enabled: true,
	}
	if err := s.UpsertPhysicalModel(physical); err != nil {
		t.Fatal(err)
	}
	gotPhysical, err := s.PhysicalModel(physical.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotPhysical.Sources, physical.Sources) || gotPhysical.Policy.Ref != kernel.StrategyRef("round-robin-fallback", 1) || !reflect.DeepEqual(gotPhysical.LossPolicy, physical.LossPolicy) || gotPhysical.Discoverable {
		t.Fatalf("physical=%#v", gotPhysical)
	}

	combo := ComboModel{
		Name:         "junior",
		Members:      []ModelReference{{Kind: PhysicalReference, ID: "qwen-3.7-max", Weight: 3}},
		Strategy:     StrategySpec{Ref: kernel.StrategyRef("weighted-fallback", 1)},
		LossPolicy:   kernel.LossPolicy{Allow: []string{"generation.clamped"}},
		Discoverable: true, Enabled: true,
	}
	if err := s.UpsertComboModel(combo); err != nil {
		t.Fatal(err)
	}
	gotCombo, err := s.ComboModel(combo.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotCombo.Members) != 1 || gotCombo.Members[0].ID != gotPhysical.ID || gotCombo.Members[0].Weight != 3 || gotCombo.Strategy.Ref != combo.Strategy.Ref || !reflect.DeepEqual(gotCombo.LossPolicy, combo.LossPolicy) || !gotCombo.Discoverable {
		t.Fatalf("combo=%#v", gotCombo)
	}

	// Re-running the schema migration must leave typed records intact.
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
}

func TestStableModelIDsRenameWithoutRewritingComboEdges(t *testing.T) {
	s, err := Open(t.TempDir() + "/stable-ids.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertPhysicalModel(PhysicalModel{Name: "physical-old", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	physical, err := s.PhysicalModel("physical-old")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(ComboModel{Name: "combo-old", Members: []ModelReference{{Kind: PhysicalReference, ID: physical.ID}}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	combo, err := s.ComboModel("combo-old")
	if err != nil {
		t.Fatal(err)
	}
	physical.Name = "physical-new"
	if err := s.UpsertPhysicalModel(physical); err != nil {
		t.Fatal(err)
	}
	combo.Name = "combo-new"
	if err := s.UpsertComboModel(combo); err != nil {
		t.Fatal(err)
	}
	gotPhysical, err := s.PhysicalModel(physical.ID)
	if err != nil {
		t.Fatal(err)
	}
	gotCombo, err := s.ComboModel(combo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotPhysical.ID != physical.ID || gotPhysical.Name != "physical-new" || gotCombo.ID != combo.ID || gotCombo.Name != "combo-new" || len(gotCombo.Members) != 1 || gotCombo.Members[0].ID != physical.ID {
		t.Fatalf("rename did not preserve graph identity: physical=%#v combo=%#v", gotPhysical, gotCombo)
	}
}

func TestModelLayerUpsertsAreAtomicAndValidateReferences(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol) VALUES('node-a','A','https://a.test','openai_chat')`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "route-a", ProviderNodeID: "node-a", Kind: "discovered", ExternalID: "a", DisplayName: "A"}); err != nil {
		t.Fatal(err)
	}
	base := PhysicalModel{Name: "model-a", Identity: kernel.PhysicalIdentity{CanonicalName: "model-a"}, Sources: []RouteReference{{RouteID: "route-a", Fidelity: kernel.FidelityUnknown}}, Enabled: true}
	if err := s.UpsertPhysicalModel(base); err != nil {
		t.Fatal(err)
	}
	badUpdate := base
	badUpdate.Sources = []RouteReference{{RouteID: "missing"}}
	if err := s.UpsertPhysicalModel(badUpdate); err == nil {
		t.Fatal("expected unknown route error")
	}
	stored, err := s.PhysicalModel("model-a")
	if err != nil || !reflect.DeepEqual(stored.Sources, base.Sources) {
		t.Fatalf("failed update changed stored model: model=%#v err=%v", stored, err)
	}

	if err := s.UpsertComboModel(ComboModel{Name: "child", Members: []ModelReference{{Kind: PhysicalReference, ID: "model-a"}}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(ComboModel{Name: "parent", Members: []ModelReference{{Kind: ComboReference, ID: "child"}}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(ComboModel{Name: "child", Members: []ModelReference{{Kind: ComboReference, ID: "parent"}}, Enabled: true}); err == nil {
		t.Fatal("expected cycle validation error")
	}
	physical, err := s.PhysicalModel("model-a")
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.ComboModel("child")
	if err != nil || !reflect.DeepEqual(child.Members, []ModelReference{{Kind: PhysicalReference, ID: physical.ID}}) {
		t.Fatalf("cycle update was not rolled back: combo=%#v err=%v", child, err)
	}

	if err := s.DeletePhysicalModel("model-a"); !errors.Is(err, ErrModelReferenced) {
		t.Fatalf("delete referenced physical model error=%v", err)
	}
	if err := s.DeleteComboModel("child"); !errors.Is(err, ErrModelReferenced) {
		t.Fatalf("delete referenced combo error=%v", err)
	}
}

func TestMigrationAddsModelLayerTablesWithoutReplacingCatalog(t *testing.T) {
	path := t.TempDir() + "/typed.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol) VALUES('node','Provider','https://provider.test','openai_chat')`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "catalog-id", ProviderNodeID: "node", Kind: "discovered", ExternalID: "upstream-id", DisplayName: "Model"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopen exercises the additive migration against a persisted database.
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	items, err := s.DiscoveredRoutes("node")
	if err != nil || len(items) != 1 || items[0].ExternalID != "upstream-id" {
		t.Fatalf("catalog route=%#v err=%v", items, err)
	}
	var tables int
	if err := s.DB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('physical_models','physical_model_sources','combo_models','combo_model_members')`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 4 {
		t.Fatalf("typed model tables=%d, want 4", tables)
	}
}

func TestModelLayerWritesRequireExactStrategyRefs(t *testing.T) {
	s, err := Open(t.TempDir() + "/strategy-validation.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, strategy := range []StrategySpec{
		{Ref: extensions.Ref{Kind: "untyped", ID: "ordered-fallback", ContractVersion: 1}},
		{Ref: kernel.StrategyRef("ordered-fallback", 0)},
	} {
		if err := s.UpsertComboModel(ComboModel{Name: "invalid", Strategy: strategy}); err == nil {
			t.Fatalf("invalid strategy config was accepted: %#v", strategy)
		}
	}
	if err := s.UpsertComboModel(ComboModel{Name: "valid", Strategy: StrategySpec{Ref: kernel.StrategyRef("round-robin-fallback", 1), Config: map[string]any{"stickyLimit": 2}}}); err != nil {
		t.Fatalf("well-formed exact strategy ref rejected by store: %v", err)
	}
}

func TestDiscoveredRouteExpandsOnlyToPositivelyEntitledConnections(t *testing.T) {
	s, err := Open(t.TempDir() + "/connection-catalog.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`
INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES('node','Provider','https://provider.test/v1','openai_chat','p');
INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name) VALUES('route','node','discovered','model-x','Model X');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('conn-a','node','A','api_key','a'),('conn-b','node','B','api_key','b');`); err != nil {
		t.Fatal(err)
	}
	routes, err := s.Routes()
	if err != nil || len(routes) != 0 {
		t.Fatalf("unknown account entitlements must not become routes: routes=%#v err=%v", routes, err)
	}
	if err := s.RecordConnectionModelSnapshot("conn-a", "node", []string{"model-x"}, true, "models_endpoint"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectionModelSnapshot("conn-b", "node", []string{}, true, "models_endpoint"); err != nil {
		t.Fatal(err)
	}
	routes, err = s.Routes()
	if err != nil || len(routes) != 1 || routes[0].CredentialID != "conn-a" {
		t.Fatalf("route expanded outside positive entitlement: routes=%#v err=%v", routes, err)
	}
	if err := s.RecordConnectionModelSnapshot("conn-a", "node", []string{}, false, "incomplete_page"); err != nil {
		t.Fatal(err)
	}
	routes, err = s.Routes()
	if err != nil || len(routes) != 1 || routes[0].CredentialID != "conn-a" {
		t.Fatalf("incomplete snapshot revoked positive evidence: routes=%#v err=%v", routes, err)
	}
	if err := s.RecordConnectionModelSnapshot("conn-a", "node", []string{}, true, "models_endpoint"); err != nil {
		t.Fatal(err)
	}
	routes, err = s.Routes()
	if err != nil || len(routes) != 0 {
		t.Fatalf("complete absent snapshot did not revoke route: routes=%#v err=%v", routes, err)
	}
}

func TestCustomRouteExpandsOnlyToExplicitlyAssignedConnections(t *testing.T) {
	s, err := Open(t.TempDir() + "/custom-connections.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES
('node-a','A','https://a.test/v1','openai_chat','a'),('node-b','B','https://b.test/v1','openai_chat','b');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES
('conn-a','node-a','A key','api_key','a'),('conn-a2','node-a','A2 key','api_key','a2'),('conn-b','node-b','B key','api_key','b');`); err != nil {
		t.Fatal(err)
	}
	model := UpsertCatalogModelInput{ID: "custom-qwen", ProviderNodeID: "node-a", Kind: "custom", ExternalID: "vendor/qwen3.7-max", DisplayName: "Qwen 3.7 Max", ConnectionIDs: []string{"conn-a"}}
	if err := s.UpsertCatalogModel(model); err != nil {
		t.Fatal(err)
	}
	routes, err := s.Routes()
	if err != nil || len(routes) != 1 || routes[0].CredentialID != "conn-a" {
		t.Fatalf("custom route expanded beyond its explicit assignment: routes=%#v err=%v", routes, err)
	}
	duplicate := UpsertCatalogModelInput{ID: "custom-qwen-duplicate", ProviderNodeID: "node-a", Kind: "custom", ExternalID: model.ExternalID, DisplayName: "Duplicate Qwen", ConnectionIDs: []string{"conn-a2"}}
	if err := s.UpsertCatalogModel(duplicate); err == nil {
		t.Fatal("duplicate custom upstream identity was accepted as another catalog route")
	}
	items, err := s.DiscoveredRoutes("node-a")
	if err != nil || len(items) != 1 || len(items[0].ConnectionAvailability) != 2 {
		t.Fatalf("custom route assignment projection=%#v err=%v", items, err)
	}
	availability := map[string]string{}
	for _, evidence := range items[0].ConnectionAvailability {
		availability[evidence.ConnectionID] = evidence.Status
	}
	if availability["conn-a"] != "assigned" || availability["conn-a2"] != "not_assigned" {
		t.Fatalf("connection-specific custom assignment evidence=%#v", availability)
	}
	models, err := s.Models()
	if err != nil || len(models) != 1 || len(models[0].ConnectionIDs) != 1 || models[0].ConnectionIDs[0] != "conn-a" {
		t.Fatalf("custom model assignment did not round-trip through model listing: %#v err=%v", models, err)
	}

	model.ConnectionIDs = []string{"conn-a2"}
	if err := s.UpsertCatalogModel(model); err != nil {
		t.Fatal(err)
	}
	routes, err = s.Routes()
	if err != nil || len(routes) != 1 || routes[0].CredentialID != "conn-a2" {
		t.Fatalf("custom assignment update did not replace prior account binding: routes=%#v err=%v", routes, err)
	}
	model.ConnectionIDs = []string{"conn-b"}
	if err := s.UpsertCatalogModel(model); err == nil {
		t.Fatal("custom model accepted an assignment to another provider's connection")
	}
	model.ConnectionIDs = nil
	if err := s.UpsertCatalogModel(model); err == nil {
		t.Fatal("custom model accepted an empty connection assignment")
	}
	routes, err = s.Routes()
	if err != nil || len(routes) != 1 || routes[0].CredentialID != "conn-a2" {
		t.Fatalf("rejected assignment update changed active routing state: routes=%#v err=%v", routes, err)
	}
}

func TestStaticCatalogAssignmentRoutesWithoutCreatingEntitlementEvidence(t *testing.T) {
	s, err := Open(t.TempDir() + "/static-assignments.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES('static','Static','https://static.test','openai_chat','ocg');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('account-a','static','A','api_key','a'),('account-b','static','B','api_key','b');`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "static-route", ProviderNodeID: "static", Kind: "discovered", ExternalID: "qwen3.8-max", DisplayName: "Qwen 3.8 Max", Raw: map[string]any{"source": string(ModelAssignmentStaticCatalog)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStaticCatalogAssignments("account-a", "static", []string{"static-route"}); err != nil {
		t.Fatal(err)
	}
	if entitlements, err := s.ConnectionModelEntitlements("static"); err != nil || len(entitlements) != 0 {
		t.Fatalf("static source created observed entitlement evidence: %#v err=%v", entitlements, err)
	}
	routes, err := s.Routes()
	if err != nil || len(routes) != 1 || routes[0].CredentialID != "account-a" {
		t.Fatalf("static route did not expand only to its assigned account: %#v err=%v", routes, err)
	}
	models, err := s.Models()
	if err != nil || len(models) != 1 || !reflect.DeepEqual(models[0].ConnectionIDs, []string{"account-a"}) || !reflect.DeepEqual(models[0].ConnectionAssignments, []ModelConnectionAssignment{{ConnectionID: "account-a", Source: ModelAssignmentStaticCatalog}}) {
		t.Fatalf("static assignment did not survive catalog projection: %#v err=%v", models, err)
	}
	available, err := s.DiscoveredRoutes("static")
	if err != nil || len(available) != 1 {
		t.Fatalf("static route projection=%#v err=%v", available, err)
	}
	statuses := map[string]string{}
	for _, evidence := range available[0].ConnectionAvailability {
		statuses[evidence.ConnectionID] = evidence.Status
	}
	if statuses["account-a"] != "assigned" || statuses["account-b"] != EntitlementUnknown {
		t.Fatalf("assignment was conflated with entitlement or leaked to another account: %#v", statuses)
	}
	if err := s.SetStaticCatalogAssignments("account-a", "static", nil); err != nil {
		t.Fatal(err)
	}
	routes, err = s.Routes()
	if err != nil || len(routes) != 0 {
		t.Fatalf("removed static assignment remained routable: %#v err=%v", routes, err)
	}
}

func TestCustomRouteAssignmentsMigrateToTypedModelAssignments(t *testing.T) {
	path := t.TempDir() + "/assignment-migration.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES('provider','Provider','https://provider.test','openai_chat','p');
INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('connection','provider','Account','api_key','key');
INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name) VALUES('route','provider','custom','model-x','Model X');
CREATE TABLE custom_model_connections(model_id TEXT NOT NULL,connection_id TEXT NOT NULL,PRIMARY KEY(model_id,connection_id));
INSERT INTO custom_model_connections(model_id,connection_id) VALUES('route','connection');`); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	models, err := s.Models()
	if err != nil || len(models) != 1 || !reflect.DeepEqual(models[0].ConnectionIDs, []string{"connection"}) || !reflect.DeepEqual(models[0].ConnectionAssignments, []ModelConnectionAssignment{{ConnectionID: "connection", Source: ModelAssignmentUser}}) {
		t.Fatalf("migrated route assignment=%#v err=%v", models, err)
	}
	var oldTableCount int
	if err := s.DB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='custom_model_connections'`).Scan(&oldTableCount); err != nil || oldTableCount != 0 {
		t.Fatalf("legacy custom assignment table remains: count=%d err=%v", oldTableCount, err)
	}
}
