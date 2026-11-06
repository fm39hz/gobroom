package runtime

import (
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/quota"
)

func TestQuotaSubjectIsolation(t *testing.T) {
	op := extensions.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}
	a := kernel.Route{ID: "a", NodeID: "alpha", CredentialID: "one", ExternalModel: "m", SessionOperationRef: op}
	b := a
	b.ID = "b"
	b.CredentialID = "two"
	c := a
	c.ID = "c"
	c.NodeID = "beta"
	d := a
	d.ID = "d"
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "local/network", "v1")
	other, _ := quota.NewSubject(quota.SubjectNetwork, "other/network", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "alpha.daily.v1", Operation: op}
	otherGroup := constraint
	otherGroup.Group = "beta.daily.v1"
	index, err := NewQuotaSubjectIndex([]kernel.Route{a, b, c, d}, []QuotaSubjectBinding{
		{RouteID: "a", Constraint: constraint}, {RouteID: "b", Constraint: constraint},
		{RouteID: "c", Constraint: otherGroup},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !index.Shares(a, b, constraint) {
		t.Fatal("host-admitted budget not shared")
	}
	if index.Shares(a, c, constraint) || index.Shares(a, d, constraint) {
		t.Fatal("unrelated or unknown membership merged")
	}
	forged := constraint
	forged.Subject = other
	if index.Shares(a, b, forged) {
		t.Fatal("provider-supplied foreign subject accepted")
	}
	wrongOp := b
	wrongOp.SessionOperationRef.ContractVersion = 2
	if index.Shares(a, wrongOp, constraint) {
		t.Fatal("operation version was ignored")
	}
	stale := a
	stale.HealthGeneration.Connection = "changed"
	if index.Shares(stale, b, constraint) {
		t.Fatal("stale origin route admitted")
	}
	constraint.Subject.Generation = "v2"
	if index.Shares(a, b, constraint) {
		t.Fatal("subject generation ignored")
	}
}

func TestQuotaSubjectBindingAuthority(t *testing.T) {
	a := kernel.Route{ID: "a", NodeID: "alpha", CredentialID: "one", ExternalModel: "m"}
	subject, _ := quota.NewSubject(quota.SubjectNetwork, "local/network", "v1")
	constraint := quota.ConstraintRef{Subject: subject, Group: "alpha.daily.v1"}
	conflicting := constraint
	conflicting.Subject.Generation = "v2"
	for name, bindings := range map[string][]QuotaSubjectBinding{
		"unknown route":          {{RouteID: "not-present", Constraint: constraint}},
		"invalid subject":        {{RouteID: "a", Constraint: quota.ConstraintRef{Group: "alpha.daily.v1"}}},
		"duplicate":              {{RouteID: "a", Constraint: constraint}, {RouteID: "a", Constraint: constraint}},
		"conflicting generation": {{RouteID: "a", Constraint: constraint}, {RouteID: "a", Constraint: conflicting}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewQuotaSubjectIndex([]kernel.Route{a}, bindings); err == nil {
				t.Fatal("invalid host binding admitted")
			}
		})
	}
	index, err := NewQuotaSubjectIndex([]kernel.Route{a}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if index.Shares(a, a, constraint) {
		t.Fatal("network/profile similarity inferred membership without configuration")
	}
}
