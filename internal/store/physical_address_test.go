package store

import (
	"slices"
	"testing"
)

// An aggregator's ID says where a model is. Models named after that address by
// an earlier rule, or before the catalog declared it, are cleaned up.
func TestReconcileNamesModelsNotServers(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES
		('direct','Direct','https://d.test','openai_chat','zz'),('hub','Hub','https://h.test','openai_chat','hub')`); err != nil {
		t.Fatal(err)
	}
	add := func(id, node, external string, raw map[string]any) {
		t.Helper()
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: id, ProviderNodeID: node, Kind: "discovered", ExternalID: external, DisplayName: external, Raw: raw}); err != nil {
			t.Fatal(err)
		}
	}
	reconcile := func() PhysicalReconcileResult {
		t.Helper()
		result, err := s.ReconcilePhysicalModels()
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	offers := map[string]string{
		"one": "srv_1:glm-5.3", "two": "srv_2:openrouter/z-ai/glm-5.3", "own": "srv_2:ergo", "router": "srv_1:auto", "nothing": "default:",
	}
	add("glm", "direct", "z-ai/glm-5.3", nil)
	for id, external := range offers {
		add(id, "hub", external, nil)
	}
	reconcile()
	if _, err := s.PhysicalModel("srv_2:ergo"); err != nil {
		t.Fatalf("without a declaration the ID is all there is: %v", err)
	}

	// The next refresh stores what the catalog declares.
	add("one", "hub", offers["one"], map[string]any{"model": "glm-5.3", "owned_by": "someone.example"})
	add("own", "hub", offers["own"], map[string]any{"model": 7})
	reconcile()
	models, err := s.PhysicalModels()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, model := range models {
		names = append(names, model.Name)
	}
	if !slices.Equal(names, []string{"ergo", "glm-5.3"}) {
		t.Fatalf("models = %q", names)
	}
	var sources []string
	for _, source := range models[1].Sources {
		sources = append(sources, source.RouteID)
	}
	slices.Sort(sources[1:])
	if !slices.Equal(sources, []string{"glm", "one", "two"}) { // the direct offer first
		t.Fatalf("sources of glm-5.3 = %q", sources)
	}
	if again := reconcile(); again.Created+again.Retired+again.Assigned != 0 {
		t.Fatalf("a second pass changed something: %+v", again)
	}

	routes, err := s.DiscoveredRoutes("hub")
	if err != nil || len(routes) != len(offers) {
		t.Fatalf("routes = %d, %v", len(routes), err)
	}
	for _, route := range routes {
		if route.ExternalID != offers[route.ID] {
			t.Errorf("the address of %s changed to %q", route.ID, route.ExternalID)
		}
		if route.ID == "one" && (route.ModelName != "glm-5.3" || route.Server != "srv_1" || route.ServerName != "someone.example") {
			t.Errorf("route = %+v", route)
		}
	}
}
