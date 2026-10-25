package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestFetchModelSourceJSONBoundsPrivacyAndHeaderOwnership(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		reject bool
	}{{"valid", 200, `{"data":[]}`, false}, {"status", 401, `private-model-config-marker`, true}, {"oversize", 200, strings.Repeat("x", 65), true}} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("X-Trace") != "fixture" {
					t.Error("model source did not present selected credential/headers")
				}
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			headers := http.Header{"X-Trace": []string{"fixture"}}
			body, err := fetchModelSourceJSON(t.Context(), ModelSourceInput{URL: server.URL, Client: server.Client(), Headers: headers, Credential: kernel.Credential{Secret: "fixture-key"}, Presentation: kernel.CredentialPresentation{Header: "Authorization", Prefix: "Bearer "}}, 64)
			if (err != nil) != test.reject {
				t.Fatalf("bounded fetch success=%v", err == nil)
			}
			if err != nil && strings.Contains(err.Error(), "private-model-config-marker") {
				t.Fatal("model error body reflected")
			}
			if !test.reject && !bytes.Equal(body, []byte(test.body)) {
				t.Fatal("successful model response changed")
			}
			if headers.Get("Authorization") != "" {
				t.Fatal("credential mutated shared headers")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fetchModelSourceJSON(ctx, ModelSourceInput{URL: "http://127.0.0.1:1"}, 64); !errors.Is(err, context.Canceled) {
		t.Fatalf("model fetch cancellation lost: %v", err)
	}
}
