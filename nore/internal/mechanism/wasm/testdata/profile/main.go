// Command profile is a test-only WASI workload used to observe guest memory
// growth. It is synthetic stress input, not a production workload.
package main

import (
	"encoding/json"
	"io"
	"os"
	"runtime"
	"time"
)

type request struct {
	Params map[string]any `json:"params"`
}

func main() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	var req request
	if err := json.Unmarshal(data, &req); err != nil {
		os.Exit(1)
	}

	allocationBytes := 16 << 20
	if requested, ok := req.Params["allocation_bytes"].(float64); ok && requested >= 1 && requested <= 64<<20 {
		allocationBytes = int(requested)
	}
	payload := make([]byte, allocationBytes)
	for offset := 0; offset < len(payload); offset += 4096 {
		payload[offset] = byte(offset / 4096)
	}

	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	// Keep the allocation live long enough for the host-side 1ms sampler.
	time.Sleep(75 * time.Millisecond)

	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"result": map[string]any{
			"allocation_bytes":    allocationBytes,
			"go_heap_alloc_bytes": stats.HeapAlloc,
			"go_heap_sys_bytes":   stats.HeapSys,
		},
	})
	runtime.KeepAlive(payload)
}
