package store

import (
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestReconcileUpgradesOnlyUntouchedAutomaticModels(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES ('a','A','https://a.test','openai_chat','one');
		INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('c','a','C','api_key','x')`); err != nil {
		t.Fatal(err)
	}
	external := map[string]string{"plain": "v/plain", "gone": "v/gone", "batch": "v/plain:batch", "used": "v/used:free", "edited": "v/edited", "bare": "solo"}
	listed := []string{"v/plain", "v/plain:batch", "v/used:free", "v/edited", "solo"}
	for id, model := range external {
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: id, ProviderNodeID: "a", Kind: "discovered", ExternalID: model, DisplayName: model}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordConnectionModelSnapshot("c", "a", append(listed, "v/gone"), true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectionModelSnapshot("c", "a", listed, true, "test"); err != nil {
		t.Fatal(err)
	}
	// Recreate what version 1 of the rule wrote.
	ids := map[string]string{}
	for id, model := range external {
		now := time.Now().UTC()
		evidence := kernel.Evidence{Source: qualifiedIdentityPrefix + "1", ObservedAt: now, Note: model}
		if id == "bare" {
			evidence.Source = singletonIdentityEvidence
		}
		if err := s.UpsertPhysicalModel(PhysicalModel{Name: "old/" + model, Enabled: true, Sources: []RouteReference{{RouteID: id, Fidelity: kernel.FidelityAlias, Evidence: []kernel.Evidence{evidence}}}}); err != nil {
			t.Fatal(err)
		}
		created, err := s.PhysicalModel("old/" + model)
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = created.ID
		if id != "edited" {
			if _, err := s.DB.Exec(`UPDATE physical_models SET updated_at=? WHERE id=?`, now.Format(time.RFC3339Nano), created.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.UpsertComboModel(ComboModel{Name: "role", Enabled: true, Members: []ModelReference{{Kind: PhysicalReference, ID: ids["used"]}}}); err != nil {
		t.Fatal(err)
	}
	result, err := s.ReconcilePhysicalModels()
	if err != nil || result.Retired != 4 || result.Created != 2 || result.Skipped != 2 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	models, err := s.PhysicalModels()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, model := range models {
		got[model.Name] = model.ID
	}
	if len(got) != 4 || got["plain"] == "" || got["solo"] == "" || got["used:free"] != ids["used"] || got["old/v/edited"] != ids["edited"] {
		t.Fatalf("models=%v ids=%v", got, ids)
	}
	repeat, err := s.ReconcilePhysicalModels()
	if err != nil || repeat.Retired != 0 || repeat.Created != 0 {
		t.Fatalf("repeat=%+v err=%v", repeat, err)
	}

	// Once one vendor publishes the bare name, the singleton joins its group.
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "vendor", ProviderNodeID: "a", Kind: "discovered", ExternalID: "v/solo", DisplayName: "solo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReconcilePhysicalModels(); err != nil {
		t.Fatal(err)
	}
	if solo, err := s.PhysicalModel("solo"); err != nil || len(solo.Sources) != 2 {
		t.Fatalf("solo=%+v err=%v", solo, err)
	}
}
