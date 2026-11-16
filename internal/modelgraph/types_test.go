package modelgraph

import (
	"encoding/json"
	"testing"
)

func TestGraphTypesKeepModelSourcePhysicalComboDistinct(t *testing.T) {
	model := ProviderModelKey{ProviderID: "provider", UpstreamID: "opaque/upstream"}
	source := SourceKey{Model: model, ConnectionID: "account"}
	if source.Model != model || source.ConnectionID != "account" {
		t.Fatalf("source lost typed identity: %#v", source)
	}
	if _, err := NewPhysicalReference("phy_abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewComboReference("cmb_abc"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind ModelReferenceKind
		id   string
	}{{ModelReferencePhysical, "cmb_abc"}, {ModelReferenceCombo, "phy_abc"}, {ModelReferencePhysical, ""}, {"guessed", "phy_abc"},
		{ModelReferencePhysical, "phy_has space"}, {ModelReferencePhysical, "phy_has/slash"}, {ModelReferencePhysical, "phy_has\\slash"},
		{ModelReferencePhysical, "phy_line\nbreak"}, {ModelReferencePhysical, "phy_tab\tchar"}, {ModelReferencePhysical, "phy_unicode-é"}} {
		if err := (ModelReference{Kind: tc.kind, ID: tc.id}).Validate(); err == nil {
			t.Errorf("accepted mismatched/empty reference %#v", tc)
		}
	}
	for _, raw := range []string{`{"kind":"physical","id":"phy_json-OK_9"}`, `{"kind":"physical","id":"phy_json/bad"}`, `{"kind":"combo","id":"phy_wrong-tag"}`} {
		var ref ModelReference
		if err := json.Unmarshal([]byte(raw), &ref); err != nil {
			t.Fatalf("decode reference %s: %v", raw, err)
		}
		err := ref.Validate()
		valid := raw == `{"kind":"physical","id":"phy_json-OK_9"}`
		if (err == nil) != valid {
			t.Errorf("decoded reference %s validation error = %v", raw, err)
		}
	}
	if string(NewPhysicalID())[:4] != "phy_" || string(NewComboID())[:4] != "cmb_" {
		t.Fatal("generated IDs lack type prefixes")
	}
}

func TestIdentityOverridePreservesPinnedExplicitAssignment(t *testing.T) {
	override := IdentityOverride{Source: ProviderModelKey{ProviderID: "p", UpstreamID: "opaque"}, PhysicalID: "phy_stable", CanonicalKey: "canonical", Revision: "rev-2", Pinned: true}
	if override.Source.UpstreamID != "opaque" || !override.Pinned || override.PhysicalID != "phy_stable" {
		t.Fatalf("override lost explicit identity: %#v", override)
	}
	if MembershipAutomatic == MembershipExplicit || MembershipExplicit != "explicit" {
		t.Fatal("membership ownership values are not distinct")
	}
}
