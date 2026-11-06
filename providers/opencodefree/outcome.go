package opencodefree

import (
	"encoding/json"
	"encoding/json/jsontext"
	"net/http"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type outcomeClassifier struct{ base provider.HTTPJSONClassifier }

func newOutcomeClassifier() (outcomeClassifier, error) {
	base, err := provider.NewHTTPJSONClassifier(provider.HTTPJSONErrorClassifierOptions{})
	return outcomeClassifier{base: base}, err
}

func (outcomeClassifier) ID() string { return "opencode-free-outcome" }
func (c outcomeClassifier) Classify(status int, body []byte) provider.ErrorClass {
	return c.ClassifyOutcome(status, nil, body).Class
}
func (c outcomeClassifier) ClassifyOutcome(status int, headers http.Header, body []byte) provider.ClassifiedOutcome {
	// Reuse host status/header parsing, but do not feed a provider's prose into
	// generic quota heuristics. The hosted free error does not establish a
	// measurable balance, budget owner, reset or current server implementation.
	outcome := c.base.ClassifyOutcome(status, headers, nil)
	outcome.Scope = provider.ScopeRoute
	outcome.Recovery = provider.CredentialRecoveryNone
	outcome.Message = "upstream request failed"
	if outcome.Cause == provider.CauseSuccess {
		outcome.Message = ""
	}
	kind, valid := reportedErrorType(body)
	if status >= 200 && status < 300 && valid {
		outcome = c.ClassifyResponseError(body)
		outcome.StatusCode = status
		return outcome
	}
	if status >= 400 && !valid {
		outcome.Cause = provider.CauseUnknown
		outcome.Confidence = 0.4
		outcome.Message = "upstream returned unrecognized error evidence"
	}
	if status == http.StatusTooManyRequests && kind == "FreeUsageLimitError" {
		outcome.Class = provider.ErrorCooldown
		outcome.Cause = provider.CauseUnknown
		outcome.Confidence = 0.5
		outcome.Message = "upstream reported free usage refusal; budget scope is unverified"
	}
	if status == http.StatusForbidden && kind == "FreeTierError" {
		outcome.Message = "upstream restricts this client; supported access is required"
	}
	return outcome
}
func (c outcomeClassifier) ClassifyResponseError(body []byte) provider.ClassifiedOutcome {
	outcome := c.base.ClassifyResponseError(nil)
	outcome.Scope = provider.ScopeRoute
	outcome.Retry = provider.RetryNever
	if kind, _ := reportedErrorType(body); kind == "FreeUsageLimitError" {
		outcome.Cause = provider.CauseUnknown
		outcome.Message = "upstream reported free usage refusal inside an accepted response"
	}
	return outcome
}

func reportedErrorType(body []byte) (string, bool) {
	if len(body) == 0 || len(body) > 64<<10 || !jsontext.Value(body).IsValid() {
		return "", false
	}
	var envelope struct {
		Type  string `json:"type"`
		Error *struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return "", false
	}
	if envelope.Error != nil && envelope.Error.Type != "" {
		return envelope.Error.Type, true
	}
	switch envelope.Type {
	case "FreeUsageLimitError", "FreeTierError", "RateLimitError":
		return envelope.Type, true
	}
	return "", false
}
