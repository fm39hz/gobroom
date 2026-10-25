package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestModelExecutionObservationLookupWithoutInventoryAndSelectedAccount(t *testing.T) {
	s, connection, input := catalogImportFixture(t)
	input.Models = nil
	input.ExternalIDs = []string{"model-a"}
	input.ModelExecutionData = map[string][]extensions.ModelExecutionValue{"model-a": executionTestValues(`{"native":"observation-a"}`)}
	executionTestImport(t, s, input)
	models, err := s.Models()
	if err != nil || len(models) != 0 {
		t.Fatal("lookup fixture unexpectedly has inventory")
	}
	first, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "model-a")
	if err != nil || len(first.Values) != 1 {
		t.Fatalf("unselected observation unavailable: %v", err)
	}
	first.Values[0].Value[0] = '!'
	second, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "model-a")
	if err != nil || !json.Valid(second.Values[0].Value) {
		t.Fatal("lookup buffers alias another read")
	}
	other, err := s.CreateConnection(CreateConnectionInput{ProviderNodeID: input.Node.ID, Name: "other", CredentialType: "api_key", Secret: "other"})
	if err != nil {
		t.Fatal(err)
	}
	otherBinding, err := s.ConnectionCredentialBinding(context.Background(), other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if missing, err := s.ReadModelExecutionObservation(context.Background(), otherBinding, input.Node, "model-a"); err != nil || len(missing.Values) != 0 {
		t.Fatal("another account borrowed observation")
	}
	if missing, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "other-model"); err != nil || len(missing.Values) != 0 {
		t.Fatal("another model borrowed observation")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.ReadModelExecutionObservation(ctx, input.Expected, input.Node, "model-a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("lookup ignored cancellation: %v", err)
	}
	if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, ModelsPath: "/different-models"}); err != nil {
		t.Fatal(err)
	}
	if stale, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "model-a"); err != nil || len(stale.Values) != 0 {
		t.Fatal("stale captured endpoint read an observation")
	}
	if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, ModelsPath: input.Node.ModelsPath}); err != nil {
		t.Fatal(err)
	}
	if restored, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "model-a"); err != nil || len(restored.Values) != 1 {
		t.Fatal("identical restored scope lost observation")
	}
	disabled := false
	if _, err := s.UpdateConnection(UpdateConnectionInput{ID: connection.ID, Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if stale, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "model-a"); err != nil || len(stale.Values) != 0 {
		t.Fatal("disabled account read observations")
	}
	enabled := true
	if _, err := s.UpdateConnection(UpdateConnectionInput{ID: connection.ID, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateConnection(UpdateConnectionInput{ID: connection.ID, Secret: "replacement"}); err != nil {
		t.Fatal(err)
	}
	if stale, err := s.ReadModelExecutionObservation(context.Background(), input.Expected, input.Node, "model-a"); err != nil || len(stale.Values) != 0 {
		t.Fatal("old principal binding read previous account data")
	}
}

func TestModelExecutionDispatchScopeRechecksNodeAndRetainsPrincipalRenewal(t *testing.T) {
	s, connection, input := catalogImportFixture(t)
	if err := s.ValidateModelExecutionScope(context.Background(), input.Expected, input.Node); err != nil {
		t.Fatal(err)
	}
	credential, ok := s.ConnectionCredentialByID(connection.ID)
	if !ok {
		t.Fatal("missing fixture credential")
	}
	if _, err := s.CompareAndSwapConnectionCredential(context.Background(), credential, "renewed", CredentialRenewal); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateModelExecutionScope(context.Background(), input.Expected, input.Node); err != nil {
		t.Fatal("same-principal renewal revoked model context")
	}
	if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, ModelsPath: "/changed"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateModelExecutionScope(context.Background(), input.Expected, input.Node); !errors.Is(err, ErrModelExecutionScopeChanged) {
		t.Fatalf("late endpoint edit not fenced: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.ValidateModelExecutionScope(ctx, input.Expected, input.Node); !errors.Is(err, context.Canceled) {
		t.Fatalf("scope validation ignored cancellation: %v", err)
	}
}
