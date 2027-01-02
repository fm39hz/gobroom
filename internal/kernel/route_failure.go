package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// maxFailureTextRunes bounds diagnostic text. Providers may echo part of a
// rejected request, so the log keeps an explanation and never a whole body.
const maxFailureTextRunes = 400

// RouteFailure says why one route did not serve a request. It is local
// diagnostic evidence: the client only ever sees a ClientFailure.
type RouteFailure struct {
	Route  Route
	Cause  OutcomeCause
	Effect UpstreamEffect
	Status int // upstream HTTP status; zero when no response was rejected
	// Message is bounded and has credentials removed.
	Message string
	// Skipped routes were ruled out before any provider work.
	Skipped bool
	// Fallback reports whether another route was still allowed to run.
	Fallback bool
	Elapsed  time.Duration
}

// failureEvidence travels with a verdict until the route is reported.
type failureEvidence struct {
	cause   OutcomeCause
	effect  UpstreamEffect
	status  int
	message string
}

func (in *invocation) observeRouteFailure(ctx context.Context, route Route, result verdict, stopped bool, elapsed time.Duration) {
	if in.OnRouteFailure == nil || !result.next && result.err == nil {
		return
	}
	message := result.evidence.message
	if message == "" && result.err != nil {
		message = FailureText(result.err)
	}
	in.OnRouteFailure(ctx, RouteFailure{
		Route: route, Cause: result.evidence.cause, Effect: result.evidence.effect, Status: result.evidence.status,
		Message: message, Skipped: result.skipped, Fallback: result.next && !stopped, Elapsed: elapsed,
	})
}

// explain attaches the attempt's evidence while its credential is still known,
// so that a provider echoing the credential cannot put it in a log.
func (a *attempt) explain(result *verdict) {
	if result.err == nil {
		return
	}
	evidence := a.evidence
	if evidence.message == "" {
		evidence.message = failureCauseText(result.err)
	}
	evidence.message = safeFailureText(evidence.message, a.credential)
	result.evidence = evidence
}

// FailureText describes err for a local log: bounded, and without anything that
// looks like a credential.
func FailureText(err error) string {
	if err == nil {
		return ""
	}
	return safeFailureText(failureCauseText(err), Credential{})
}

// failureCauseText looks behind wrappers whose text is written for the client.
func failureCauseText(err error) string {
	var evidence *ProviderResponseError
	if errors.As(err, &evidence) {
		return errorBodyText(evidence.Data())
	}
	var suppressed *ReplaySuppressedError
	if errors.As(err, &suppressed) && suppressed.Cause != nil {
		return failureCauseText(suppressed.Cause)
	}
	var client *clientFailureError
	if errors.As(err, &client) && client.cause != nil {
		return failureCauseText(client.cause)
	}
	if errors.Is(err, context.Canceled) {
		return "request was cancelled before it finished"
	}
	return err.Error()
}

// errorBodyText extracts the explanation from the usual provider error shapes.
func errorBodyText(body []byte) string {
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		if text := strings.TrimSpace(string(body)); text != "" {
			return text
		}
		return "empty error response"
	}
	var nested struct {
		Message  string          `json:"message"`
		Type     string          `json:"type"`
		Code     json.RawMessage `json:"code"`
		Metadata struct {
			Raw json.RawMessage `json:"raw"`
		} `json:"metadata"`
	}
	text := envelope.Message
	if json.Unmarshal(envelope.Error, &nested) == nil {
		if nested.Message != "" {
			text = nested.Message
		}
		var labels []string
		for _, label := range []string{nested.Type, plainJSON(nested.Code)} {
			if label != "" {
				labels = append(labels, label)
			}
		}
		if len(labels) > 0 {
			text = strings.TrimSpace(text + " (" + strings.Join(labels, ", ") + ")")
		}
		// Aggregators keep the real provider's answer here.
		if raw := plainJSON(nested.Metadata.Raw); raw != "" {
			text += ": " + raw
		}
	} else if plain := plainJSON(envelope.Error); plain != "" {
		text = strings.TrimSpace(plain + " " + envelope.Message)
	}
	if text == "" {
		text = plainJSON(envelope.Detail)
	}
	if text == "" {
		text = strings.TrimSpace(string(body))
	}
	return text
}

func plainJSON(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	if value := strings.TrimSpace(string(raw)); value != "null" {
		return value
	}
	return ""
}

var (
	credentialPattern = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[a-z0-9._~+/=-]{8,}|\beyJ[\w-]{8,}(?:\.[\w-]+)*|\b(?:sk|pk|rk|key|ghp|gho|xox[a-z])[-_][\w.-]{12,}|\bya29\.[\w.-]+|\bAIza[\w-]{20,}`)
	queryPattern      = regexp.MustCompile(`\?[^\s"'<>]*=[^\s"'<>]*`)
)

func safeFailureText(text string, credential Credential) string {
	secrets := []string{credential.Secret}
	for _, values := range credential.RequestHeaders {
		for _, value := range values {
			secrets = append(secrets, value)
			if _, token, ok := strings.Cut(value, " "); ok {
				secrets = append(secrets, token)
			}
		}
	}
	for _, value := range credential.AuthContext {
		secrets = append(secrets, value)
	}
	for _, secret := range secrets {
		if len(secret) >= 6 {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	text = queryPattern.ReplaceAllString(text, "?[redacted]")
	text = credentialPattern.ReplaceAllString(text, "[redacted]")
	text = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(text, "?"), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if runes := []rune(text); len(runes) > maxFailureTextRunes {
		text = fmt.Sprintf("%s… (%d more characters)", string(runes[:maxFailureTextRunes]), len(runes)-maxFailureTextRunes)
	}
	return text
}
