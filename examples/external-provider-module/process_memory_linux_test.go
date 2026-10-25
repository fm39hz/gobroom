//go:build linux

package externalprovider

import (
	"os"
	"testing"

	"github.com/prometheus/procfs"
)

type processMemorySample struct {
	RSSBytes   uint64  `json:"rssBytes"`
	CPUSeconds float64 `json:"cpuSeconds"`
}

func processMemory(pid int) (processMemorySample, error) {
	process, err := procfs.NewProc(pid)
	if err != nil {
		return processMemorySample{}, err
	}
	stat, err := process.Stat()
	if err != nil {
		return processMemorySample{}, err
	}
	return processMemorySample{
		RSSBytes:   uint64(stat.ResidentMemory()),
		CPUSeconds: stat.CPUTime(),
	}, nil
}

func TestProcessMemoryReportsCurrentProcess(t *testing.T) {
	sample, err := processMemory(os.Getpid())
	if err != nil {
		t.Fatalf("processMemory(current pid): %v", err)
	}
	if sample.RSSBytes == 0 {
		t.Fatalf("RSSBytes = 0, want positive resident memory")
	}
	if sample.CPUSeconds < 0 {
		t.Fatalf("CPUSeconds = %v, want nonnegative CPU time", sample.CPUSeconds)
	}
}

func TestProcessMemoryRejectsInvalidPID(t *testing.T) {
	if _, err := processMemory(-1); err == nil {
		t.Fatal("processMemory(-1) returned no error")
	}
}
