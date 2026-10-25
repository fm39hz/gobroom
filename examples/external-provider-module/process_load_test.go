package externalprovider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
)

const processLoadBodyLimit = 64 << 10
const processLoadBearerToken = "process-perf-key"

const (
	processLoadTimeout    = 5 * time.Second
	processLoadWorkers    = 4
	processLoadMaxWorkers = 64
	processLoadMaxRate    = 10000
	processLoadMaxRun     = 10 * time.Minute
)

type processLoadReport struct {
	Metrics            vegeta.Metrics `json:"metrics"`
	Invalid            uint64         `json:"invalidBodies"`
	Elapsed            time.Duration  `json:"elapsedNs"`
	CompletedPerSecond float64        `json:"completedPerSecond"`
	Workers            uint64         `json:"initialWorkers"`
	MaxWorkers         uint64         `json:"maxWorkers"`
	RequestTimeout     time.Duration  `json:"requestTimeoutNs"`
	LatencyScope       string         `json:"latencyScope"`
}

type processLoadTransport struct {
	context context.Context
	base    *http.Transport
}

func (transport processLoadTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.base.RoundTrip(request.WithContext(transport.context))
}

// measureProcessLoad sends a fixed-rate Chat Completions workload and checks
// every completed response against the fixture's expected semantic envelope.
func measureProcessLoad(ctx context.Context, targetURL string, body []byte, stream bool, duration time.Duration, rate int) (processLoadReport, error) {
	var report processLoadReport
	if err := ctx.Err(); err != nil {
		return report, err
	}
	report.Workers, report.MaxWorkers, report.RequestTimeout = processLoadWorkers, processLoadMaxWorkers, processLoadTimeout
	report.LatencyScope = "request service latency excludes worker scheduling delay; bounded worker saturation may suppress offered load"
	parsedURL, err := url.ParseRequestURI(targetURL)
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return report, errors.New("process load target must be an absolute HTTP(S) URL")
	}
	if len(body) == 0 || len(body) > processLoadBodyLimit {
		return report, fmt.Errorf("process load request body must be between 1 and %d bytes", processLoadBodyLimit)
	}
	if duration <= 0 || duration > processLoadMaxRun {
		return report, fmt.Errorf("process load duration must be positive and at most %s", processLoadMaxRun)
	}
	if rate < 1 || rate > processLoadMaxRate {
		return report, fmt.Errorf("process load rate must be between 1 and %d requests per second", processLoadMaxRate)
	}

	requestBody, err := processLoadRequestWithStream(body, stream)
	if err != nil {
		return report, err
	}
	target := vegeta.Target{
		Method: http.MethodPost,
		URL:    targetURL,
		Body:   requestBody,
		Header: http.Header{
			"Authorization": []string{"Bearer " + processLoadBearerToken},
			"Content-Type":  []string{"application/json"},
			"Accept":        []string{"application/json"},
		},
	}
	if stream {
		target.Header.Set("Accept", "text/event-stream")
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	client := &http.Client{Transport: processLoadTransport{context: ctx, base: transport}}
	defer transport.CloseIdleConnections()
	attacker := vegeta.NewAttacker(
		vegeta.Client(client),
		vegeta.Workers(processLoadWorkers),
		vegeta.MaxWorkers(processLoadMaxWorkers),
		vegeta.Timeout(processLoadTimeout),
		vegeta.MaxBody(processLoadBodyLimit),
	)
	stopOnCancel := context.AfterFunc(ctx, func() { attacker.Stop() })
	defer stopOnCancel()
	started := time.Now()
	for result := range attacker.Attack(vegeta.NewStaticTargeter(target), vegeta.Rate{Freq: rate, Per: time.Second}, duration, "process-load") {
		report.Metrics.Add(result)
		if result.Error != "" || result.Code != http.StatusOK || len(result.Body) >= processLoadBodyLimit || !validProcessLoadResponse(result.Body, stream) {
			report.Invalid++
		}
	}
	report.Elapsed = time.Since(started)
	report.CompletedPerSecond = float64(report.Metrics.Requests) / report.Elapsed.Seconds()
	report.Metrics.Close()
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if report.Metrics.Requests == 0 {
		return report, errors.New("process load completed without any requests")
	}
	if report.Invalid != 0 {
		return report, fmt.Errorf("process load observed %d invalid response(s)", report.Invalid)
	}
	return report, nil
}

func processLoadRequestWithStream(body []byte, stream bool) ([]byte, error) {
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil || request == nil {
		return nil, errors.New("process load request body must be a JSON object")
	}
	encoded, err := json.Marshal(stream)
	if err != nil {
		return nil, fmt.Errorf("encode process load stream mode: %w", err)
	}
	request["stream"] = encoded
	bodyBytes, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode process load request: %w", err)
	}
	if len(bodyBytes) > processLoadBodyLimit {
		return nil, fmt.Errorf("process load request body must not exceed %d bytes", processLoadBodyLimit)
	}
	return bodyBytes, nil
}

func validProcessLoadResponse(body []byte, stream bool) bool {
	if stream {
		return validProcessLoadSSE(body)
	}
	var response struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &response); err != nil || len(response.Error) != 0 || len(response.Choices) != 1 {
		return false
	}
	choice := response.Choices[0]
	return choice.Message.Role == "assistant" && choice.Message.Content == "process-perf-ok" && choice.FinishReason == "stop"
}

func validProcessLoadSSE(body []byte) bool {
	// This is a strict validator of the fixture's one-data-field events, not a
	// general-purpose SSE implementation. Require complete event delimiters.
	body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	if !bytes.HasSuffix(body, []byte("\n\n")) {
		return false
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 1024), processLoadBodyLimit)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if index := bytes.Index(data, []byte("\n\n")); index >= 0 {
			return index + 2, data[:index], nil
		}
		if atEOF && len(data) > 0 {
			return 0, nil, errors.New("unterminated SSE event")
		}
		return 0, nil, nil
	})
	var content strings.Builder
	var sawStop, sawDone bool
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			return false
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if sawDone {
			return false
		}
		if data == "[DONE]" {
			if !sawStop {
				return false
			}
			sawDone = true
			continue
		}
		var event struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Delta struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil || len(event.Error) != 0 || len(event.Choices) != 1 {
			return false
		}
		choice := event.Choices[0]
		if sawStop {
			return false
		}
		if choice.Delta.Role != "" && choice.Delta.Role != "assistant" {
			return false
		}
		content.WriteString(choice.Delta.Content)
		if choice.FinishReason != nil {
			if *choice.FinishReason != "stop" || sawStop {
				return false
			}
			sawStop = true
		}
	}
	return scanner.Err() == nil && sawStop && sawDone && content.String() == "process-perf-ok"
}

func processLoadRequestBody(stream bool) []byte {
	body, err := json.Marshal(struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Stream bool `json:"stream"`
	}{
		Model: "process-load-fixture",
		Messages: []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}{{Role: "user", Content: "reply with the fixture text"}},
		Stream: stream,
	})
	if err != nil {
		panic(err)
	}
	return body
}

func processLoadChatJSON(content, finish string) string {
	return fmt.Sprintf(`{"id":"chatcmpl-process-load","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":%q}]}`, content, finish)
}

func processLoadChatSSE(content, finish string, doneCount int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "data: {\"id\":\"chatcmpl-process-load\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", content)
	fmt.Fprintf(&b, "data: {\"id\":\"chatcmpl-process-load\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\n", finish)
	for i := 0; i < doneCount; i++ {
		b.WriteString("data: [DONE]\n\n")
	}
	return b.String()
}

func TestMeasureProcessLoadCountsValidJSONAndSSE(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "json"
		responseBody := processLoadChatJSON("process-perf-ok", "stop")
		contentType := "application/json"
		if stream {
			name = "sse"
			responseBody = processLoadChatSSE("process-perf-ok", "stop", 1)
			contentType = "text/event-stream"
		}
		t.Run(name, func(t *testing.T) {
			var requests atomic.Uint64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
					t.Errorf("request = %s %s; want POST /v1/chat/completions", r.Method, r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer "+processLoadBearerToken {
					t.Errorf("Authorization=%q; want process-load bearer", got)
				}
				var request struct {
					Stream bool `json:"stream"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("decode request: %v", err)
				} else if request.Stream != stream {
					t.Errorf("request stream=%v; want %v", request.Stream, stream)
				}
				w.Header().Set("Content-Type", contentType)
				_, _ = io.WriteString(w, responseBody)
			}))
			defer server.Close()

			report, err := measureProcessLoad(t.Context(), server.URL+"/v1/chat/completions", processLoadRequestBody(stream), stream, 100*time.Millisecond, 10)
			if err != nil {
				t.Fatalf("measure valid %s process load: %v", name, err)
			}
			if report.Invalid != 0 {
				t.Fatalf("invalidBodies=%d; want 0", report.Invalid)
			}
			if report.Metrics.Requests == 0 || requests.Load() != report.Metrics.Requests {
				t.Fatalf("measured requests=%d, server requests=%d; want a nonzero matching count", report.Metrics.Requests, requests.Load())
			}
			if report.Metrics.Rate <= 0 || report.Metrics.Throughput <= 0 || report.Metrics.Latencies.P50 <= 0 {
				t.Fatalf("missing Vegeta rate/throughput/quantiles: %#v", report.Metrics)
			}
		})
	}
}

func TestMeasureProcessLoadRejectsInvalidResponses(t *testing.T) {
	for _, fixture := range []struct {
		name        string
		status      int
		stream      bool
		contentType string
		body        string
	}{
		{name: "bad JSON", contentType: "application/json", body: `{"choices":[`},
		{name: "HTTP 200 error envelope", contentType: "application/json", body: `{"error":{"message":"fixture failure"}}`},
		{name: "truncated SSE", stream: true, contentType: "text/event-stream", body: "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"},\"finish_reason\":null}]}\n\n"},
		{name: "SSE missing stop", stream: true, contentType: "text/event-stream", body: processLoadChatSSE("process-perf-ok", "", 1)},
		{name: "SSE missing DONE", stream: true, contentType: "text/event-stream", body: processLoadChatSSE("process-perf-ok", "stop", 0)},
		{name: "SSE missing separators", stream: true, contentType: "text/event-stream", body: strings.ReplaceAll(processLoadChatSSE("process-perf-ok", "stop", 1), "\n\n", "\n")},
		{name: "SSE unterminated DONE", stream: true, contentType: "text/event-stream", body: strings.TrimSuffix(processLoadChatSSE("process-perf-ok", "stop", 1), "\n\n")},
		{name: "SSE content after stop", stream: true, contentType: "text/event-stream", body: "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"process-perf-ok\"}}]}\n\ndata: [DONE]\n\n"},
		{name: "non-200", status: http.StatusBadGateway, contentType: "application/json", body: `{"error":{"message":"fixture failure"}}`},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var requests atomic.Uint64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", fixture.contentType)
				if fixture.status != 0 {
					w.WriteHeader(fixture.status)
				}
				_, _ = io.WriteString(w, fixture.body)
			}))
			defer server.Close()

			report, err := measureProcessLoad(t.Context(), server.URL+"/v1/chat/completions", processLoadRequestBody(fixture.stream), fixture.stream, 100*time.Millisecond, 10)
			if err == nil {
				t.Fatal("measure invalid response: expected an error")
			}
			if report.Invalid == 0 {
				t.Fatalf("invalidBodies=%d; want a positive count (error: %v)", report.Invalid, err)
			}
			if report.Metrics.Requests == 0 || requests.Load() != report.Metrics.Requests {
				t.Fatalf("measured requests=%d, server requests=%d; want a nonzero matching count", report.Metrics.Requests, requests.Load())
			}
		})
	}
}

func TestMeasureProcessLoadRejectsOutOfBoundsConfiguration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	body := processLoadRequestBody(false)
	for _, fixture := range []struct {
		name     string
		duration time.Duration
		rate     int
	}{
		{name: "zero duration", duration: 0, rate: 10},
		{name: "negative duration", duration: -time.Millisecond, rate: 10},
		{name: "duration over ten minutes", duration: 10*time.Minute + time.Nanosecond, rate: 10},
		{name: "zero rate", duration: 100 * time.Millisecond, rate: 0},
		{name: "negative rate", duration: 100 * time.Millisecond, rate: -1},
		{name: "rate over maximum", duration: 100 * time.Millisecond, rate: 10001},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			if _, err := measureProcessLoad(t.Context(), server.URL, body, false, fixture.duration, fixture.rate); err == nil {
				t.Fatal("out-of-bounds load configuration was accepted")
			}
		})
	}

	if _, err := measureProcessLoad(t.Context(), server.URL, make([]byte, processLoadBodyLimit+1), false, 100*time.Millisecond, 10); err == nil {
		t.Fatal("request body larger than 64 KiB was accepted")
	}
}

func TestMeasureProcessLoadCancellationStopsActiveRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() { close(release); server.Close() }()
	finished := make(chan error, 1)
	go func() {
		_, err := measureProcessLoad(ctx, server.URL, processLoadRequestBody(false), false, time.Second, 10)
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no active request")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation lost: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("load did not stop after cancellation")
	}
}
