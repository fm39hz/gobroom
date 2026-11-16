package modelgraph

import "testing"

func testSource(provider, upstream, connection string) SourceKey {
	return SourceKey{Model: ProviderModelKey{ProviderID: ProviderID(provider), UpstreamID: UpstreamModelID(upstream)}, ConnectionID: ConnectionID(connection)}
}

func TestIdentityResolutionPrecedence(t *testing.T) {
	src := testSource("p", "m", "c")
	ref := IdentityRuleRef{ID: "rules", Version: "2"}
	evidence := IdentityEvidence{Kind: "declared", Reference: "manifest", Version: "1"}
	in := IdentityInput{Source: src, ProviderCanonicalKey: "provider-key", ProviderEvidence: &evidence,
		Rule: &IdentityRuleMetadata{Reference: ref, Bindings: []IdentityRuleBinding{{Source: src.Model, CanonicalKey: "rule-key"}}}, RuleReference: &ref,
		Override: &IdentityOverride{Source: src.Model, PhysicalID: PhysicalID("phy_phys"), CanonicalKey: "user-key", Revision: ConfigRevision("r1"), Pinned: true}}
	got, err := (DefaultIdentityResolver{}).Resolve(in)
	if err != nil || got.CanonicalKey != "user-key" || got.PhysicalID != PhysicalID("phy_phys") || got.Ownership != MembershipExplicit {
		t.Fatalf("override precedence: %#v, %v", got, err)
	}
	in.Override = nil
	got, err = (DefaultIdentityResolver{}).Resolve(in)
	if err != nil || got.CanonicalKey != "provider-key" {
		t.Fatalf("provider precedence: %#v, %v", got, err)
	}
	in.ProviderEvidence = nil
	got, err = (DefaultIdentityResolver{}).Resolve(in)
	if err != nil || got.CanonicalKey != "rule-key" || got.Rule != ref {
		t.Fatalf("rule precedence: %#v, %v", got, err)
	}
}

func TestResolverSeparatesRevisionQuantizationAndDynamicSources(t *testing.T) {
	resolver := DefaultIdentityResolver{}
	base := IdentityInput{Source: testSource("p", "m", "c"), Variant: IdentityVariant{Revision: "2026-01", Quantization: "q4"}}
	a, _ := resolver.Resolve(base)
	base.Variant.Revision = "2026-02"
	b, _ := resolver.Resolve(base)
	if a.CanonicalKey == b.CanonicalKey {
		t.Fatal("different revisions shared singleton identity")
	}
	base.Variant.Revision, base.Variant.Quantization = "2026-01", "q8"
	c, _ := resolver.Resolve(base)
	if a.CanonicalKey == c.CanonicalKey {
		t.Fatal("different quantizations shared singleton identity")
	}
	base.Variant.Dynamic = true
	c, _ = resolver.Resolve(base)
	if c.State != ResolutionDynamic {
		t.Fatalf("dynamic state = %q", c.State)
	}
}

func TestUnresolvedSourceAutomaticallyGetsSingletonPhysical(t *testing.T) {
	in := IdentityInput{Source: testSource("p", "unknown", "c")}
	a, err := (DefaultIdentityResolver{}).Resolve(in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := (DefaultIdentityResolver{}).Resolve(in)
	if err != nil {
		t.Fatal(err)
	}
	if a.CanonicalKey == "" || a.GroupingKey == "" || a.CanonicalKey != b.CanonicalKey || a.GroupingKey != b.GroupingKey || a.State != ResolutionUnresolved || a.Ownership != MembershipAutomatic {
		t.Fatalf("not a stable unresolved identity: %#v / %#v", a, b)
	}
}

func TestSingletonKeyIsCollisionSafeAcrossDelimitedFields(t *testing.T) {
	one := testSource("p/a", "m", "c")
	two := testSource("p", "a/m", "c")
	a, _ := (DefaultIdentityResolver{}).Resolve(IdentityInput{Source: one})
	b, _ := (DefaultIdentityResolver{}).Resolve(IdentityInput{Source: two})
	if a.CanonicalKey == b.CanonicalKey {
		t.Fatal("distinct structured source identities collided")
	}
}

func TestProviderAndRuleEvidenceMustAttestVariants(t *testing.T) {
	src := testSource("p", "m", "c")
	variant := IdentityVariant{Revision: "rev2", Quantization: "q8"}
	evidence := IdentityEvidence{Kind: "declared", Reference: "manifest"}
	base := IdentityInput{Source: src, Variant: variant, ProviderCanonicalKey: "shared", ProviderEvidence: &evidence}
	got, err := (DefaultIdentityResolver{}).Resolve(base)
	if err != nil || got.State != ResolutionUnresolved {
		t.Fatalf("unattested provider declaration resolved variant: %#v, %v", got, err)
	}
	base.Rule = &IdentityRuleMetadata{Reference: IdentityRuleRef{ID: "r", Version: "1"}, Bindings: []IdentityRuleBinding{{Source: src.Model, CanonicalKey: "shared"}}}
	got, err = (DefaultIdentityResolver{}).Resolve(base)
	if err != nil || got.State != ResolutionUnresolved {
		t.Fatalf("unattested rule resolved variant: %#v, %v", got, err)
	}
	attested := variant
	base.Rule.Bindings[0].Variant, base.Rule.Bindings[0].VariantAttested = variant, true
	got, err = (DefaultIdentityResolver{}).Resolve(base)
	if err != nil || got.State != ResolutionResolved || got.CanonicalKey != "shared" {
		t.Fatalf("matching variant evidence rejected: %#v, %v", got, err)
	}
	base.ProviderVariant = &attested
	base.Rule = nil
	got, err = (DefaultIdentityResolver{}).Resolve(base)
	if err != nil || got.State != ResolutionResolved {
		t.Fatalf("matching provider variant evidence rejected: %#v, %v", got, err)
	}
}

func TestConflictingExactRuleBindingsAreRejected(t *testing.T) {
	src := testSource("p", "m", "c")
	in := IdentityInput{Source: src, Rule: &IdentityRuleMetadata{Reference: IdentityRuleRef{ID: "r", Version: "1"}, Bindings: []IdentityRuleBinding{{Source: src.Model, CanonicalKey: "a"}, {Source: src.Model, CanonicalKey: "b"}}}}
	got, err := (DefaultIdentityResolver{}).Resolve(in)
	if err != ErrConflictingIdentityBindings || got.CanonicalKey != "" {
		t.Fatalf("conflicting bindings were not rejected: %#v, %v", got, err)
	}
}

func TestRuleUpdateCannotUndoPinnedCorrection(t *testing.T) {
	src := testSource("p", "m", "c")
	in := IdentityInput{Source: src, Override: &IdentityOverride{Source: src.Model, PhysicalID: PhysicalID("phy_corrected"), CanonicalKey: "corrected-key", Revision: ConfigRevision("rev-8"), Pinned: true}, Rule: &IdentityRuleMetadata{Reference: IdentityRuleRef{ID: "r", Version: "99"}, Bindings: []IdentityRuleBinding{{Source: src.Model, CanonicalKey: "new-rule-key"}}}}
	got, err := (DefaultIdentityResolver{}).Resolve(in)
	if err != nil || got.CanonicalKey != "corrected-key" || got.PhysicalID != PhysicalID("phy_corrected") || got.Rule.ID != "" {
		t.Fatalf("rule overwrote correction: %#v, %v", got, err)
	}
}

func TestExactRulesAliasAcrossProviders(t *testing.T) {
	a, b := testSource("p1", "opaque-a", "c1"), testSource("p2", "opaque-b", "c2")
	rule := &IdentityRuleMetadata{Reference: IdentityRuleRef{ID: "shared", Version: "1"}, Bindings: []IdentityRuleBinding{{Source: a.Model, CanonicalKey: "canonical-x"}, {Source: b.Model, CanonicalKey: "canonical-x"}}}
	resolver := DefaultIdentityResolver{}
	ra, _ := resolver.Resolve(IdentityInput{Source: a, Rule: rule})
	rb, _ := resolver.Resolve(IdentityInput{Source: b, Rule: rule})
	if ra.CanonicalKey != rb.CanonicalKey || ra.Rule != rb.Rule {
		t.Fatalf("exact aliases differ: %#v %#v", ra, rb)
	}
	if ra.GroupingKey == "" || ra.GroupingKey != rb.GroupingKey {
		t.Fatalf("exact cross-provider aliases have different grouping keys: %#v %#v", ra, rb)
	}
}

func TestGroupingKeySeparatesAttestedVariantsAndSingletonNamespace(t *testing.T) {
	src := testSource("p", "m", "c")
	resolver := DefaultIdentityResolver{}
	variantA := IdentityVariant{Revision: "r1", Quantization: "q4"}
	variantB := IdentityVariant{Revision: "r2", Quantization: "q4"}
	rule := &IdentityRuleMetadata{Reference: IdentityRuleRef{ID: "r", Version: "1"}, Bindings: []IdentityRuleBinding{
		{Source: src.Model, CanonicalKey: "canonical-x", Variant: variantA, VariantAttested: true},
	}}
	a, _ := resolver.Resolve(IdentityInput{Source: src, Variant: variantA, Rule: rule})
	rule.Bindings[0].Variant = variantB
	b, _ := resolver.Resolve(IdentityInput{Source: src, Variant: variantB, Rule: rule})
	if a.CanonicalKey != b.CanonicalKey || a.GroupingKey == b.GroupingKey {
		t.Fatalf("attested variants merged: %#v %#v", a, b)
	}
	c, _ := resolver.Resolve(IdentityInput{Source: src})
	declared, _ := resolver.Resolve(IdentityInput{Source: src, ProviderCanonicalKey: c.CanonicalKey, ProviderEvidence: &IdentityEvidence{Kind: "provider", Reference: "manifest"}})
	if declared.CanonicalKey != c.CanonicalKey || declared.GroupingKey == c.GroupingKey {
		t.Fatalf("declared label collided with unresolved singleton namespace: %#v %#v", declared, c)
	}
}

func TestDynamicOverridePreservesDynamicState(t *testing.T) {
	src := testSource("p", "dynamic", "c")
	in := IdentityInput{Source: src, Variant: IdentityVariant{Dynamic: true}, Override: &IdentityOverride{Source: src.Model, PhysicalID: PhysicalID("phy_dynamic"), CanonicalKey: "chosen", Revision: ConfigRevision("r1"), Pinned: true}}
	got, err := (DefaultIdentityResolver{}).Resolve(in)
	if err != nil || got.State != ResolutionDynamic || got.PhysicalID != PhysicalID("phy_dynamic") {
		t.Fatalf("dynamic override lost dynamic fidelity: %#v, %v", got, err)
	}
}

func TestEmptyProviderEvidenceIsNotAuthoritative(t *testing.T) {
	src := testSource("p", "m", "c")
	got, err := (DefaultIdentityResolver{}).Resolve(IdentityInput{Source: src, ProviderCanonicalKey: "claim", ProviderEvidence: &IdentityEvidence{}})
	if err != nil || got.State != ResolutionUnresolved {
		t.Fatalf("empty evidence resolved identity: %#v, %v", got, err)
	}
}
