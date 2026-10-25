//go:build linux

package externalprovider

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestPerformanceProcessHelper(t *testing.T) {
	if os.Getenv("GOBROOM_PERF_CHILD_HELPER") != "1" {
		return
	}
	signal.Ignore(syscall.SIGTERM)
	fmt.Println("live")
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	<-timer.C
}

func performanceUnreadyChild(t *testing.T) *performanceProcess {
	t.Helper()
	logfile, err := os.Create(filepath.Join(t.TempDir(), "helper.log"))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestPerformanceProcessHelper$")
	command.Env = append(os.Environ(), "GOBROOM_PERF_CHILD_HELPER=1")
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = logfile
	p := &performanceProcess{command: command, log: logfile, done: make(chan error, 1), gracePeriod: 20 * time.Millisecond, reapPeriod: 2 * time.Second}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.done <- command.Wait() }()
	t.Cleanup(func() { _ = p.stop() })
	ready := make(chan bool, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); ready <- line == "live\n" }()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("helper did not report liveness")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper startup exceeded budget")
	}
	return p
}

func TestProcessPerformanceReadinessTimeoutKillsAndReaps(t *testing.T) {
	p := performanceUnreadyChild(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := p.awaitReady(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("non-ready process: %v", err)
	}
	if err := p.command.Process.Signal(syscall.Signal(0)); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("timed out process not reaped: %v", err)
	}
}

func TestProcessPerformanceForcedKillReaps(t *testing.T) {
	p := performanceUnreadyChild(t)
	if err := p.stop(); !errors.Is(err, errPerformanceForcedKill) {
		t.Fatalf("forced termination not reported: %v", err)
	}
	if err := p.command.Process.Signal(syscall.Signal(0)); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("killed process not reaped: %v", err)
	}
}
