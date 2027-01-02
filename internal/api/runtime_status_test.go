package api

import (
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/control"
)

func TestReadRuntimeStatusSnapshot(t *testing.T) {
	status := readRuntimeStatus()
	if status.Goroutines == 0 {
		t.Fatal("goroutines should be nonzero")
	}
	if status.GOMAXPROCS == 0 {
		t.Fatal("GOMAXPROCS should be nonzero")
	}
	next := readRuntimeStatus()
	if next.TotalAllocatedBytes < status.TotalAllocatedBytes {
		t.Fatalf("cumulative allocated bytes decreased: %d -> %d", status.TotalAllocatedBytes, next.TotalAllocatedBytes)
	}
	if next.TotalFreedBytes < status.TotalFreedBytes {
		t.Fatalf("cumulative freed bytes decreased: %d -> %d", status.TotalFreedBytes, next.TotalFreedBytes)
	}
}

func TestRuntimeStatusJSONContract(t *testing.T) {
	raw, err := json.Marshal(control.RuntimeStatus{})
	if err != nil {
		t.Fatalf("marshal runtime status: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal runtime status: %v", err)
	}
	want := []string{
		"goroutines",
		"gomaxprocs",
		"heapObjectsBytes",
		"totalAllocatedBytes",
		"totalFreedBytes",
		"memoryTotalBytes",
		"heapReleasedBytes",
	}
	if len(fields) != len(want) {
		t.Fatalf("JSON has %d fields, want %d: %v", len(fields), len(want), fields)
	}
	for key, value := range fields {
		found := false
		for _, expected := range want {
			if key == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("unexpected JSON field %q", key)
		}
		var number uint64
		if err := json.Unmarshal(value, &number); err != nil {
			t.Errorf("field %q is not a uint64 JSON number: %s (%v)", key, value, err)
		}
	}
	for _, key := range want {
		if _, ok := fields[key]; !ok {
			t.Errorf("missing JSON field %q", key)
		}
	}
}
