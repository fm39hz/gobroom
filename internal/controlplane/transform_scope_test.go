package controlplane

import (
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/store"
)

func modelBinding(scope string) kernel.TransformBinding {
	return kernel.TransformBinding{
		ID: "binding", TransformRef: extensions.Ref{Kind: kernel.RequestTransformKind, ID: "fixture", ContractVersion: 1},
		Enabled: true, Scope: kernel.TransformScope{Kind: kernel.TransformScopeModel, ID: scope},
	}
}

func TestLoaderResolvesModelScopedTransformsToStableIDs(t *testing.T) {
	s, err := store.Open(t.TempDir() + "/scopes.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertComboModel(store.ComboModel{Name: "junior", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	combo, err := s.ComboModel("junior")
	if err != nil {
		t.Fatal(err)
	}
	expect := func(want string) {
		t.Helper()
		snapshot, err := (Loader{Store: s}).LoadSnapshot(1)
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.TransformBindings) != 1 || snapshot.TransformBindings[0].Scope.ID != want {
			t.Fatalf("bindings=%+v want scope %q", snapshot.TransformBindings, want)
		}
	}
	for scope, want := range map[string]string{"junior": combo.ID, combo.ID: combo.ID, "not-created-yet": "not-created-yet"} {
		if err := s.UpsertTransformBinding(modelBinding(scope)); err != nil {
			t.Fatal(err)
		}
		expect(want)
	}

	if err := s.UpsertTransformBinding(modelBinding("junior")); err != nil {
		t.Fatal(err)
	}
	combo.Name = "senior"
	if err := s.UpsertComboModel(combo); err != nil {
		t.Fatal(err)
	}
	expect(combo.ID)
}

func TestModelScopeRejectsAmbiguousName(t *testing.T) {
	_, err := resolveModelScopes([]kernel.TransformBinding{modelBinding("same")},
		[]store.PhysicalModel{{ID: "phy_1", Name: "same"}}, []store.ComboModel{{ID: "cmb_1", Name: "same"}})
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("err=%v", err)
	}
}
