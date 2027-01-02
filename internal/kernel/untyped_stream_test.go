package kernel

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type untypedRoundTripper struct {
	status      int
	contentType string
}

func (r untypedRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	header := http.Header{}
	if r.contentType != "" {
		header.Set("Content-Type", r.contentType)
	}
	return &http.Response{StatusCode: r.status, Header: header, Body: io.NopCloser(strings.NewReader("event: x\n\n"))}, nil
}

func TestTransportLabelsOnlyUntypedRequestedStreams(t *testing.T) {
	const sse = "text/event-stream"
	for _, tc := range []struct {
		name, accept, contentType, want string
		status                          int
	}{
		{"untyped stream", sse, "", sse, 200},
		{"declared type wins", sse, "application/json", "application/json", 200},
		{"error stays untyped", sse, "", "", 429},
		{"stream was optional", "application/json, " + sse, "", "", 200},
		{"no preference", "", "", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.accept != "" {
				headers.Set("Accept", tc.accept)
			}
			client := &http.Client{Transport: untypedRoundTripper{tc.status, tc.contentType}}
			response, err := (HTTPTransport{Client: client}).Execute(context.Background(), UpstreamRequest{Method: http.MethodPost, URL: "https://issuer.invalid/responses", Headers: headers})
			if err != nil {
				t.Fatal(err)
			}
			if got := response.Headers.Get("Content-Type"); got != tc.want {
				t.Fatalf("content type %q, want %q", got, tc.want)
			}
		})
	}
}
