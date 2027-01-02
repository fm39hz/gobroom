package store

import (
	"slices"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/ranking"
)

func TestPinsSurviveReconcileAndRename(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES ('a','A','https://a.test','openai_chat','one')`); err != nil {
		t.Fatal(err)
	}
	route := func(id, external string) {
		t.Helper()
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: id, ProviderNodeID: "a", Kind: "discovered", ExternalID: external, DisplayName: external}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReconcilePhysicalModels(); err != nil {
			t.Fatal(err)
		}
	}
	route("r1", "glm-9")
	route("r2", "other")
	first, err := s.PinModel("glm-9", true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.PinModel("other", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinModel("glm-9", true); err != nil { // pinning again keeps its place
		t.Fatal(err)
	}
	// A vendor appears for the bare name, so reconciliation renames the model.
	// An unpinned one would be deleted and derived again under a new ID.
	route("r3", "z-ai/glm-9")
	if pins, err := s.PinnedModels(); err != nil || !slices.Equal(pins, []string{first, second}) {
		t.Fatalf("pins = %v, %v; want %s and %s", pins, err, first, second)
	}
	if err := s.DeletePhysicalModel("other"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinModel(first, false); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.DB.QueryRow(`SELECT count(*) FROM model_pins`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d pins left, %v", left, err)
	}
}

func TestRankingSnapshotReplacesOnlyItsSource(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	day := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for _, snapshot := range []ranking.Snapshot{
		{Source: "arena", FetchedAt: day},
		{Source: "openrouter", FetchedAt: day},
		{Source: "arena", FetchedAt: day.AddDate(0, 0, 1)},
	} {
		if err := s.SaveRankingSnapshot(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.RankingSnapshots()
	if err != nil || len(got) != 2 || !got[0].FetchedAt.Equal(day.AddDate(0, 0, 1)) || !got[1].FetchedAt.Equal(day) {
		t.Fatalf("snapshots = %+v, %v", got, err)
	}
}
