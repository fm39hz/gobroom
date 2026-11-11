//go:build linux

package externalprovider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/daemon"
)

type performanceProcess struct {
	command                 *exec.Cmd
	done                    chan error
	log                     *os.File
	ipc, url                string
	stopOnce                sync.Once
	stopError               error
	gracePeriod, reapPeriod time.Duration
}

var errPerformanceForcedKill = errors.New("daemon exceeded graceful exit budget")

// Logs are a fixture-only startup observation, not a new management protocol.
var performanceReadyAddress = regexp.MustCompile(`gobroomd ready: .* addr=([^ ]+) control_addr=`)

func startProcessPerformanceDaemon(ctx context.Context, binary, root string) (*performanceProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(binary) {
		return nil, errors.New("daemon path must be absolute")
	}
	for _, sub := range []string{"manifests", "artifacts", "config", "cache", "run"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
			return nil, err
		}
	}
	logfile, err := os.Create(filepath.Join(root, "daemon.log"))
	if err != nil {
		return nil, err
	}
	p := &performanceProcess{log: logfile, ipc: filepath.Join(root, "daemon.sock"), done: make(chan error, 1)}
	p.command = exec.Command(binary, "-db", filepath.Join(root, "state.db"), "-ipc", p.ipc,
		"-runtime-spool", filepath.Join(root, "spool.json"), "-provider-manifests", filepath.Join(root, "manifests"),
		"-artifact-store", filepath.Join(root, "artifacts"), "-addr", "127.0.0.1:0", "-http-token", "process-perf-key")
	p.command.Env = append(os.Environ(), "XDG_CONFIG_HOME="+filepath.Join(root, "config"), "XDG_CACHE_HOME="+filepath.Join(root, "cache"), "XDG_RUNTIME_DIR="+filepath.Join(root, "run"))
	p.command.Stdout, p.command.Stderr = logfile, logfile
	if err := p.command.Start(); err != nil {
		_ = logfile.Close()
		return nil, err
	}
	go func() { p.done <- p.command.Wait() }()
	return p.awaitReady(ctx)
}

func (p *performanceProcess) awaitReady(ctx context.Context) (*performanceProcess, error) {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-p.done:
			_ = p.log.Close()
			return nil, fmt.Errorf("daemon exited before readiness: %v", err)
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), p.stop())
		case <-ticker.C:
			buffer := make([]byte, 16<<10)
			n, _ := p.log.ReadAt(buffer, 0)
			match := performanceReadyAddress.FindSubmatch(buffer[:n])
			if len(match) != 2 {
				continue
			}
			host, port, err := net.SplitHostPort(string(match[1]))
			if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() || port == "0" {
				_ = p.stop()
				return nil, errors.New("invalid process readiness address")
			}
			p.url = "http://" + string(match[1]) + "/v1/chat/completions"
			if _, err := p.rpc(ctx, "status", nil); err != nil {
				_ = p.stop()
				return nil, err
			}
			return p, nil
		}
	}
}

func (p *performanceProcess) stop() error {
	p.stopOnce.Do(func() {
		_ = p.command.Process.Signal(syscall.SIGTERM)
		grace, reap := p.gracePeriod, p.reapPeriod
		if grace <= 0 {
			grace = 10 * time.Second
		}
		if reap <= 0 {
			reap = 5 * time.Second
		}
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case p.stopError = <-p.done:
		case <-timer.C:
			killErr := p.command.Process.Kill()
			reapTimer := time.NewTimer(reap)
			defer reapTimer.Stop()
			select {
			case waitErr := <-p.done:
				p.stopError = errors.Join(errPerformanceForcedKill, killErr, waitErr)
			case <-reapTimer.C:
				p.stopError = errors.Join(errPerformanceForcedKill, killErr, errors.New("process reap exceeded its separate budget"))
			}
		}
		_ = p.log.Close()
	})
	return p.stopError
}

func (p *performanceProcess) rpc(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	response, err := daemon.CallIPC(ctx, p.ipc, daemon.IPCRequest{Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	if !response.OK {
		return nil, fmt.Errorf("temporary process IPC %s failed: %v", method, response.Error)
	}
	return json.Marshal(response.Result)
}

type processPerformanceReport struct {
	PID                    int                          `json:"pid"`
	Binary                 string                       `json:"binary"`
	BinarySHA256           string                       `json:"binarySHA256"`
	GoVersion              string                       `json:"generatorGoVersion"`
	GeneratorCPUs          int                          `json:"generatorCPUs"`
	RequestedRate          int                          `json:"requestedRate"`
	Duration               time.Duration                `json:"caseDurationNs"`
	Idle                   processMemorySample          `json:"idle"`
	LoadedPeak             processMemorySample          `json:"loadedPeak"`
	After                  processMemorySample          `json:"after"`
	IdleCPUSeconds         float64                      `json:"idleCPUSeconds"`
	ControlLatency         time.Duration                `json:"heldStreamIPCStatusNs"`
	Loads                  map[string]processLoadReport `json:"loads"`
	Logging                string                       `json:"logging"`
	Sampling               string                       `json:"sampling"`
	RuntimeIdle            processRuntimeSample         `json:"runtimeIdle"`
	RuntimeHeldStream      processRuntimeSample         `json:"runtimeHeldStream"`
	RuntimeAfter           processRuntimeSample         `json:"runtimeAfter"`
	IntervalAllocatedBytes uint64                       `json:"intervalAllocatedBytes"`
}

// These are daemon-reported Go counters, separate from the generator and
// from the OS RSS samples. Cumulative allocation includes control requests.
type processRuntimeSample struct {
	Goroutines          uint64 `json:"goroutines"`
	GOMAXPROCS          uint64 `json:"gomaxprocs"`
	HeapObjectsBytes    uint64 `json:"heapObjectsBytes"`
	TotalAllocatedBytes uint64 `json:"totalAllocatedBytes"`
	TotalFreedBytes     uint64 `json:"totalFreedBytes"`
	MemoryTotalBytes    uint64 `json:"memoryTotalBytes"`
	HeapReleasedBytes   uint64 `json:"heapReleasedBytes"`
}

func (p *performanceProcess) runtimeSnapshot(ctx context.Context) (processRuntimeSample, error) {
	data, err := p.rpc(ctx, "status", nil)
	if err != nil {
		return processRuntimeSample{}, err
	}
	var status struct {
		Runtime *processRuntimeSample `json:"runtime"`
	}
	if err := json.Unmarshal(data, &status); err != nil {
		return processRuntimeSample{}, err
	}
	if status.Runtime == nil || status.Runtime.Goroutines == 0 || status.Runtime.GOMAXPROCS == 0 || status.Runtime.MemoryTotalBytes == 0 {
		return processRuntimeSample{}, errors.New("daemon status lacks valid Go runtime counters")
	}
	return *status.Runtime, nil
}

func measureHeldProcessControl(parent context.Context, target string, entered, upstreamClosed <-chan struct{}, release func(), control func(context.Context) error) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewBufferString(`{"model":"process-load-fixture","messages":[{"role":"user","content":"hold"}],"stream":true}`))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer process-perf-key")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	completed := make(chan error, 1)
	go func() {
		response, e := client.Do(request)
		if e == nil {
			var body []byte
			body, e = io.ReadAll(io.LimitReader(response.Body, processLoadBodyLimit+1))
			_ = response.Body.Close()
			if e == nil && (response.StatusCode != 200 || len(body) > processLoadBodyLimit || !validProcessLoadResponse(body, true)) {
				e = errors.New("held stream was not a complete valid SSE response")
			}
		}
		completed <- e
	}()
	select {
	case <-entered:
	case e := <-completed:
		return 0, fmt.Errorf("stream ended before hold: %v", e)
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	stillHeld := func() error {
		select {
		case <-upstreamClosed:
			return errors.New("upstream ended before release")
		default:
		}
		select {
		case e := <-completed:
			return fmt.Errorf("downstream ended before release: %v", e)
		default:
			return nil
		}
	}
	if err := stillHeld(); err != nil {
		return 0, err
	}
	started := time.Now()
	err = control(ctx)
	elapsed := time.Since(started)
	if err != nil {
		return elapsed, err
	}
	if err := stillHeld(); err != nil {
		return elapsed, err
	}
	release()
	select {
	case err := <-completed:
		return elapsed, err
	case <-ctx.Done():
		return elapsed, ctx.Err()
	}
}

func runProcessPerformance(t *testing.T, binary string) (report processPerformanceReport, resultErr error) {
	duration, rate := 10*time.Second, 100
	if raw := os.Getenv("GOBROOM_PERF_DURATION"); raw != "" {
		var err error
		duration, err = time.ParseDuration(raw)
		if err != nil {
			return report, err
		}
	}
	if raw := os.Getenv("GOBROOM_PERF_RATE"); raw != "" {
		var err error
		rate, err = strconv.Atoi(raw)
		if err != nil {
			return report, err
		}
	}
	if duration < 100*time.Millisecond || duration > 10*time.Minute || rate < 1 || rate > 10000 {
		return report, errors.New("invalid bounded performance workload")
	}
	root, err := os.MkdirTemp("", "gbperf-")
	if err != nil {
		return report, err
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	var holdOnce, releaseOnce sync.Once
	entered, release, upstreamClosed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer releaseOnce.Do(func() { close(release) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" {
			http.Error(w, "unexpected target", 400)
			return
		}
		var request struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&request); err != nil {
			http.Error(w, "invalid fixture request", 400)
			return
		}
		if request.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			if len(request.Messages) > 0 && request.Messages[len(request.Messages)-1].Content == "hold" {
				defer close(upstreamClosed)
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"process-perf-ok\"}}]}\n\n")
				w.(http.Flusher).Flush()
				holdOnce.Do(func() { close(entered) })
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			} else {
				_, _ = io.WriteString(w, processLoadChatSSE("process-perf-ok", "stop", 1))
			}
			w.(http.Flusher).Flush()
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, processLoadChatJSON("process-perf-ok", "stop"))
		}
	}))
	defer upstream.Close()
	startCtx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	p, err := startProcessPerformanceDaemon(startCtx, binary, root)
	cancel()
	if err != nil {
		return report, err
	}
	defer func() { resultErr = errors.Join(resultErr, p.stop()) }()
	ctx := t.Context()
	var node, connection struct{ ID string }
	for _, step := range []struct {
		method string
		params map[string]any
		target any
	}{
		{"providers.create", map[string]any{"name": "Process fake", "prefix": "proc", "baseUrl": upstream.URL + "/v1", "protocol": "openai_chat", "definitionID": "openai-compatible-chat"}, &node},
	} {
		data, e := p.rpc(ctx, step.method, step.params)
		if e != nil {
			return report, e
		}
		if e = json.Unmarshal(data, step.target); e != nil {
			return report, e
		}
	}
	data, err := p.rpc(ctx, "connections.create", map[string]any{"providerNodeID": node.ID, "name": "Process fake", "credentialType": "api_key", "secret": "process-upstream-key"})
	if err != nil {
		return report, err
	}
	if err = json.Unmarshal(data, &connection); err != nil {
		return report, err
	}
	for _, step := range []struct {
		method string
		params map[string]any
	}{
		{"custom_models.upsert", map[string]any{"id": "process-route", "providerNodeID": node.ID, "kind": "custom", "externalID": "local-chat", "displayName": "Process fake", "connectionIds": []string{connection.ID}}},
		{"physical_models.upsert", map[string]any{"name": "process-physical", "identity": map[string]any{"canonicalName": "local-chat"}, "sources": []map[string]any{{"routeId": "process-route", "fidelity": "exact"}}, "enabled": true}},
		{"combo_models.upsert", map[string]any{"name": "process-load-fixture", "members": []map[string]any{{"kind": "physical", "id": "process-physical"}}, "discoverable": true, "enabled": true}},
	} {
		if _, err = p.rpc(ctx, step.method, step.params); err != nil {
			return report, err
		}
	}
	report = processPerformanceReport{PID: p.command.Process.Pid, Binary: binary, GoVersion: runtime.Version(), GeneratorCPUs: runtime.GOMAXPROCS(0), RequestedRate: rate, Duration: duration, Loads: make(map[string]processLoadReport), Logging: "daemon default logging retained to temporary file; no TUI"}
	report.Sampling = "RSS sampled every 100ms; loadedPeak RSS is maximum across phases, CPUSeconds is cumulative at the last sample, not the same instant; idle CPU delta spans a one-second window"
	binaryFile, err := os.Open(binary)
	if err != nil {
		return report, err
	}
	digest := sha256.New()
	_, err = io.Copy(digest, binaryFile)
	closeErr := binaryFile.Close()
	if err != nil || closeErr != nil {
		return report, errors.Join(err, closeErr)
	}
	report.BinarySHA256 = hex.EncodeToString(digest.Sum(nil))
	before, err := processMemory(report.PID)
	if err != nil {
		return report, err
	}
	select {
	case <-time.After(time.Second):
	case <-ctx.Done():
		return report, ctx.Err()
	}
	report.Idle, err = processMemory(report.PID)
	if err != nil {
		return report, err
	}
	report.IdleCPUSeconds = report.Idle.CPUSeconds - before.CPUSeconds
	report.RuntimeIdle, err = p.runtimeSnapshot(ctx)
	if err != nil {
		return report, err
	}
	// Keep upstream work open while measuring an independent control request.
	report.ControlLatency, err = measureHeldProcessControl(ctx, p.url, entered, upstreamClosed, func() { releaseOnce.Do(func() { close(release) }) }, func(ctx context.Context) error {
		var e error
		report.RuntimeHeldStream, e = p.runtimeSnapshot(ctx)
		return e
	})
	if err != nil {
		return report, err
	}
	for _, load := range []struct {
		name, url string
		stream    bool
	}{{"json-direct", upstream.URL + "/v1/chat/completions", false}, {"json-proxy", p.url, false}, {"sse-direct", upstream.URL + "/v1/chat/completions", true}, {"sse-proxy", p.url, true}} {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		finished := make(chan struct{})
		samples := make(chan struct {
			sample processMemorySample
			err    error
		}, 1)
		go func() {
			peak := report.Idle
			var sampleErr error
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					sample, e := processMemory(report.PID)
					if e != nil {
						sampleErr = e
					} else {
						peak.RSSBytes = max(peak.RSSBytes, sample.RSSBytes)
						peak.CPUSeconds = sample.CPUSeconds
					}
				case <-finished:
					samples <- struct {
						sample processMemorySample
						err    error
					}{peak, sampleErr}
					return
				}
			}
		}()
		measured, e := measureProcessLoad(ctx, load.url, processLoadRequestBody(load.stream), load.stream, duration, rate)
		close(finished)
		sample := <-samples
		report.LoadedPeak.RSSBytes = max(report.LoadedPeak.RSSBytes, sample.sample.RSSBytes)
		report.LoadedPeak.CPUSeconds = sample.sample.CPUSeconds
		report.Loads[load.name] = measured
		if e != nil || sample.err != nil {
			return report, errors.Join(e, sample.err)
		}
	}
	report.After, err = processMemory(report.PID)
	if err != nil {
		return report, err
	}
	report.RuntimeAfter, err = p.runtimeSnapshot(ctx)
	if err != nil {
		return report, err
	}
	if report.RuntimeAfter.TotalAllocatedBytes < report.RuntimeIdle.TotalAllocatedBytes {
		return report, errors.New("daemon cumulative allocations decreased within one process")
	}
	report.IntervalAllocatedBytes = report.RuntimeAfter.TotalAllocatedBytes - report.RuntimeIdle.TotalAllocatedBytes
	data, err = p.rpc(ctx, "status", nil)
	if err != nil {
		return report, err
	}
	var status struct {
		Status  string                                            `json:"status"`
		Control uint64                                            `json:"controlSnapshotVersion"`
		Serving uint64                                            `json:"servingSnapshotVersion"`
		Usage   struct{ Failed, Abandoned, QueueDropped uint64 }  `json:"usagePersistence"`
		Session struct{ Failed, SaveErrors, QueueDropped uint64 } `json:"sessionPersistence"`
	}
	if err = json.Unmarshal(data, &status); err != nil {
		return report, err
	}
	if status.Status != "ok" || status.Control == 0 || status.Control != status.Serving || status.Usage.Failed+status.Usage.Abandoned+status.Usage.QueueDropped+status.Session.Failed+status.Session.SaveErrors+status.Session.QueueDropped != 0 {
		return report, errors.New("temporary daemon degraded during load")
	}
	return report, nil
}
