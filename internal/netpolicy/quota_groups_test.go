package netpolicy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestQuotaSubjectNetworkGroups(t *testing.T) {
	cfg := Config{QuotaGroups: []QuotaGroup{{ID: "office", Generation: "v1", Budget: "alpha.daily.v1", Connections: []string{"one", "two"}}}}
	if err := cfg.ValidateShape(); err != nil {
		t.Fatal(err)
	}
	owned := cfg.Owned()
	owned.QuotaGroups[0].Connections[0] = "changed"
	if cfg.QuotaGroups[0].Connections[0] != "one" {
		t.Fatal("group membership aliases mutable config")
	}
	portable, err := json.Marshal(cfg.Requirements())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(portable), "office") || strings.Contains(string(portable), "alpha.daily") {
		t.Fatal("private quota groups leaked through portable network requirements")
	}
	for _, group := range []QuotaGroup{
		{ID: "office", Budget: "alpha.daily.v1", Connections: []string{"one"}},
		{ID: "office", Generation: "v1", Budget: "alpha.daily.v1"},
		{ID: "office", Generation: "v1", Budget: "alpha.daily.v1", Connections: []string{"one", "one"}},
		{ID: "office", Generation: "v1", Budget: strings.Repeat("x", 129), Connections: []string{"one"}},
	} {
		if (Config{QuotaGroups: []QuotaGroup{group}}).ValidateShape() == nil {
			t.Fatal("invalid quota group admitted")
		}
	}
	cfg.QuotaGroups = append(cfg.QuotaGroups, cfg.QuotaGroups[0])
	if cfg.ValidateShape() == nil {
		t.Fatal("duplicate group admitted")
	}
}
