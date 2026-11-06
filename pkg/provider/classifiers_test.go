package provider_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestPublicHTTPJSONClassifierComposition(t *testing.T) {
	options := provider.HTTPJSONErrorClassifierOptions{TypePath: "/error/type", QuotaTypes: []string{"FixtureBudgetSpent"}}
	c, err := provider.NewHTTPJSONClassifier(options)
	if err != nil {
		t.Fatal(err)
	}
	options.QuotaTypes[0] = "changed"
	outcome := c.ClassifyOutcome(429, http.Header{"Retry-After": {"60"}}, []byte(`{"error":{"type":"FixtureBudgetSpent"}}`))
	if outcome.Cause != "quota_exhausted" || outcome.RetryAt.Before(time.Now().Add(55*time.Second)) {
		t.Fatalf("public classifier lost owned options or retry guidance: %+v", outcome)
	}
	if _, err := provider.NewHTTPJSONClassifier(provider.HTTPJSONErrorClassifierOptions{DefaultScope: "foreign"}); err == nil {
		t.Fatal("invalid scope admitted")
	}
}

func TestPublicHTTPJSONClassifierRejectsOverflowRetry(t *testing.T) {
	c, err := provider.NewHTTPJSONClassifier(provider.HTTPJSONErrorClassifierOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"18446744074", "999999999999999999999999999999", "-1", "0", "not a date"} {
		if at := c.ClassifyOutcome(429, http.Header{"Retry-After": {value}}, nil).RetryAt; !at.IsZero() {
			t.Fatalf("invalid delay %q became retry time %v", value, at)
		}
	}
}
