package api

import "runtime/metrics"

type runtimeStatus struct {
	Goroutines          uint64 `json:"goroutines"`
	GOMAXPROCS          uint64 `json:"gomaxprocs"`
	HeapObjectsBytes    uint64 `json:"heapObjectsBytes"`
	TotalAllocatedBytes uint64 `json:"totalAllocatedBytes"`
	TotalFreedBytes     uint64 `json:"totalFreedBytes"`
	MemoryTotalBytes    uint64 `json:"memoryTotalBytes"`
	HeapReleasedBytes   uint64 `json:"heapReleasedBytes"`
}

// readRuntimeStatus samples the current daemon process only when status is
// requested. The named uint64 metrics are part of the supported Go runtime;
// there is no background collector or forced garbage collection.
func readRuntimeStatus() runtimeStatus {
	const (
		goroutines = iota
		gomaxprocs
		heapObjects
		totalAllocated
		totalFreed
		memoryTotal
		heapReleased
	)
	samples := []metrics.Sample{
		{Name: "/sched/goroutines:goroutines"},
		{Name: "/sched/gomaxprocs:threads"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/allocs:bytes"},
		{Name: "/gc/heap/frees:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
	}
	metrics.Read(samples)
	for _, sample := range samples {
		if sample.Value.Kind() != metrics.KindUint64 {
			panic("runtime metric " + sample.Name + " is not uint64")
		}
	}
	return runtimeStatus{
		Goroutines:          samples[goroutines].Value.Uint64(),
		GOMAXPROCS:          samples[gomaxprocs].Value.Uint64(),
		HeapObjectsBytes:    samples[heapObjects].Value.Uint64(),
		TotalAllocatedBytes: samples[totalAllocated].Value.Uint64(),
		TotalFreedBytes:     samples[totalFreed].Value.Uint64(),
		MemoryTotalBytes:    samples[memoryTotal].Value.Uint64(),
		HeapReleasedBytes:   samples[heapReleased].Value.Uint64(),
	}
}
