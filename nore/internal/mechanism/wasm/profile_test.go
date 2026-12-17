package wasm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

type wasiResourceProfileReport struct {
	SchemaVersion int                  `json:"schema_version"`
	CollectedAt   string               `json:"collected_at_utc"`
	CommitSHA     string               `json:"commit_sha,omitempty"`
	RunID         string               `json:"workflow_run_id,omitempty"`
	Platform      wasiProfilePlatform  `json:"platform"`
	Scope         string               `json:"scope"`
	Cache         wasiProfileCache     `json:"compiled_module_cache"`
	Samples       []wasiResourceSample `json:"samples"`
	Caveats       []string             `json:"caveats"`
}

type wasiProfilePlatform struct {
	OS            string `json:"os"`
	Architecture  string `json:"architecture"`
	GoVersion     string `json:"go_version"`
	WazeroVersion string `json:"wazero_version"`
}

type wasiProfileCache struct {
	Entries              int    `json:"entries"`
	SourceModuleBytes    int64  `json:"source_module_bytes"`
	MemoryInterpretation string `json:"memory_interpretation"`
}

type wasiResourceSample struct {
	Name                          string `json:"name"`
	WorkloadClass                 string `json:"workload_class"`
	ConcurrentExecutions          int    `json:"concurrent_executions"`
	Outcome                       string `json:"outcome"`
	ModuleSHA256                  string `json:"module_sha256"`
	ModuleBytes                   int64  `json:"module_bytes"`
	RequestBytes                  int64  `json:"request_bytes"`
	StdoutBytes                   int64  `json:"stdout_bytes"`
	StderrBytes                   int64  `json:"stderr_bytes"`
	InitialLinearMemoryBytes      uint64 `json:"initial_linear_memory_bytes"`
	SampledPeakLinearMemoryBytes  uint64 `json:"sampled_peak_linear_memory_bytes"`
	MemorySampleIntervalNanos     int64  `json:"memory_sample_interval_ns"`
	CompileDurationNanos          int64  `json:"compile_duration_ns"`
	ExecutionDurationNanos        int64  `json:"execution_duration_ns"`
	CompileCacheHit               bool   `json:"compile_cache_hit"`
	GuestRequestedAllocationBytes uint64 `json:"guest_requested_allocation_bytes,omitempty"`
	GuestHeapAllocBytes           uint64 `json:"guest_heap_alloc_bytes,omitempty"`
	GuestHeapSysBytes             uint64 `json:"guest_heap_sys_bytes,omitempty"`
}

func TestEmitRuntimeResourceProfile(t *testing.T) {
	output := os.Getenv("NEURON_WASI_PROFILE_OUTPUT")
	if output == "" {
		t.Skip("set NEURON_WASI_PROFILE_OUTPUT to emit the CI workload profile")
	}

	rt, err := New()
	if err != nil {
		t.Fatal(err)
	}

	releaseDocument, err := os.ReadFile("../../../../examples/release_pipeline/fixtures/release.json")
	if err != nil {
		t.Fatalf("read checked-in release pipeline fixture: %v", err)
	}

	measure := func(name, workloadClass string, modulePath string, req *capabilityrt.Request, concurrency int, timeout time.Duration, expectedOutcome string) wasiResourceSample {
		t.Helper()
		inst, startErr := rt.Start(t.Context(), newSpec("profile:"+name, modulePath))
		if startErr != nil {
			t.Fatalf("start %s: %v", name, startErr)
		}
		defer inst.Close(t.Context())

		wasmInstance := inst.(*instance)
		if timeout > 0 {
			wasmInstance.SetTimeout(timeout)
		}
		response, metrics, executeErr := wasmInstance.executeWithProfile(t.Context(), req)

		outcome := "completed"
		if executeErr != nil {
			if expectedOutcome != "timed_out" || !containsProfileText(executeErr.Error(), "timed out") {
				t.Fatalf("execute %s: %v", name, executeErr)
			}
			outcome = "timed_out"
		} else if expectedOutcome != "" && expectedOutcome != "completed" {
			t.Fatalf("execute %s: expected outcome %q, got completed", name, expectedOutcome)
		}
		if outcome != expectedOutcome {
			t.Fatalf("execute %s: outcome = %q, want %q", name, outcome, expectedOutcome)
		}
		if expectedOutcome == "completed" && response == nil {
			t.Fatalf("execute %s: completed without a response", name)
		}

		digestBytes, readErr := os.ReadFile(modulePath)
		if readErr != nil {
			t.Fatalf("read module for %s digest: %v", name, readErr)
		}
		digest := sha256.Sum256(digestBytes)
		sample := wasiResourceSample{
			Name: name, WorkloadClass: workloadClass,
			ConcurrentExecutions: concurrency, Outcome: outcome,
			ModuleSHA256: hex.EncodeToString(digest[:]),
			ModuleBytes:  metrics.ModuleBytes, RequestBytes: metrics.RequestBytes,
			StdoutBytes: metrics.StdoutBytes, StderrBytes: metrics.StderrBytes,
			InitialLinearMemoryBytes:     metrics.InitialLinearMemoryBytes,
			SampledPeakLinearMemoryBytes: metrics.SampledPeakLinearMemoryBytes,
			MemorySampleIntervalNanos:    metrics.LinearMemorySampleIntervalNanos,
			CompileDurationNanos:         metrics.CompileDurationNanos,
			ExecutionDurationNanos:       metrics.ExecutionDurationNanos,
			CompileCacheHit:              metrics.CompileCacheHit,
		}
		if response != nil {
			if value, ok := response.Result["allocation_bytes"].(float64); ok && value > 0 {
				sample.GuestRequestedAllocationBytes = uint64(value)
			}
			if value, ok := response.Result["go_heap_alloc_bytes"].(float64); ok && value > 0 {
				sample.GuestHeapAllocBytes = uint64(value)
			}
			if value, ok := response.Result["go_heap_sys_bytes"].(float64); ok && value > 0 {
				sample.GuestHeapSysBytes = uint64(value)
			}
		}
		if sample.ModuleBytes <= 0 || sample.RequestBytes <= 0 || sample.InitialLinearMemoryBytes == 0 {
			t.Fatalf("profile %s is incomplete: %+v", name, sample)
		}
		if sample.SampledPeakLinearMemoryBytes < sample.InitialLinearMemoryBytes {
			t.Fatalf("profile %s sampled peak is below initial memory: %+v", name, sample)
		}
		return sample
	}

	samples := make([]wasiResourceSample, 0, 8)
	releaseRequest := &capabilityrt.Request{Params: map[string]any{"document": string(releaseDocument)}}
	samples = append(samples, measure(
		"release-pipeline-fixture", "checked_in_application_fixture",
		fixtures.echo, releaseRequest, 1, 0, "completed",
	))
	samples = append(samples, measure(
		"echo-small", "runtime_protocol_fixture",
		fixtures.echo, &capabilityrt.Request{Params: map[string]any{"value": "hello"}}, 1, 0, "completed",
	))

	// This payload is deliberately synthetic and is kept separate from the
	// checked-in application fixture so it cannot be mistaken for production data.
	samples = append(samples, measure(
		"echo-64k-stress", "synthetic_payload_stress",
		fixtures.echo, &capabilityrt.Request{Params: map[string]any{"value": repeatProfileText("x", 64<<10)}}, 1, 0, "completed",
	))

	// The profile fixture retains a 16 MiB guest allocation during a short sleep.
	// The host sampler therefore observes WASI linear-memory growth while the
	// guest is still executing. The guest HeapAlloc/HeapSys fields are separate
	// Go-runtime measurements and are not treated as WASI page counts.
	samples = append(samples, measure(
		"wasm-16m-memory-stress", "synthetic_guest_memory_stress",
		fixtures.profile, &capabilityrt.Request{Params: map[string]any{"allocation_bytes": float64(16 << 20)}}, 1, 5*time.Second, "completed",
	))
	lastMemory := samples[len(samples)-1]
	if lastMemory.GuestRequestedAllocationBytes != 16<<20 {
		t.Fatalf("memory stress fixture allocation = %d, want %d", lastMemory.GuestRequestedAllocationBytes, 16<<20)
	}
	if lastMemory.SampledPeakLinearMemoryBytes <= lastMemory.InitialLinearMemoryBytes {
		t.Fatalf("memory stress fixture did not show sampled linear-memory growth: %+v", lastMemory)
	}

	// Four independent instances share the warm compiled-module cache while
	// executing the same real checked-in release example concurrently.
	const parallelism = 4
	instances := make([]*instance, parallelism)
	for index := range instances {
		started, startErr := rt.Start(t.Context(), newSpec("profile:concurrent", fixtures.echo))
		if startErr != nil {
			t.Fatalf("start concurrent instance %d: %v", index, startErr)
		}
		instances[index] = started.(*instance)
		defer instances[index].Close(t.Context())
	}
	type result struct {
		index  int
		sample wasiResourceSample
	}
	results := make(chan result, parallelism)
	var wait sync.WaitGroup
	for index, inst := range instances {
		wait.Add(1)
		go func(index int, inst *instance) {
			defer wait.Done()
			response, metrics, executeErr := inst.executeWithProfile(t.Context(), releaseRequest)
			if executeErr != nil {
				results <- result{index: index, sample: wasiResourceSample{Name: "error:" + executeErr.Error()}}
				return
			}
			if response == nil {
				results <- result{index: index, sample: wasiResourceSample{Name: "error:nil response"}}
				return
			}
			samplesForModule, readErr := os.ReadFile(fixtures.echo)
			if readErr != nil {
				results <- result{index: index, sample: wasiResourceSample{Name: "error:" + readErr.Error()}}
				return
			}
			digest := sha256.Sum256(samplesForModule)
			results <- result{index: index, sample: wasiResourceSample{
				Name: "release-fixture-concurrent", WorkloadClass: "checked_in_application_fixture",
				ConcurrentExecutions: parallelism, Outcome: "completed",
				ModuleSHA256: hex.EncodeToString(digest[:]),
				ModuleBytes:  metrics.ModuleBytes, RequestBytes: metrics.RequestBytes,
				StdoutBytes: metrics.StdoutBytes, StderrBytes: metrics.StderrBytes,
				InitialLinearMemoryBytes:     metrics.InitialLinearMemoryBytes,
				SampledPeakLinearMemoryBytes: metrics.SampledPeakLinearMemoryBytes,
				MemorySampleIntervalNanos:    metrics.LinearMemorySampleIntervalNanos,
				CompileDurationNanos:         metrics.CompileDurationNanos,
				ExecutionDurationNanos:       metrics.ExecutionDurationNanos,
				CompileCacheHit:              metrics.CompileCacheHit,
			}}
		}(index, inst)
	}
	wait.Wait()
	close(results)
	concurrentSamples := make([]wasiResourceSample, parallelism)
	for result := range results {
		if len(result.sample.Name) > 6 && result.sample.Name[:6] == "error:" {
			t.Fatalf("concurrent profile %d: %s", result.index, result.sample.Name)
		}
		sample := result.sample
		if !sample.CompileCacheHit {
			t.Fatalf("concurrent profile %d did not reuse the warmed compiled-module cache: %+v", result.index, sample)
		}
		if sample.ModuleBytes <= 0 || sample.RequestBytes <= 0 || sample.StdoutBytes <= 0 ||
			sample.InitialLinearMemoryBytes == 0 || sample.SampledPeakLinearMemoryBytes < sample.InitialLinearMemoryBytes ||
			sample.MemorySampleIntervalNanos <= 0 {
			t.Fatalf("concurrent profile %d has incomplete measurements: %+v", result.index, sample)
		}
		concurrentSamples[result.index] = sample
	}
	samples = append(samples, concurrentSamples...)

	// This fixture is intentionally CPU-bound. It validates that the profile
	// path records a host-enforced timeout rather than presenting the case as a
	// successful workload.
	samples = append(samples, measure(
		"spin-100ms-timeout", "synthetic_cpu_timeout_stress",
		fixtures.spin, &capabilityrt.Request{Params: map[string]any{"value": "profile"}}, 1, 100*time.Millisecond, "timed_out",
	))

	cacheEntries, cacheSourceBytes := profileCacheSnapshot(rt.shared)
	report := wasiResourceProfileReport{
		SchemaVersion: 1,
		CollectedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		CommitSHA:     os.Getenv("GITHUB_SHA"),
		RunID:         os.Getenv("GITHUB_RUN_ID"),
		Platform: wasiProfilePlatform{
			OS: runtime.GOOS, Architecture: runtime.GOARCH,
			GoVersion: runtime.Version(), WazeroVersion: currentWazeroVersion(t),
		},
		Scope: "CI-hosted, checked-in WASI fixtures; not production workload or host-capacity data",
		Cache: wasiProfileCache{
			Entries: cacheEntries, SourceModuleBytes: cacheSourceBytes,
			MemoryInterpretation: "sum of source WASM file sizes; not compiled-code or host-memory footprint",
		},
		Samples: samples,
		Caveats: []string{
			"Checked-in release-pipeline fixture measurements describe this example input, not a production request distribution.",
			"Payload and CPU/memory stress cases are synthetic test fixtures, not user workload observations.",
			"Sampled peak linear memory is a 1ms polling lower bound; short-lived growth between samples can be missed.",
			"Guest Go heap metrics are reported separately from WASI linear-memory bytes.",
			"Compile timings and CI runner measurements are platform- and machine-specific; this report does not define V1 limits.",
			"Compiled cache source bytes are not compiled code memory or process RSS.",
			"Native process, gRPC, production traffic, WASI cache eviction and supported-host concurrency/disk/memory remain unmeasured.",
		},
	}

	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
		t.Fatal(err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(output), ".wasi-profile-*.tmp")
	if err != nil {
		t.Fatal(err)
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if _, err := temporary.Write(encoded); err != nil {
		_ = temporary.Close()
		t.Fatal(err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		t.Fatal(err)
	}
	if err := temporary.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temporaryName, output); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d WASI runtime profile samples to %s", len(samples), output)
}

func profileCacheSnapshot(rt *wasmRuntime) (int, int64) {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	var sourceBytes int64
	for path := range rt.compiled {
		if info, err := os.Stat(path); err == nil {
			sourceBytes += info.Size()
		}
	}
	return len(rt.compiled), sourceBytes
}

func repeatProfileText(value string, count int) string {
	result := make([]byte, count)
	for index := range result {
		result[index] = value[0]
	}
	return string(result)
}

func containsProfileText(value, fragment string) bool {
	if len(fragment) == 0 {
		return true
	}
	for index := 0; index+len(fragment) <= len(value); index++ {
		if value[index:index+len(fragment)] == fragment {
			return true
		}
	}
	return false
}

func TestRecordPeakMemoryConcurrent(t *testing.T) {
	var peak atomic.Uint64
	const workers = 32
	const observations = 128
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func(worker int) {
			defer wait.Done()
			for sample := 0; sample < observations; sample++ {
				recordPeakMemory(&peak, uint64(worker*observations+sample+1))
			}
		}(worker)
	}
	wait.Wait()
	want := uint64(workers * observations)
	if got := peak.Load(); got != want {
		t.Fatalf("sampled peak = %d, want %d", got, want)
	}
}

func currentWazeroVersion(t *testing.T) string {
	t.Helper()
	output, err := exec.Command(
		"go", "list", "-m", "-f={{.Version}}", "github.com/tetratelabs/wazero",
	).Output()
	if err != nil {
		t.Fatalf("resolve Wazero version from the active Go module graph: %v", err)
	}
	version := strings.TrimSpace(string(output))
	if version == "" {
		t.Fatal("active Go module graph returned an empty Wazero version")
	}
	return version
}
