package externalprovider

import (
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

// This independent module cannot import gobroom/internal. Exact alias evidence
// and resolution must use the same domain contract through the public SDK.
func TestIndependentIdentityResolution(t *testing.T) {
	a := provider.SourceKey{Model: provider.ProviderModelKey{ProviderID: "first", UpstreamID: "opaque/a"}, ConnectionID: "account-a"}
	b := provider.SourceKey{Model: provider.ProviderModelKey{ProviderID: "second", UpstreamID: "opaque:b"}, ConnectionID: "account-b"}
	rules := &provider.IdentityRuleMetadata{
		Reference: provider.IdentityRuleRef{ID: "independent.exact", Version: "1"},
		Bindings: []provider.IdentityRuleBinding{
			{Source: a.Model, CanonicalKey: "known-model"},
			{Source: b.Model, CanonicalKey: "known-model"},
		},
	}
	var resolver provider.IdentityResolver = provider.DefaultIdentityResolver{}
	first, err := resolver.Resolve(provider.IdentityInput{Source: a, Rule: rules})
	if err != nil {
		t.Fatal(err)
	}
	second, err := resolver.Resolve(provider.IdentityInput{Source: b, Rule: rules})
	if err != nil {
		t.Fatal(err)
	}
	if first.State != provider.ResolutionResolved || first.CanonicalKey != second.CanonicalKey || first.GroupingKey == "" || first.GroupingKey != second.GroupingKey || first.Rule != rules.Reference {
		t.Fatalf("exact module evidence did not resolve consistently: %#v / %#v", first, second)
	}
	unknown, err := resolver.Resolve(provider.IdentityInput{Source: provider.SourceKey{Model: provider.ProviderModelKey{ProviderID: "third", UpstreamID: "known-model"}, ConnectionID: "account-c"}, Rule: rules})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.State != provider.ResolutionUnresolved || unknown.CanonicalKey == first.CanonicalKey {
		t.Fatalf("unregistered spelling was guessed into the group: %#v", unknown)
	}
}
