package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fm39hz/gobroom/internal/store"
)

func TestStatusPublishesOnDemandRuntimeSnapshot(t *testing.T) {
	state, err := store.Open(t.TempDir() + "/runtime-status.db")
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	server := NewServer(state)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	var body struct {
		Status  string `json:"status"`
		Runtime *struct {
			Goroutines          uint64 `json:"goroutines"`
			GOMAXPROCS          uint64 `json:"gomaxprocs"`
			HeapObjectsBytes    uint64 `json:"heapObjectsBytes"`
			TotalAllocatedBytes uint64 `json:"totalAllocatedBytes"`
			TotalFreedBytes     uint64 `json:"totalFreedBytes"`
			MemoryTotalBytes    uint64 `json:"memoryTotalBytes"`
			HeapReleasedBytes   uint64 `json:"heapReleasedBytes"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || body.Status != "ok" || body.Runtime == nil {
		t.Fatalf("runtime snapshot missing from healthy status: %s", response.Body.Bytes())
	}
	stats := body.Runtime
	if stats.Goroutines == 0 || stats.GOMAXPROCS == 0 || stats.TotalAllocatedBytes == 0 || stats.MemoryTotalBytes == 0 {
		t.Fatalf("invalid runtime snapshot: %+v", stats)
	}
}
