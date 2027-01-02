package kernel

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestFailureTextRemovesCredentials(t *testing.T) {
	credential := Credential{
		Secret:         "plain-secret-value",
		RequestHeaders: http.Header{"Authorization": {"Custom header-secret-value"}},
		AuthContext:    AuthContext{"machine": "machine-secret-value"},
	}
	for input, want := range map[string]string{
		"rejected plain-secret-value":                            "rejected [redacted]",
		"rejected header-secret-value":                           "rejected [redacted]",
		"machine-secret-value is unknown":                        "[redacted] is unknown",
		"sent Bearer abcdefghijkl":                               "sent [redacted]",
		"key sk-proj-abcdefghijklmnop is invalid":                "key [redacted] is invalid",
		`Get "https://x.test/v1?key=abc&alt=sse": EOF`:           `Get "https://x.test/v1?[redacted]": EOF`,
		"line one\n\x1b[31mline two":                             "line one [31mline two",
		"no such model z-ai/glm-5.3-flash-free, did you mean x?": "no such model z-ai/glm-5.3-flash-free, did you mean x?",
	} {
		if got := safeFailureText(input, credential); got != want {
			t.Errorf("%q became %q, want %q", input, got, want)
		}
	}
	if got := FailureText(errors.New(strings.Repeat("x", 5000))); len(got) > maxFailureTextRunes+40 {
		t.Errorf("text is not bounded: %d bytes", len(got))
	}
}

func TestErrorBodyText(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":{"message":"busy","type":"server_error","code":"overloaded"}}`:                  "busy (server_error, overloaded)",
		`{"error":{"message":"Provider returned error","code":502,"metadata":{"raw":"timeout"}}}`: "Provider returned error (502): timeout",
		`{"error":"invalid_grant"}`:  "invalid_grant",
		`{"message":"not allowed"}`:  "not allowed",
		`{"detail":"Not Found"}`:     "Not Found",
		`<html>bad gateway</html>`:   "<html>bad gateway</html>",
		``:                           "empty error response",
		`{"error":null,"status":17}`: `{"error":null,"status":17}`,
	} {
		if got := errorBodyText([]byte(body)); got != want {
			t.Errorf("%s became %q, want %q", body, got, want)
		}
	}
}
