# Neuron V1 WASI runtime profile

The CI profile job executes checked-in WASI fixtures through the same internal
execution path used by the WASI provider and uploads a machine-readable JSON
report as `neuron-ci-wasi-resource-profiles`.

## Run locally

From the repository root:

```bash
cd nore
NEURON_WASI_PROFILE_OUTPUT=/tmp/neuron-wasi-profile.json \
  go test ./internal/mechanism/wasm \
  -run '^TestEmitRuntimeResourceProfile$' -count=1 -v
```

The test builds the echo, CPU-spin and memory-profile WASI fixtures before
collecting the report. The output path is written atomically.

## Workloads

| Sample | Classification | What it exercises |
|---|---|---|
| `release-pipeline-fixture` | Checked-in application fixture | The actual committed release-pipeline JSON fixture passed through the WASI JSON request/response path. |
| `echo-small` | Runtime protocol fixture | A small JSON request/response round trip. |
| `echo-64k-stress` | Synthetic payload stress | A deliberately generated 64 KiB value; not production traffic. |
| `wasm-16m-memory-stress` | Synthetic guest-memory stress | A test WASI module retains a 16 MiB guest allocation while the host samples linear memory. |
| `release-fixture-concurrent` | Checked-in application fixture | Four independent WASI instances execute the checked-in release fixture concurrently against the shared compiled-module cache. |
| `spin-100ms-timeout` | Synthetic CPU-timeout stress | A non-terminating test module is interrupted by a 100 ms execution deadline. |

The checked-in release fixture is useful as a reproducible example workload; it
is not a representative distribution of production Assembly requests. Synthetic
payload, memory and CPU cases are kept in separate workload classes.

## Measurements

Each sample records:

- WASM module byte size and SHA-256 identity.
- Serialized JSON request bytes and actual stdout/stderr byte counts.
- Linear memory at module instantiation and a sampled peak while `_start` runs.
- Compilation and execution durations, plus whether the shared compiled-module
  cache already contained the module.
- Guest Go `HeapAlloc` and `HeapSys` for the dedicated memory-stress fixture.

The report also includes the number of cached compiled modules and the sum of
their source WASM file sizes. This is **not** compiled-code memory usage or host
process RSS.

Linear-memory sampling occurs at 1 ms intervals. The sampled peak is a lower
bound: short-lived growth between samples can be missed. Guest Go heap statistics
are application-runtime measurements and must not be conflated with WASI
linear-memory bytes.

## Interpretation boundary

This is a repeatable CI fixture profile for the runner's OS, architecture, Go
version and Wazero version. Compile time, execution time and memory observations
are platform- and machine-specific. The data do not establish:

- Production Assembly request/response distributions.
- Native process or gRPC payload/output distributions.
- Supported-host memory, disk, RSS or process-wide concurrency ceilings.
- A worst-case WASI memory bound or compiled-cache eviction policy.
- Approved defaults, hard ceilings or a security boundary.

No resource limits are inferred or enforced by this profiler. Neuron remains V1;
the V1 contract and resource-policy approvals remain gated by issue #20.
