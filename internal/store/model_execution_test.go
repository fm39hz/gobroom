package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
)

// These tests deliberately use an unregistered exact reference: the store
// enforces structural bounds; frozen-registry schema validation belongs upstream.
func executionTestValues(raw string) []extensions.ModelExecutionValue {
	return []extensions.ModelExecutionValue{{
		TypeRef: extensions.Ref{Kind: "model-execution-data", ID: "test.native-config", ContractVersion: 1},
		Value:   json.RawMessage(raw),
	}}
}

func executionTestImport(t *testing.T, s *Store, input CatalogImportInput) {
	t.Helper()
	if err := s.ImportConnectionCatalog(context.Background(), input); err != nil {
		t.Fatal(err)
	}
}

func executionTestRoute(t *testing.T, s *Store, connectionID, externalID string) RouteRecord {
	t.Helper()
	routes, err := s.Routes()
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range routes {
		if route.CredentialID == connectionID && route.ExternalModel == externalID {
			return route
		}
	}
	t.Fatalf("missing route for connection %q and external ID %q", connectionID, externalID)
	return RouteRecord{}
}

func executionTestWant(t *testing.T, route RouteRecord, raw string) {
	t.Helper()
	if raw == "" {
		if len(route.ExecutionData) != 0 {
			t.Fatal("route retained execution data outside its observation or owner scope")
		}
		return
	}
	want := executionTestValues(raw)
	if len(route.ExecutionData) != 1 || route.ExecutionData[0].TypeRef != want[0].TypeRef || !bytes.Equal(route.ExecutionData[0].Value, want[0].Value) {
		t.Fatal("route execution data differs from the account's observed value")
	}
}

func executionTestSeed(t *testing.T) (*Store, ConnectionRecord, CatalogImportInput) {
	t.Helper()
	s, connection, input := catalogImportFixture(t)
	input.ExternalIDs = []string{"model-a"}
	input.ModelExecutionData = map[string][]extensions.ModelExecutionValue{"model-a": executionTestValues(`{"native":"account-a","integer":9007199254740993}`)}
	executionTestImport(t, s, input)
	return s, connection, input
}

func TestModelExecutionAccountIsolationForSharedModel(t *testing.T) {
	s, first, input := executionTestSeed(t)
	second, err := s.CreateConnection(CreateConnectionInput{ProviderNodeID: input.Node.ID, Name: "second", CredentialType: "api_key", Secret: "secret-b"})
	if err != nil {
		t.Fatal(err)
	}
	input.Expected, err = s.ConnectionCredentialBinding(context.Background(), second.ID)
	if err != nil {
		t.Fatal(err)
	}
	input.ModelExecutionData = map[string][]extensions.ModelExecutionValue{"model-a": executionTestValues(`{"native":"account-b"}`)}
	executionTestImport(t, s, input)
	executionTestWant(t, executionTestRoute(t, s, first.ID, "model-a"), `{"native":"account-a","integer":9007199254740993}`)
	executionTestWant(t, executionTestRoute(t, s, second.ID, "model-a"), `{"native":"account-b"}`)
	input.ModelExecutionData = nil
	executionTestImport(t, s, input)
	executionTestWant(t, executionTestRoute(t, s, second.ID, "model-a"), "")
	executionTestWant(t, executionTestRoute(t, s, first.ID, "model-a"), `{"native":"account-a","integer":9007199254740993}`)
}

func TestModelExecutionStoresUnselectedObservedIDs(t *testing.T) {
	s, connection, input := executionTestSeed(t)
	input.ExternalIDs = []string{"model-a", "model-b"}
	input.ModelExecutionData["model-b"] = executionTestValues(`{"native":"unselected"}`)
	executionTestImport(t, s, input)
	models, err := s.Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 {
		t.Fatal("observed unselected ID unexpectedly created inventory")
	}
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "later-b", ProviderNodeID: input.Node.ID, Kind: "discovered", ExternalID: "model-b", DisplayName: "Later B"}); err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-b"), `{"native":"unselected"}`)
}

func TestModelExecutionObservationReplacementAndAbsence(t *testing.T) {
	tests := []struct {
		name     string
		observed []string
		complete bool
		data     map[string][]extensions.ModelExecutionValue
		want     string
	}{
		{"replace", []string{"model-a"}, false, map[string][]extensions.ModelExecutionValue{"model-a": executionTestValues(`{"native":"replacement"}`)}, `{"native":"replacement"}`},
		{"explicit empty clears", []string{"model-a"}, false, map[string][]extensions.ModelExecutionValue{"model-a": {}}, ""},
		{"missing observed clears", []string{"model-a"}, false, nil, ""},
		{"incomplete unobserved retains", []string{"model-b"}, false, nil, `{"native":"account-a","integer":9007199254740993}`},
		{"complete omitted deletes", []string{"model-b"}, true, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, connection, input := executionTestSeed(t)
			input.Models = nil
			input.ExternalIDs, input.Complete, input.ModelExecutionData = tt.observed, tt.complete, tt.data
			executionTestImport(t, s, input)
			// Restore entitlement without another data import so complete omission
			// cannot merely hide a stale row behind an unavailable route.
			if err := s.RecordConnectionModelSnapshot(connection.ID, input.Node.ID, []string{"model-a"}, false, "test"); err != nil {
				t.Fatal(err)
			}
			executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), tt.want)
		})
	}
}

func TestModelExecutionReplacesEntireSet(t *testing.T) {
	s, connection, input := executionTestSeed(t)
	other := executionTestValues(`{"other":true}`)[0]
	other.TypeRef.ID = "test.other-native-config"
	input.ModelExecutionData["model-a"] = append(input.ModelExecutionData["model-a"], other)
	executionTestImport(t, s, input)
	if len(executionTestRoute(t, s, connection.ID, "model-a").ExecutionData) != 2 {
		t.Fatal("initial execution set was not stored")
	}
	input.ModelExecutionData["model-a"] = executionTestValues(`{"replacement":true}`)
	executionTestImport(t, s, input)
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"replacement":true}`)
}

func TestModelExecutionStaticAssignmentsDoNotInventEntitlements(t *testing.T) {
	for _, allReturned := range []bool{false, true} {
		t.Run(fmt.Sprint(allReturned), func(t *testing.T) {
			s, connection, input := catalogImportFixture(t)
			input.Static = true
			if allReturned {
				input.ExternalIDs = []string{"model-a", "model-b"}
			}
			input.ModelExecutionData = map[string][]extensions.ModelExecutionValue{"model-a": executionTestValues(`{"static":true}`)}
			if allReturned {
				input.ModelExecutionData["model-b"] = executionTestValues(`{"static":"unselected"}`)
			}
			executionTestImport(t, s, input)
			executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"static":true}`)
			entitlements, err := s.ConnectionModelEntitlements(input.Node.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(entitlements) != 0 {
				t.Fatal("static execution data fabricated account entitlement evidence")
			}
			if allReturned {
				if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "later-b", ProviderNodeID: input.Node.ID, Kind: "discovered", ExternalID: "model-b", DisplayName: "B"}); err != nil {
					t.Fatal(err)
				}
				if err := s.SetStaticCatalogAssignments(connection.ID, input.Node.ID, []string{"route-a", "later-b"}); err != nil {
					t.Fatal(err)
				}
				executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-b"), `{"static":"unselected"}`)
			}
		})
	}
}

func TestModelExecutionCredentialRenewalRetainsButReplacementExcludes(t *testing.T) {
	s, connection, _ := executionTestSeed(t)
	before := executionTestRoute(t, s, connection.ID, "model-a")
	credential, ok := s.ConnectionCredentialByID(connection.ID)
	if !ok {
		t.Fatal("missing credential")
	}
	if _, err := s.CompareAndSwapConnectionCredential(context.Background(), credential, "renewed-secret", CredentialRenewal); err != nil {
		t.Fatal(err)
	}
	after := executionTestRoute(t, s, connection.ID, "model-a")
	executionTestWant(t, after, `{"native":"account-a","integer":9007199254740993}`)
	if before.ModelGeneration != after.ModelGeneration {
		t.Fatal("token-only renewal changed model generation")
	}
	credential, ok = s.ConnectionCredentialByID(connection.ID)
	if !ok {
		t.Fatal("missing renewed credential")
	}
	if _, err := s.CompareAndSwapConnectionCredential(context.Background(), credential, "replacement-secret", PrincipalReplacement); err != nil {
		t.Fatal(err)
	}
	after = executionTestRoute(t, s, connection.ID, "model-a")
	executionTestWant(t, after, "")
	if before.ModelGeneration == after.ModelGeneration {
		t.Fatal("excluding stale execution data did not change model generation")
	}
}

func TestModelExecutionScopeChangesExcludeOldValues(t *testing.T) {
	tests := []struct {
		name, query string
		connection  bool
	}{
		{"endpoint", `UPDATE provider_nodes SET base_url='https://other.test' WHERE id=?`, false},
		{"models path", `UPDATE provider_nodes SET models_path='/other-models' WHERE id=?`, false},
		{"protocol", `UPDATE provider_nodes SET protocol='openai_responses' WHERE id=?`, false},
		{"definition ID", `UPDATE provider_nodes SET definition_id='other-definition' WHERE id=?`, false},
		{"definition version", `UPDATE provider_nodes SET definition_contract_version=definition_contract_version+1 WHERE id=?`, false},
		{"credential type", `UPDATE connections SET credential_type='oauth2' WHERE id=?`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, connection, input := executionTestSeed(t)
			id := input.Node.ID
			if tt.connection {
				id = connection.ID
			}
			if _, err := s.DB.Exec(tt.query, id); err != nil {
				t.Fatal(err)
			}
			executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), "")
			var err error
			input.Expected, err = s.ConnectionCredentialBinding(context.Background(), connection.ID)
			if err != nil {
				t.Fatal(err)
			}
			input.Node, err = s.ProviderNode(input.Node.ID)
			if err != nil {
				t.Fatal(err)
			}
			input.ModelExecutionData["model-a"] = executionTestValues(`{"fresh-scope":true}`)
			executionTestImport(t, s, input)
			executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"fresh-scope":true}`)
		})
	}
}

func TestModelExecutionProviderOwnershipChangeExcludesOldValues(t *testing.T) {
	s, connection, input := executionTestSeed(t)
	other, err := s.CreateProviderNode(CreateProviderNodeInput{Name: "Other", Prefix: "other", BaseURL: input.Node.BaseURL, Protocol: input.Node.Protocol, DefinitionID: input.Node.DefinitionID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE connections SET provider_node_id=? WHERE id=?`, other.ID, connection.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE model_catalog SET provider_node_id=? WHERE id='route-a'`, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectionModelSnapshot(connection.ID, other.ID, []string{"model-a"}, false, "test"); err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), "")
}

func TestModelExecutionEndpointScopeRestoredWithoutEpoch(t *testing.T) {
	s, connection, input := executionTestSeed(t)
	if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, BaseURL: "https://other.test"}); err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), "")
	if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, BaseURL: input.Node.BaseURL}); err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"native":"account-a","integer":9007199254740993}`)
}

func TestModelExecutionReopenPreservesValuesAndScope(t *testing.T) {
	path := t.TempDir() + "/execution.db"
	s, connection := openCredentialRevisionFixture(t, path)
	t.Cleanup(func() { _ = s.Close() })
	binding, err := s.ConnectionCredentialBinding(context.Background(), connection.ID)
	if err != nil {
		t.Fatal(err)
	}
	node, err := s.ProviderNode(connection.ProviderNodeID)
	if err != nil {
		t.Fatal(err)
	}
	input := CatalogImportInput{ExecutionFingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Expected: binding, Node: node, ExternalIDs: []string{"model-a"}, Models: []UpsertCatalogModelInput{{ID: "route-a", ProviderNodeID: node.ID, Kind: "discovered", ExternalID: "model-a", DisplayName: "A"}}, ModelExecutionData: map[string][]extensions.ModelExecutionValue{"model-a": executionTestValues(`{"persisted":9007199254740993}`)}}
	executionTestImport(t, s, input)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"persisted":9007199254740993}`)
	if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: node.ID, ModelsPath: "/changed"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), "")
}

func TestModelExecutionStaleImportCannotReplaceValues(t *testing.T) {
	for _, mutation := range []string{"renewal", "principal", "endpoint", "definition", "type", "disabled"} {
		t.Run(mutation, func(t *testing.T) {
			s, connection, input := executionTestSeed(t)
			switch mutation {
			case "renewal", "principal":
				credential, ok := s.ConnectionCredentialByID(connection.ID)
				if !ok {
					t.Fatal("missing credential")
				}
				change := CredentialRenewal
				if mutation == "principal" {
					change = PrincipalReplacement
				}
				if _, err := s.CompareAndSwapConnectionCredential(context.Background(), credential, "new-secret", change); err != nil {
					t.Fatal(err)
				}
			case "endpoint":
				if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, BaseURL: "https://changed.test"}); err != nil {
					t.Fatal(err)
				}
			case "definition":
				if _, err := s.UpdateProviderNode(UpdateProviderNodeInput{ID: input.Node.ID, DefinitionContractVersion: 2}); err != nil {
					t.Fatal(err)
				}
			case "type":
				if _, err := s.UpdateConnection(UpdateConnectionInput{ID: connection.ID, CredentialType: "oauth2"}); err != nil {
					t.Fatal(err)
				}
			case "disabled":
				disabled := false
				if _, err := s.UpdateConnection(UpdateConnectionInput{ID: connection.ID, Enabled: &disabled}); err != nil {
					t.Fatal(err)
				}
			}
			input.Models = append(input.Models, UpsertCatalogModelInput{ID: "stale-new", ProviderNodeID: input.Node.ID, Kind: "discovered", ExternalID: "stale-new", DisplayName: "Stale"})
			input.ModelExecutionData["model-a"] = executionTestValues(`{"stale":true}`)
			if err := s.ImportConnectionCatalog(context.Background(), input); err == nil {
				t.Fatal("stale import committed")
			}
			var count int
			if err := s.DB.QueryRow(`SELECT count(*) FROM model_catalog WHERE id='stale-new'`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatal("stale import partially wrote inventory")
			}
			if mutation == "renewal" {
				executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"native":"account-a","integer":9007199254740993}`)
			}
		})
	}
}

func TestModelExecutionOwnsInputAndRouteBuffersAndChangesGeneration(t *testing.T) {
	s, connection, input := executionTestSeed(t)
	before := executionTestRoute(t, s, connection.ID, "model-a")
	input.ModelExecutionData["model-a"][0].Value[0] = '!'
	before.ExecutionData[0].Value[0] = '!'
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-a"), `{"native":"account-a","integer":9007199254740993}`)
	input.ModelExecutionData["model-a"] = executionTestValues(`{"native":"changed"}`)
	executionTestImport(t, s, input)
	after := executionTestRoute(t, s, connection.ID, "model-a")
	executionTestWant(t, after, `{"native":"changed"}`)
	if before.ModelGeneration == after.ModelGeneration {
		t.Fatal("execution data did not contribute to model generation")
	}
	executionTestImport(t, s, input)
	if again := executionTestRoute(t, s, connection.ID, "model-a"); again.ModelGeneration != after.ModelGeneration {
		t.Fatal("identical execution data changed model generation")
	}
}

func TestModelExecutionRouteJSONIsPrivate(t *testing.T) {
	s, connection, _ := executionTestSeed(t)
	route := executionTestRoute(t, s, connection.ID, "model-a")
	executionTestWant(t, route, `{"native":"account-a","integer":9007199254740993}`)
	encoded, err := json.Marshal(route)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("ExecutionData")) || bytes.Contains(encoded, []byte("executionData")) || bytes.Contains(encoded, []byte("account-a")) || bytes.Contains(encoded, []byte("test.native-config")) {
		t.Fatal("route JSON disclosed private execution data")
	}
}

func TestModelExecutionRoutesWithSingleDatabaseConnection(t *testing.T) {
	s, connection, _ := executionTestSeed(t)
	s.DB.SetMaxOpenConns(1)
	done := make(chan error, 1)
	go func() {
		routes, err := s.Routes()
		if err == nil && (len(routes) != 1 || routes[0].CredentialID != connection.ID || len(routes[0].ExecutionData) != 1) {
			err = fmt.Errorf("single-connection route load omitted execution data")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		// Release a mistaken nested query so fixture cleanup cannot deadlock.
		s.DB.SetMaxOpenConns(2)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
		t.Fatal("Routes blocked with one database connection; close route rows before loading data")
	}
}

func TestModelExecutionRejectsInvalidDataAtomically(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*CatalogImportInput)
	}{
		{"unobserved key", func(in *CatalogImportInput) {
			in.ModelExecutionData["not-observed"] = executionTestValues(`{"private":"payload-marker"}`)
		}},
		{"wrong kind", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"][0].TypeRef.Kind = "usage-value" }},
		{"missing ID", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"][0].TypeRef.ID = "" }},
		{"nonexact ref", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"][0].TypeRef.ContractVersion = 0 }},
		{"invalid JSON", func(in *CatalogImportInput) {
			in.ModelExecutionData["model-a"][0].Value = json.RawMessage(`{"private":"payload-marker"`)
		}},
		{"missing JSON", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"][0].Value = nil }},
		{"duplicate ref", func(in *CatalogImportInput) {
			in.ModelExecutionData["model-a"] = append(in.ModelExecutionData["model-a"], in.ModelExecutionData["model-a"][0])
		}},
		{"nine refs", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"] = executionTestManyValues(9, 8) }},
		{"value over 64 KiB", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"] = executionTestManyValues(1, 64<<10) }},
		{"encoded value over 64 KiB", func(in *CatalogImportInput) {
			in.ModelExecutionData["model-a"] = executionTestValues(`"` + strings.Repeat("<", 12000) + `"`)
		}},
		{"model over 256 KiB", func(in *CatalogImportInput) { in.ModelExecutionData["model-a"] = executionTestManyValues(5, 60<<10) }},
		{"encoded model over 256 KiB", func(in *CatalogImportInput) {
			values := executionTestManyValues(5, 8)
			for i := range values {
				values[i].Value = json.RawMessage(`"` + strings.Repeat("<", 10000) + `"`)
			}
			in.ModelExecutionData["model-a"] = values
		}},
		{"catalog over 2048 entries", func(in *CatalogImportInput) {
			for i := 0; i < 2048; i++ {
				id := fmt.Sprintf("extra-%d", i)
				in.ExternalIDs = append(in.ExternalIDs, id)
				in.ModelExecutionData[id] = nil
			}
		}},
		{"catalog over 8 MiB", func(in *CatalogImportInput) {
			for i := 0; i < 150; i++ {
				id := fmt.Sprintf("extra-%d", i)
				in.ExternalIDs = append(in.ExternalIDs, id)
				in.ModelExecutionData[id] = executionTestManyValues(1, 60<<10)
			}
		}},
		{"encoded catalog over 8 MiB", func(in *CatalogImportInput) {
			for i := 0; i < 150; i++ {
				id := fmt.Sprintf("extra-%d", i)
				in.ExternalIDs = append(in.ExternalIDs, id)
				in.ModelExecutionData[id] = executionTestValues(`"` + strings.Repeat("<", 10000) + `"`)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, connection, input := executionTestSeed(t)
			before := executionTestRoute(t, s, connection.ID, "model-a")
			entitlements, err := s.ConnectionModelEntitlements(input.Node.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.Exec(`INSERT INTO model_availability(connection_id,model_ref,status) VALUES(?,?,'invalid')`, connection.ID, "model-a"); err != nil {
				t.Fatal(err)
			}
			input.Models = append(input.Models, UpsertCatalogModelInput{ID: "new-before-error", ProviderNodeID: input.Node.ID, Kind: "discovered", ExternalID: "new", DisplayName: "New"})
			input.Complete = true
			input.ModelExecutionData["model-a"] = executionTestValues(`{"private":"payload-marker"}`)
			tt.mutate(&input)
			if err := s.ImportConnectionCatalog(context.Background(), input); err == nil {
				t.Fatal("invalid execution data committed")
			} else if strings.Contains(err.Error(), "payload-marker") {
				t.Fatal("validation error disclosed payload bytes")
			}
			after := executionTestRoute(t, s, connection.ID, "model-a")
			executionTestWant(t, after, `{"native":"account-a","integer":9007199254740993}`)
			if before.ModelGeneration != after.ModelGeneration {
				t.Fatal("rejected import changed model generation")
			}
			models, err := s.Models()
			if err != nil || len(models) != 1 {
				t.Fatal("rejected import changed inventory", err)
			}
			afterEntitlements, err := s.ConnectionModelEntitlements(input.Node.ID)
			if err != nil || !reflect.DeepEqual(entitlements, afterEntitlements) {
				t.Fatal("rejected import changed entitlement evidence", err)
			}
			var health string
			if err := s.DB.QueryRow(`SELECT status FROM model_availability WHERE connection_id=? AND model_ref='model-a'`, connection.ID).Scan(&health); err != nil || health != "invalid" {
				t.Fatal("rejected import changed model health", err)
			}
		})
	}
}

func executionTestManyValues(count, stringBytes int) []extensions.ModelExecutionValue {
	values := make([]extensions.ModelExecutionValue, count)
	for i := range values {
		values[i] = executionTestValues(`"` + strings.Repeat("x", stringBytes) + `"`)[0]
		values[i].TypeRef.ID = fmt.Sprintf("test.native-%d", i)
	}
	return values
}

func TestModelExecutionImportFailureRollsBackReplacementAndOmission(t *testing.T) {
	s, connection, input := executionTestSeed(t)
	before := executionTestRoute(t, s, connection.ID, "model-a")
	input.Complete = true
	input.ExternalIDs = []string{"model-b"}
	input.ModelExecutionData = map[string][]extensions.ModelExecutionValue{"model-b": executionTestValues(`{"new":true}`)}
	input.Models = append(input.Models, UpsertCatalogModelInput{ID: "broken", ProviderNodeID: input.Node.ID, Kind: "discovered", ExternalID: "model-b", DisplayName: "Broken", Raw: map[string]any{"invalid": make(chan int)}})
	if err := s.ImportConnectionCatalog(context.Background(), input); err == nil {
		t.Fatal("failed inventory serialization committed catalog data")
	}
	after := executionTestRoute(t, s, connection.ID, "model-a")
	executionTestWant(t, after, `{"native":"account-a","integer":9007199254740993}`)
	if before.ModelGeneration != after.ModelGeneration {
		t.Fatal("failed import changed private model state")
	}
	if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "later-b", ProviderNodeID: input.Node.ID, Kind: "discovered", ExternalID: "model-b", DisplayName: "B"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConnectionModelSnapshot(connection.ID, input.Node.ID, []string{"model-b"}, false, "test"); err != nil {
		t.Fatal(err)
	}
	executionTestWant(t, executionTestRoute(t, s, connection.ID, "model-b"), "")
}

func TestModelExecutionAcceptsStructuralLimitsWithoutRegistry(t *testing.T) {
	s, connection, input := catalogImportFixture(t)
	input.ModelExecutionData = make(map[string][]extensions.ModelExecutionValue, 2048)
	input.ExternalIDs = []string{"model-a"}
	input.ModelExecutionData["model-a"] = executionTestManyValues(8, 8)
	for i := 1; i < 2048; i++ {
		id := fmt.Sprintf("observed-%d", i)
		input.ExternalIDs = append(input.ExternalIDs, id)
		input.ModelExecutionData[id] = nil
	}
	executionTestImport(t, s, input)
	if got := executionTestRoute(t, s, connection.ID, "model-a"); len(got.ExecutionData) != 8 {
		t.Fatal("store rejected or dropped structurally valid unregistered exact values")
	}
}
