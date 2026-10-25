//go:build linux

package externalprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProcessPerformanceRejectsBadDaemon(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := startProcessPerformanceDaemon(ctx, filepath.Join(t.TempDir(), "missing-daemon"), t.TempDir()); err == nil {
		t.Fatal("missing daemon executable was accepted")
	}
}

func TestProcessPerformanceRejectsEarlyExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := startProcessPerformanceDaemon(ctx, "/bin/false", t.TempDir()); err == nil {
		t.Fatal("early process exit was accepted as readiness")
	}
	if ctx.Err() != nil {
		t.Fatal("early exit waited for the readiness deadline")
	}
}

func TestProcessPerformanceRejectsCanceledStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := startProcessPerformanceDaemon(ctx, "/bin/false", t.TempDir()); err != context.Canceled {
		t.Fatalf("canceled startup: %v", err)
	}
}

func TestProcessPerformanceRejectsPrematureHeldStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	entered, closed := make(chan struct{}), make(chan struct{})
	close(entered)
	close(closed)
	called := false
	if _, err := measureHeldProcessControl(t.Context(), server.URL, entered, closed, func() {}, func(context.Context) error { called = true; return nil }); err == nil {
		t.Fatal("premature upstream completion accepted")
	}
	if called {
		t.Fatal("control was measured without a live held stream")
	}
}

func TestInstalledDaemonProcessPerformance(t *testing.T) {
	binary := os.Getenv("GOBROOM_TEST_DAEMON")
	if binary == "" {
		t.Skip("opt-in gate requires absolute GOBROOM_TEST_DAEMON")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("GOBROOM_TEST_DAEMON must be absolute")
	}
	report, err := runProcessPerformance(t, binary)
	if err != nil {
		t.Fatal(err)
	}
	if report.PID == os.Getpid() || report.PID <= 0 || report.Idle.RSSBytes == 0 || report.LoadedPeak.RSSBytes == 0 || report.After.RSSBytes == 0 || report.ControlLatency <= 0 {
		t.Fatalf("missing isolated process measurements: %+v", report)
	}
	if len(report.Loads) != 4 {
		t.Fatalf("expected direct/proxy JSON/SSE measurements, got %d", len(report.Loads))
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("PROCESS_PERFORMANCE %s", data)
}
