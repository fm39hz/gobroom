package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
)

func splitFixture(t *testing.T) (*Store, PhysicalModel) {
	t.Helper()
	s, err := Open(t.TempDir() + "/split.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol) VALUES('node','Provider','https://provider.test','openai_chat')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"route-a", "route-b", "route-c"} {
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: id, ProviderNodeID: "node", Kind: "discovered", ExternalID: id, DisplayName: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "foreign-route", ProviderNodeID: "node", Kind: "discovered", ExternalID: "foreign", DisplayName: "Foreign"}); err != nil {
		t.Fatal(err)
	}
	model := PhysicalModel{Name: "source", Identity: kernel.PhysicalIdentity{CanonicalName: "canonical", Family: "family", Revision: "v1", Pinned: true},
		Sources: []RouteReference{{RouteID: "route-a", Fidelity: kernel.FidelityAlias, Evidence: []kernel.Evidence{{Source: "catalog", Note: "evidence-a"}}}, {RouteID: "route-b", Fidelity: kernel.FidelityUnknown}, {RouteID: "route-c", Fidelity: kernel.FidelityCompatible}},
		Policy:  StrategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Profile: kernel.CapabilityProfile{"reasoning": {State: kernel.SupportNative}},
		Limits: kernel.TokenLimits{MaxInputTokens: 12345}, Reasoning: normalize.ThinkingIntent{Mode: "optional", Effort: "medium"},
		AllowCompatibleSources: true, Discoverable: true, Enabled: true}
	if err := s.UpsertPhysicalModel(model); err != nil {
		t.Fatal(err)
	}
	model, err = s.PhysicalModel("source")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertComboModel(ComboModel{Name: "combo", Members: []ModelReference{{Kind: PhysicalReference, ID: "source"}}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return s, model
}

func TestPhysicalSplitPreservesOrderMetadataAndCombo(t *testing.T) {
	s, original := splitFixture(t)
	draft, err := s.PreviewPhysicalSplit(context.Background(), PhysicalSplitPreviewInput{Source: "source", TargetName: "target", RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if draft.ExpectedSourceRevision == "" || !reflect.DeepEqual(draft.Target.Sources, original.Sources[:1]) {
		t.Fatalf("draft=%#v", draft)
	}
	result, err := s.SplitPhysicalModel(context.Background(), draft)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Source.Sources, original.Sources[1:]) {
		t.Fatalf("remaining sources=%#v", result.Source.Sources)
	}
	if !reflect.DeepEqual(result.Target.Sources, original.Sources[:1]) || result.Target.Identity != original.Identity || !reflect.DeepEqual(result.Target.Profile, original.Profile) || result.Target.AllowCompatibleSources != original.AllowCompatibleSources || result.Target.Discoverable {
		t.Fatalf("target=%#v", result.Target)
	}
	combo, err := s.ComboModel("combo")
	if err != nil || !reflect.DeepEqual(combo.Members, []ModelReference{{Kind: PhysicalReference, ID: original.ID}}) {
		t.Fatalf("combo=%#v err=%v", combo, err)
	}
}

func TestPhysicalSplitReclassificationClearsIntrinsicClaims(t *testing.T) {
	s, _ := splitFixture(t)
	draft, err := s.PreviewPhysicalSplit(context.Background(), PhysicalSplitPreviewInput{Source: "source", TargetName: "target", CanonicalName: "reviewed", RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Target.Identity != (kernel.PhysicalIdentity{CanonicalName: "reviewed"}) || len(draft.Target.Profile) != 0 || draft.Target.Limits != (kernel.TokenLimits{}) || draft.Target.Reasoning != (normalize.ThinkingIntent{}) {
		t.Fatalf("reclassified identity retained claims: %#v", draft.Target)
	}
	if edge := draft.Target.Sources[0]; edge.Fidelity != kernel.FidelityAlias || len(edge.Evidence) != 1 || edge.Evidence[0].Source != "user_assertion" {
		t.Fatalf("edge=%#v", edge)
	}
}

func TestPhysicalSplitSameCanonicalNameRetainsIntrinsicClaims(t *testing.T) {
	s, original := splitFixture(t)
	draft, err := s.PreviewPhysicalSplit(context.Background(), PhysicalSplitPreviewInput{Source: "source", TargetName: "target", CanonicalName: original.Identity.CanonicalName, RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Target.Identity != original.Identity || !reflect.DeepEqual(draft.Target.Profile, original.Profile) || draft.Target.Limits != original.Limits || draft.Target.Reasoning != original.Reasoning {
		t.Fatalf("same canonical name cleared intrinsic claims: got=%#v want identity=%#v profile=%#v limits=%#v reasoning=%#v", draft.Target, original.Identity, original.Profile, original.Limits, original.Reasoning)
	}
	if !reflect.DeepEqual(draft.Target.Sources[0], original.Sources[0]) {
		t.Fatalf("same canonical name rewrote source evidence: got=%#v want=%#v", draft.Target.Sources[0], original.Sources[0])
	}
}

func TestPhysicalSplitRejectsInvalidSelectionAndCollisions(t *testing.T) {
	s, _ := splitFixture(t)
	for _, input := range []PhysicalSplitPreviewInput{
		{Source: "source", TargetName: "empty", RouteIDs: nil},
		{Source: "source", TargetName: "duplicate", RouteIDs: []string{"route-a", "route-a"}},
		{Source: "source", TargetName: "unknown", RouteIDs: []string{"missing"}},
		{Source: "source", TargetName: "foreign", RouteIDs: []string{"foreign-route"}},
		{Source: "source", TargetName: "all", RouteIDs: []string{"route-a", "route-b", "route-c"}},
		{Source: "source", TargetName: "combo", RouteIDs: []string{"route-a"}},
	} {
		if _, err := s.PreviewPhysicalSplit(context.Background(), input); err == nil {
			t.Fatalf("accepted invalid input %#v", input)
		}
	}
}

func TestPhysicalSplitRejectsStaleDraft(t *testing.T) {
	s, model := splitFixture(t)
	draft, err := s.PreviewPhysicalSplit(context.Background(), PhysicalSplitPreviewInput{Source: "source", TargetName: "target", RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	model.LossPolicy = kernel.LossPolicy{Allow: []string{"generation.clamped"}}
	if err := s.UpsertPhysicalModel(model); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SplitPhysicalModel(context.Background(), draft); !errors.Is(err, ErrPhysicalSplitStale) {
		t.Fatalf("stale split error=%v", err)
	}
}

func TestPhysicalSplitTargetValidationRollsBackSource(t *testing.T) {
	s, original := splitFixture(t)
	draft, err := s.PreviewPhysicalSplit(context.Background(), PhysicalSplitPreviewInput{Source: "source", TargetName: "target", RouteIDs: []string{"route-a"}})
	if err != nil {
		t.Fatal(err)
	}
	draft.Target.Sources[0].RouteID = "missing"
	if _, err := s.SplitPhysicalModel(context.Background(), draft); err == nil {
		t.Fatal("expected target validation failure")
	}
	got, err := s.PhysicalModel("source")
	if err != nil || !reflect.DeepEqual(got.Sources, original.Sources) {
		t.Fatalf("source changed after rollback: %#v err=%v", got, err)
	}
	if _, err := s.PhysicalModel("target"); err == nil {
		t.Fatal("failed target write persisted")
	}
}
