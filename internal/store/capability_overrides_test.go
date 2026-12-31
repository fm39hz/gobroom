package store

import (
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestModelCapabilityAssertionSurvivesRefreshAndCanBeWithdrawn(t *testing.T) {
	s, err := Open(t.TempDir() + "/models.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO provider_nodes(id,name,base_url,protocol,prefix) VALUES ('a','A','https://a.test','openai_chat','one');
		INSERT INTO connections(id,provider_node_id,name,credential_type,secret_ref) VALUES('c','a','C','api_key','x')`); err != nil {
		t.Fatal(err)
	}
	refresh := func(profile kernel.CapabilityProfile) {
		t.Helper()
		if err := s.UpsertCatalogModel(UpsertCatalogModelInput{ID: "route", ProviderNodeID: "a", Kind: "discovered", ExternalID: "m", DisplayName: "M", Profile: profile}); err != nil {
			t.Fatal(err)
		}
		if err := s.RecordConnectionModelSnapshot("c", "a", []string{"m"}, true, "test"); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(want kernel.SupportState) {
		t.Helper()
		routes, err := s.Routes()
		if err != nil || len(routes) != 1 || routes[0].Profile[kernel.CapabilityTools].State != want {
			t.Fatalf("routes=%+v err=%v want %q", routes, err, want)
		}
		discovered, err := s.DiscoveredRoutes("")
		if err != nil || len(discovered) != 1 || discovered[0].Profile[kernel.CapabilityTools].State != want {
			t.Fatalf("discovered=%+v err=%v want %q", discovered, err, want)
		}
	}
	refresh(nil)
	expect("")
	if err := s.SetModelCapability("route", kernel.CapabilityTools, kernel.SupportNative); err != nil {
		t.Fatal(err)
	}
	expect(kernel.SupportNative)
	refresh(kernel.CapabilityProfile{kernel.CapabilityTools: {State: kernel.SupportUnsupported}})
	expect(kernel.SupportNative)
	if err := s.SetModelCapability("route", kernel.CapabilityTools, kernel.SupportUnknown); err != nil {
		t.Fatal(err)
	}
	expect(kernel.SupportUnsupported)

	for _, bad := range []struct{ id, capability, state string }{
		{"missing", kernel.CapabilityTools, "native"}, {"route", "tools", "native"}, {"route", kernel.CapabilityTools, "yes"},
	} {
		if err := s.SetModelCapability(bad.id, bad.capability, kernel.SupportState(bad.state)); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
