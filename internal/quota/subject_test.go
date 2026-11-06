package quota

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestQuotaSubjectIdentity(t *testing.T) {
	a, err := NewSubject(SubjectNetwork, "host-a/private-egress-group", "v1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewSubject(SubjectNetwork, "host-a/private-egress-group", "v1")
	c, _ := NewSubject(SubjectNetwork, "host-b/private-egress-group", "v1")
	if a != b || a == c {
		t.Fatal("subject identity must be stable within its host owner, isolated across owners")
	}
	encoded, _ := json.Marshal(a)
	if strings.Contains(string(encoded), "private-egress") {
		t.Fatal("subject contains private derivation material")
	}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestQuotaSubjectBindingAuthority(t *testing.T) {
	valid, _ := NewSubject(SubjectNetwork, "host/group", "v1")
	for name, subject := range map[string]SubjectRef{
		"missing": {}, "foreign kind": {Kind: "ip", ID: valid.ID, Generation: "v1"},
		"raw ip":              {Kind: SubjectNetwork, ID: "192.0.2.1", Generation: "v1"},
		"missing generation":  {Kind: SubjectNetwork, ID: valid.ID},
		"invalid generation":  {Kind: SubjectNetwork, ID: valid.ID, Generation: "v1\nsecret"},
		"overlong generation": {Kind: SubjectNetwork, ID: valid.ID, Generation: strings.Repeat("x", 129)},
	} {
		t.Run(name, func(t *testing.T) {
			if subject.Validate() == nil {
				t.Fatal("invalid subject admitted")
			}
		})
	}
	if _, err := NewSubject(SubjectNetwork, "", "v1"); err == nil {
		t.Fatal("missing local owner admitted")
	}
	if _, err := NewSubject(SubjectNetwork, strings.Repeat("x", 4097), "v1"); err == nil {
		t.Fatal("unbounded local owner admitted")
	}
	for _, group := range []string{"", "private/url", strings.Repeat("x", 129)} {
		if (ConstraintRef{Subject: valid, Group: group}).Validate() == nil {
			t.Fatal("invalid group admitted")
		}
	}
	if (ConstraintRef{Subject: valid, Group: "alpha.daily.v1", Operation: extensions.Ref{Kind: "auth", ID: "login", ContractVersion: 1}}).Validate() == nil {
		t.Fatal("non-operation ref admitted")
	}
}
