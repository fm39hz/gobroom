package store

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestReconcileRetiresOnlyUntouchedProvisionalModels(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix)
		VALUES ('a','A','https://a.test','openai_chat','one')`); err != nil {
		t.Fatal(err)
	}
	ids := []string{"alias", "exact", "rename", "published", "edited", "referenced", "unknown", "legacy"}
	for _, id := range ids {
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{
			ID: id, ProviderNodeID: "a", Kind: "discovered", ExternalID: id, DisplayName: id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ReconcilePhysicalModels(); err != nil {
		t.Fatal(err)
	}
	owner := PhysicalModel{Name: "manual", Enabled: true}
	protected := make(map[string]PhysicalModel)
	for _, id := range ids {
		model, err := s.PhysicalModel(id)
		if err != nil {
			t.Fatal(err)
		}
		ref := RouteReference{RouteID: id, Fidelity: kernel.FidelityExact}
		switch id {
		case "alias":
			ref.Fidelity = kernel.FidelityAlias
			ref.Evidence = []kernel.Evidence{{Source: "operator", Note: "verified"}}
		case "rename":
			model.Name = "renamed"
		case "published":
			model.Discoverable = true
		case "edited":
			model.Limits.MaxInputTokens = 1234
		case "referenced":
			if err := s.UpsertComboModel(ComboModel{
				Name: "combo", Members: []ModelReference{{Kind: PhysicalReference, ID: model.ID}},
			}); err != nil {
				t.Fatal(err)
			}
		case "unknown":
			ref.Fidelity = kernel.FidelityUnknown
		case "legacy":
			model.Sources[0].Evidence[0].Note = "no-authoritative-identity-evidence"
		}
		owner.Sources = append(owner.Sources, ref)
		if id == "rename" || id == "published" || id == "edited" || id == "legacy" {
			if err := s.UpsertPhysicalModel(model); err != nil {
				t.Fatal(err)
			}
		}
		if id != "exact" && id != "alias" {
			protected[model.ID] = model
		}
	}
	if err := s.UpsertPhysicalModel(owner); err != nil {
		t.Fatal(err)
	}
	before, err := s.PhysicalModel(owner.Name)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ReconcilePhysicalModels()
	if err != nil || result.Retired != 2 || result.Created != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	for _, id := range []string{"alias", "exact"} {
		if _, err := s.PhysicalModel(id); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("retired %q: %v", id, err)
		}
	}
	protected[before.ID] = before
	for id, want := range protected {
		got, err := s.PhysicalModel(id)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("protected %q changed: %+v err=%v", id, got, err)
		}
	}
	repeat, err := s.ReconcilePhysicalModels()
	if err != nil || repeat.Retired != 0 || repeat.Created != 0 {
		t.Fatalf("repeat=%+v err=%v", repeat, err)
	}
}

func TestReconcilePhysicalModelsPreservesBindings(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES
		('a','A','https://a.test','openai_chat','one'),
		('b','B','https://b.test','openai_chat','two')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES
		('first','a','First','api_key','first'),('second','a','Second','api_key','second')`); err != nil {
		t.Fatal(err)
	}
	for _, route := range []UpsertCatalogModelInput{
		{ID: "manual", ProviderNodeID: "a", Kind: "discovered", ExternalID: "old", DisplayName: "Old"},
		{ID: "a-model", ProviderNodeID: "a", Kind: "custom", ExternalID: "same", DisplayName: "Same", ConnectionIDs: []string{"first", "second"}},
		{ID: "b-model", ProviderNodeID: "b", Kind: "discovered", ExternalID: "same", DisplayName: "Same"},
	} {
		if err := s.UpsertCatalogModel(route); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertPhysicalModel(PhysicalModel{
		Name: "one/same", Enabled: true, Discoverable: true,
		Sources: []RouteReference{{RouteID: "manual", Fidelity: kernel.FidelityUnknown}},
	}); err != nil {
		t.Fatal(err)
	}
	manual, err := s.PhysicalModel("one/same")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(ComboModel{
		Name: "two/same", Members: []ModelReference{{Kind: PhysicalReference, ID: manual.ID}},
	}); err != nil {
		t.Fatal(err)
	}
	result, err := s.ReconcilePhysicalModels()
	if err != nil || result.Total != 3 || result.Created != 1 || result.Assigned != 1 || result.Skipped != 1 || result.Unresolved != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	// The second offer of the name gets no vendor-prefixed twin.
	if models, err := s.PhysicalModels(); err != nil || len(models) != 2 {
		t.Fatalf("models=%+v err=%v", models, err)
	}
	for name, id := range map[string]string{"same": "a-model"} {
		model, err := s.PhysicalModel(name)
		if err != nil || model.Discoverable || !model.Enabled || len(model.Sources) != 1 ||
			model.Sources[0].RouteID != id || model.Sources[0].Fidelity != kernel.FidelityExact ||
			model.Policy.Ref != kernel.StrategyRef("priority-fallback", 1) {
			t.Fatalf("model=%+v err=%v", model, err)
		}
		if id == "a-model" && len(model.Sources[0].Evidence) != 3 {
			t.Fatalf("account evidence=%+v", model.Sources[0].Evidence)
		}
	}
	before, err := s.PhysicalModels()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectionModelSnapshot("first", "a", nil, true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectionModelSnapshot("second", "a", nil, true, "test"); err != nil {
		t.Fatal(err)
	}
	result, err = s.ReconcilePhysicalModels()
	if err != nil || result.Created != 0 || result.Assigned != 0 || result.Missing != 1 || result.Unresolved != 1 ||
		!reflect.DeepEqual(result.UnresolvedRouteIDs, []string{"a-model"}) ||
		!reflect.DeepEqual(result.MissingRouteIDs, []string{"manual"}) {
		t.Fatalf("repeat result=%+v err=%v", result, err)
	}
	after, err := s.PhysicalModels()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("models changed on repeat: %+v err=%v", after, err)
	}
	combo, err := s.ComboModel("two/same")
	if err != nil || len(combo.Members) != 1 || combo.Members[0].ID != manual.ID {
		t.Fatalf("combo=%+v err=%v", combo, err)
	}
}

func TestReconcilePhysicalModelsRollsBackOnFailure(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix)
		VALUES ('a','A','https://a.test','openai_chat','one')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO model_catalog(id,provider_node_id,kind,external_id,display_name)
		VALUES ('a','a','discovered','a','A'),('b','a','discovered','b','B')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_second_source BEFORE INSERT ON physical_model_sources
		WHEN NEW.route_id='b' BEGIN SELECT RAISE(ABORT,'rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReconcilePhysicalModels(); err == nil {
		t.Fatal("expected reconciliation to fail")
	}
	models, err := s.PhysicalModels()
	if err != nil || len(models) != 0 {
		t.Fatalf("models after rollback=%+v err=%v", models, err)
	}
}

func TestReconcileGroupsQualifiedIDsAcrossProviders(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES
		('a','A','https://a.test','openai_chat','one'),
		('b','B','https://b.test','openai_chat','two'),
		('c','C','https://c.test','openai_chat','three'),
		('d','D','https://d.test','openai_chat','four')`); err != nil {
		t.Fatal(err)
	}
	add := func(id, node, external string) {
		t.Helper()
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: id, ProviderNodeID: node, Kind: "discovered", ExternalID: external, DisplayName: external}); err != nil {
			t.Fatal(err)
		}
	}
	reconcile := func(created, assigned int) {
		t.Helper()
		result, err := s.ReconcilePhysicalModels()
		if err != nil || result.Created != created || result.Assigned != assigned {
			t.Fatalf("result=%+v err=%v, want created=%d assigned=%d", result, err, created, assigned)
		}
	}
	routes := func(name string) []string {
		t.Helper()
		model, err := s.PhysicalModel(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var ids []string
		for _, source := range model.Sources {
			ids = append(ids, source.RouteID)
		}
		return ids
	}

	add("a-glm", "a", "z-ai/glm-5.3")
	add("a-free", "a", "z-ai/glm-5.3:free")
	add("a-bare", "a", "glm-5.3")
	add("b-glm", "b", "Z-AI/glm-5.3")
	add("b-bare", "b", "glm-5.3")
	add("a-batch", "a", "z-ai/glm-5.3:batch")
	add("a-router", "a", "openrouter/auto")
	reconcile(2, 5) // the model and its free tier; the batch offer and the router stay in the catalog
	if got := routes("glm-5.3"); !reflect.DeepEqual(got, []string{"a-bare", "a-glm", "b-glm", "b-bare"}) {
		t.Fatalf("grouped routes=%v", got)
	}
	reconcile(0, 0)

	// A provider added later joins the untouched group under the same ID.
	before, err := s.PhysicalModel("glm-5.3")
	if err != nil {
		t.Fatal(err)
	}
	add("c-glm", "c", "z-ai/glm-5.3")
	reconcile(0, 1)
	after, err := s.PhysicalModel("glm-5.3")
	if err != nil || after.ID != before.ID || len(after.Sources) != 5 {
		t.Fatalf("after=%+v err=%v", after, err)
	}

	// Removing a source is a correction that the next pass must not undo.
	after.Sources = after.Sources[:4]
	if err := s.UpsertPhysicalModel(after); err != nil {
		t.Fatal(err)
	}
	reconcile(0, 0)
	if got := routes("glm-5.3"); !reflect.DeepEqual(got, []string{"a-bare", "a-glm", "b-glm", "b-bare"}) {
		t.Fatalf("removed source was restored: %v", got)
	}
	if models, err := s.PhysicalModels(); err != nil || len(models) != 2 {
		t.Fatalf("the removed source became its own model: %+v err=%v", models, err)
	}

	reconcile(0, 0)

	// An edited group still accepts routes cataloged after the edit.
	add("d-glm", "d", "z-ai/glm-5.3")
	if _, err := s.DB.Exec(`UPDATE model_catalog SET created_at=datetime('now','+1 minute') WHERE id='d-glm'`); err != nil {
		t.Fatal(err)
	}
	reconcile(0, 1)
	if got := routes("glm-5.3"); !reflect.DeepEqual(got, []string{"a-bare", "a-glm", "b-glm", "b-bare", "d-glm"}) {
		t.Fatalf("routes after later provider=%v", got)
	}
}
