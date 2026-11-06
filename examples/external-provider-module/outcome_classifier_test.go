package externalprovider

import (
	"net/http"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
)

// No OpenCode dependency: another module composes the same host parser with
// its own typed envelope paths and scope rather than copying its implementation.
func TestIndependentOutcomeClassifier(t *testing.T) {
	classifier, err := provider.NewHTTPJSONClassifier(provider.HTTPJSONErrorClassifierOptions{
		TypePath: "/failure/category", QuotaTypes: []string{"AllowanceSpent"}, QuotaScope: provider.ScopeOperation,
	})
	if err != nil {
		t.Fatal(err)
	}
	outcome := classifier.ClassifyOutcome(429, http.Header{"Retry-After": {"120"}}, []byte(`{"failure":{"category":"AllowanceSpent"}}`))
	if outcome.Cause != "quota_exhausted" || outcome.Scope != provider.ScopeOperation || outcome.RetryAt.IsZero() {
		t.Fatal("independent typed outcome did not compose")
	}
	ordinary := classifier.ClassifyOutcome(503, nil, []byte(`{"failure":{"category":"Busy"}}`))
	if ordinary.Cause != "capacity" || len(ordinary.Limits) != 0 {
		t.Fatal("unrelated error became a budget failure")
	}
}
