package opencodefree

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestOpenCodeRefusalEvidence(t *testing.T) {
	data, err := os.ReadFile("testdata/limits/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name    string
		Status  int
		Headers http.Header
		Body    string
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	c, err := newOutcomeClassifier()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			outcome := c.ClassifyOutcome(tc.Status, tc.Headers, []byte(tc.Body))
			if len(outcome.Limits) != 0 {
				t.Fatal("unquantified refusal became a measured quota window")
			}
			if outcome.Scope != provider.ScopeRoute || outcome.Recovery.Effective() != provider.CredentialRecoveryNone {
				t.Fatal("unknown scope widened or credential recovery requested")
			}
			switch tc.Name {
			case "client-restriction":
				if outcome.Cause != "permission" || outcome.Retry != provider.RetryNever {
					t.Fatalf("client restriction became retryable: %+v", outcome)
				}
			case "generic-rate":
				if outcome.Cause != "rate_limited" {
					t.Fatal("generic rate evidence lost")
				}
			case "accepted-error":
				if outcome.Cause == "success" || outcome.Effect != provider.EffectAccepted {
					t.Fatal("accepted error reported success or rejection")
				}
			default:
				if outcome.Cause != "unknown" {
					t.Fatalf("unverified free refusal became a known quota: %+v", outcome)
				}
			}
			if strings.Contains(outcome.Message, tc.Body) {
				t.Fatal("raw response leaked into diagnostics")
			}
		})
	}
	for _, body := range []string{strings.Repeat("x", (64<<10)+1), `{"error":{"type":"FreeUsageLimitError"},"error":{"type":"other"}}`} {
		outcome := c.ClassifyOutcome(429, nil, []byte(body))
		if outcome.Cause != "unknown" || len(outcome.Limits) != 0 || len(outcome.Message) > 256 {
			t.Fatal("unbounded or ambiguous evidence retained")
		}
	}
}

func TestOpenCodeResetAuthority(t *testing.T) {
	c, err := newOutcomeClassifier()
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"error":{"type":"FreeUsageLimitError","reset_at":"2099-01-01T00:00:00Z"}}`)
	for _, value := range []string{"60", time.Now().Add(60 * time.Second).UTC().Format(http.TimeFormat)} {
		start := time.Now()
		outcome := c.ClassifyOutcome(429, http.Header{"Retry-After": {value}, "Date": {"Thu, 01 Jan 1970 00:00:00 GMT"}}, body)
		if outcome.RetryAt.Before(start.Add(55*time.Second)) || outcome.RetryAt.After(start.Add(65*time.Second)) {
			t.Fatalf("retry guidance replaced by guessed reset: %+v", outcome)
		}
		if len(outcome.Limits) != 0 {
			t.Fatal("Retry-After fabricated quota ownership or remaining")
		}
	}
	for _, value := range []string{"", "invalid", "18446744074", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)} {
		if at := c.ClassifyOutcome(429, http.Header{"Retry-After": {value}}, body).RetryAt; !at.IsZero() {
			t.Fatalf("invented reset without valid guidance: %v", at)
		}
	}
}

func TestOpenCodeSuccessIsNotErrorEnvelope(t *testing.T) {
	c, err := newOutcomeClassifier()
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"type":"message","content":"ok"}`, `{"object":"chat.completion","choices":[]}`} {
		outcome := c.ClassifyOutcome(200, nil, []byte(body))
		if outcome.Cause != "success" || outcome.Message != "" {
			t.Fatal("successful response type was classified as an error")
		}
	}
}

func TestOpenCodeAcceptedStreamFailure(t *testing.T) {
	_, base := provider.NewChatCodecs()
	decoder := profileDecoder{base: base}
	for name, wire := range map[string]string{
		"error":     "data: {\"error\":{\"type\":\"FreeUsageLimitError\"}}\n\n",
		"empty":     "data: [DONE]\n\n",
		"truncated": "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			complete := false
			err := decoder.Decode(context.Background(), provider.UpstreamResponse{Status: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}, func(event provider.ResponseEvent) error {
				if event.Kind == provider.EventResponseComplete {
					complete = true
				}
				return nil
			}, provider.StreamHooks{})
			if err == nil || complete {
				t.Fatal("failed/empty/truncated stream reported complete")
			}
		})
	}
}
