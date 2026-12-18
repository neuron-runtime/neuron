# Neuron V1 resource-budget decision brief

- Branch: quota-plan
- Inspected baseline: 53e00b2400c158686178791635c6cdfd91d1683c
- Tracking gate: https://github.com/neuron-runtime/neuron/issues/20
- Related evidence: v1-executor-security-control-review.md; v1-contract-closure-plan.md; ADR-006
- Status: implementation-ready decision brief for Security, Architect and Reviewer; not an approved resource policy.
- Product version: Neuron V1.
- Scope: source/test audit and proposed budget architecture. No production limits or runtime behavior changed.

## 1. Executive decision

Neuron already has some useful resource controls:

- HTTP package download has a five-minute client timeout.
- Archive extraction streams file bodies instead of buffering complete entries and uses two-pass validation.
- The install pipeline stages, validates and cleans failed installs before atomically committing the immutable generation.
- Pooled process execution has a default worker count of one, supports a configured worker count, and has startup, shutdown and execution deadlines.
- WASI execution has a ten-minute default execution timeout, a separate two-minute compile timeout and context-driven interruption.

These controls do not yet form a complete resource budget. A timeout is not a byte limit; path confinement is not a decompression limit; one worker per package is not a process-wide concurrency limit; and a WASM execution deadline is not a linear-memory or output ceiling.

The inspected paths have no explicit Neuron-owned ceilings for several important dimensions:

1. HTTP/local artifact bytes copied into staging.
2. Number of tar entries and aggregate uncompressed bytes in archive extraction.
3. Per-file expansion, archive path length/depth and decompression work.
4. Legacy JSON request size and child-process stdout/stderr capture.
5. WASI request/stdout/stderr size, memory growth and compiled-module cache growth.
6. Aggregate concurrency and memory/disk budgets across multiple Executor identities.

The first required decision is not a numeric constant. It is the shape of a **host-enforced, layered resource policy** that has one canonical budget model across package installation and all Executor transports. Security should own the maximum resource exposure; Architect should approve where those limits belong in the V1 contract; Reviewer should verify that enforcement and failure semantics are consistent.

**Recommendation:** define hard host ceilings for every externally controlled resource, allow a package/Executor to request only a lower limit, and never permit manifest metadata or an Executor handshake to raise a host ceiling. Derive initial numeric defaults from a measured corpus of current release packages and representative real workloads, with documented safety margins. Do not invent values in the schema before collecting that evidence.

Issue #20 should remain open until the budget model, failure semantics and adversarial test evidence are approved. This brief does not authorize implementing arbitrary defaults.

## 2. Evidence baseline: current controls and their limits

| Boundary | Current implementation | Existing protection | Remaining resource gap |
|---|---|---|---|
| HTTP artifact download | application/capabilityruntime/download.go:23-78 | Five-minute http.Client timeout; context-aware request; status validation; response streamed to disk. | io.Copy has no byte ceiling; Content-Length is not checked; unknown/chunked bodies are not bounded; no explicit download concurrency or aggregate staging-disk budget. |
| Local file/directory copy | application/capabilityruntime/download.go:92-149 | Direct file copy; directory traversal visits files recursively; non-regular entries are skipped by the current local copy helper. | Single-file copy has no size limit; directory copy uses os.ReadFile per regular file (whole-file memory allocation); no per-file/aggregate-byte/count/depth limit. |
| Tar preflight | application/internal/artifact/archive.go:75-80,171-219 | Two-pass validation stores headers, not file bodies; path and entry type validation runs before writes. | Every entry produces an in-memory metadata record; there is no visible entry-count, total declared size, per-entry size, path length/depth or total expanded-byte limit. |
| Tar extraction | application/internal/artifact/archive.go:83-150 | Rewinds the same descriptor; confirms metadata is unchanged; streams each file with io.CopyN; uses os.Root confinement and exclusive creation; rejects unsafe entry types and paths. | No aggregate expansion budget or deadline is passed to extraction; a very large declared body or many tiny entries can consume disk, CPU and metadata memory. |
| Install staging | application/capabilityruntime/installer.go:59-75,127-197 | A stage is created; errors trigger deferred RemoveAll; staged content is validated and digested before immutable commit. | No explicit per-install staging byte quota or process-wide quota is visible. Concurrent installs can consume independent disk resources. |
| Legacy process transport | nore/internal/mechanism/process/legacy.go:48-95 | Context timeout; process lifecycle cancellation; JSON parsing after child exits. | stdout and stderr are accumulated in bytes.Buffer with no explicit cap; large output can consume memory before JSON parsing. |
| Go SDK stdin/stdout JSON | packages/executor-sdks/golang/stdio.go:12-23,48-63 | JSON decoding and encoding produce explicit transport responses. | io.ReadAll reads all stdin; output encoding is not bounded by the SDK; host-side child output collection is unbounded on legacy process path. |
| gRPC process worker | nore/internal/mechanism/process/worker.go:790-835,844 onward | Handshake timeout; worker pool defaultMaxWorkers is one when manifest omits maxWorkers; request uses gRPC transport. | The host code does not define one shared Neuron-specific request/response byte budget in the inspected client/server setup. Underlying gRPC library defaults may impose limits, but they are not a reviewed cross-transport contract and must not be treated as such. |
| WASI compilation | nore/internal/mechanism/wasm/runtime.go:38-51,90-120 | Separate two-minute compilation deadline; compiled modules are cached to avoid repeated compilation. | The cache is a map keyed by entrypoint with no visible entry/byte/age limit or eviction; module bytes are read in full with os.ReadFile. |
| WASI execution | nore/internal/mechanism/wasm/runtime.go:70-80,240-337 | Ten-minute default execution timeout; caller deadlines can shorten it; wazero closes a module on context cancellation; no filesystem preopens or sockets are configured in the inspected module config. | No explicit linear-memory ceiling or per-module output quota is configured in the inspected runtime; stdout/stderr are unbounded bytes.Buffer values; there is no explicit aggregate concurrent-WASI memory budget. |
| Process concurrency/lifecycle | nore/internal/mechanism/process/runtime.go:40-53 and process worker pool | Default one worker per runtime pool; start/shutdown timeouts; pool reservations bound each pool. | A per-runtime pool limit is not a process-wide or tenant-wide ceiling across many different runtime identities. WASI concurrency has no corresponding visible global admission budget in the inspected implementation. |

## 3. Required budget dimensions

The V1 policy should define each limit with a stable name, unit, scope, default source, enforcement point, failure code and test. Avoid one opaque "max size" value that mixes compressed bytes, expanded bytes, memory and protocol payloads.

| Budget dimension | What it bounds | Enforcement point | Scope |
|---|---|---|---|
| Download bytes | Total bytes accepted from remote or local package source. | Downloader, before accepting each chunk; reject Content-Length above ceiling early but still enforce streaming count for absent/incorrect length. | Per package and aggregate concurrent downloads. |
| Compressed archive bytes | Bytes in the downloaded archive before decompression. | Downloader plus verifier for already-local archives. | Per archive. |
| Archive entry count | Number of tar headers retained during preflight and processed during extraction. | inspectArchive before appending each metadata record. | Per archive. |
| Expanded total bytes | Sum of regular-file payload sizes after decompression. Use overflow-safe accumulation. | Archive preflight and rechecked during extraction. | Per archive and aggregate concurrent extractions. |
| Per-file bytes | Maximum expanded size for one file. | Header preflight and bounded body copy. | Per entry. |
| Compression expansion | Excessive decompressed-to-compressed ratio and decompression work. | Streaming decompressor, coordinated with total-expanded-byte and time limits. | Per archive. Ratio is supplementary; it must not replace an absolute expanded-byte ceiling. |
| Archive path shape | Path byte length, segment count/depth, and canonical segment rules. | Header preflight before metadata retention and filesystem operations. | Per entry. |
| Local source-tree bytes | Regular-file bytes read while copying/verifying a local directory. | Safe tree walker and bounded file copier. | Per tree and aggregate staging operations. |
| Install staging disk | Total temporary bytes written before commit. | Stage writer/quota manager with cleanup on failure. | Per install and global store. |
| JSON request bytes | Maximum serialized stdin request read by a legacy Executor. | SDK bounded reader; host must also control request size before process launch. | Per invocation. |
| JSON response bytes | Maximum stdout response accepted from a legacy process or WASI module. | Bounded writer/reader that terminates or interrupts execution on overflow. | Per invocation. |
| stderr/error bytes | Maximum diagnostic bytes retained and logged. | Bounded, truncating diagnostic writer; do not retain unbounded attacker output. | Per invocation and log record. |
| gRPC message bytes | Maximum request and response envelope size. | Explicit host client/server receive/send settings and compatible SDK configuration. | Per RPC and per Executor. |
| WASI memory | Maximum linear-memory pages per instantiated module. | Wazero runtime/module configuration. | Per module instance, plus aggregate runtime admission. |
| WASI compilation memory/cache | Number/weight of compiled modules and bytes read/compiled. | Shared compiled-module cache admission and eviction/retirement. | Per N.O.R.E. process. |
| CPU/wall-clock | Maximum time for download, extraction, compile and execution. | Context deadlines and bounded algorithm work. | Per operation; aggregate CPU/concurrency remains a host concern. |
| Concurrency | Number of simultaneous downloads, installs, native workers, WASI instances and compilations. | Shared host admission controller, separate from per-package worker preference. | Process-wide; optionally tenant/project scoped. |

## 4. Recommended policy architecture

### 4.1 Hard ceiling plus lower requested budget

Use a two-level policy:

- **Host ceiling:** non-overridable maximum owned by the host/operator. It is always enforced.
- **Requested budget:** optional package/Executor/operation request that can only lower the effective ceiling.

The effective budget for a dimension is the minimum of the host ceiling and every applicable lower-level request. An Executor must never negotiate a higher ceiling in Initialize, supply an unbounded value, or convert an absent value into permission to consume arbitrary resources.

For installation, package-supplied metadata must not be able to increase download, expansion or staging limits. For execution, the runtime policy applies independently of Export schema and Executor params.

### 4.2 Separate resource domains

Do not conflate these boundaries:

1. **Distribution and installation:** network bytes, local source bytes, archive bytes, expanded bytes, entry count and staging disk.
2. **Invocation protocol:** request/response envelope bytes and diagnostic output bytes.
3. **Execution runtime:** memory, CPU/wall-clock, processes, file descriptors, network/filesystem permissions and concurrency.
4. **Host-wide admission:** simultaneous downloads, active installs, worker processes, WASI instances and compile jobs.
5. **Persistence and observability:** log retention, durable payload size and cached compiled-module retention.

A package that satisfies its own per-archive ceiling can still exhaust the host through many concurrent downloads. Per-invocation and per-package limits therefore require an aggregate admission budget.

### 4.3 One logical envelope limit across transports

The same logical Request/Response payload should have a documented maximum independent of transport:

- Legacy JSON: bound stdin bytes before JSON decode and response stdout before JSON decode.
- gRPC: set explicit maximum receive/send message sizes on the host client and SDK server; configure both directions consistently.
- WASI: bound JSON input before module start and stdout/stderr while the guest writes.

The protocol specification should define whether the limit applies to serialized bytes before or after transport framing. Prefer the serialized envelope byte length as the cross-transport semantic measure, with implementation-specific transport framing headroom.

The Go SDK and N.O.R.E. must reject oversized envelopes with the same stable error category. An SDK-side cap is defense in depth; the host must still limit the bytes it collects.

### 4.4 Fail closed and stop work on overflow

When a hard limit is crossed:

- Abort the current install/extraction and remove the incomplete stage.
- Stop reading/accepting more download bytes; cancel the HTTP body and delete the partial file.
- Terminate or interrupt a process/guest that continues to emit output after the cap.
- Do not parse truncated JSON as if it were a complete response.
- Do not mark a worker ready or reuse it after a protocol-output limit violation unless the protocol/runtime explicitly guarantees the worker has returned to a clean state.
- Return a stable non-retryable resource-exhausted classification by default. A caller can retry only after changing the budget, input or artifact; retrying the same oversized payload is not a remediation.
- Retain only a bounded diagnostic excerpt; never include the full untrusted output in an error string.

Limit enforcement must be independent of whether Content-Length is present and must remain correct for chunked transfer encoding, local files and custom Downloader implementations.

### 4.5 Time and concurrency remain separate controls

The current five-minute download timeout, two-minute WASI compile timeout, ten-minute WASI execution timeout, per-worker startup/shutdown timeouts and process-pool worker count are useful. Keep them, but express them alongside byte/memory/CPU/concurrency budgets.

A maximum of one worker per runtime identity does not prevent a project from starting many different identities. A global admission controller must bound aggregate active work. Compilation should have separate concurrency from execution so several cold modules cannot exhaust the host before invocation begins.

## 5. Numeric default selection: evidence required before approval

Do not choose numeric ceilings by intuition alone. Collect:

1. Compressed package sizes and installed tree sizes for all currently supported release packages/platforms.
2. Expanded archive bytes, largest individual file, entry count, maximum path depth and compressed-to-expanded ratio for the release corpus.
3. Peak request and response sizes from representative Assemblies, including legitimate binary/base64 or large structured payload cases.
4. Current WASM module sizes, linear-memory declarations/observed growth, output sizes and compiled-cache footprint.
5. Expected maximum concurrent projects, installs, downloads, native workers, WASI instances and simultaneous cold compiles for the supported host deployment profiles.
6. Host disk/memory budgets and acceptable contention/eviction behavior.
7. Compatibility requirements for existing V1 users whose packages or payloads exceed a proposed default.

The measurement output should report at least p50, p95, p99 and maximum, split by package/runtime/transport and platform. Choose an initial default above the documented supported workload envelope but below the point where one artifact or a small concurrency burst can destabilize the host. Require explicit operator override for deployments that need larger values, still bounded by a hard safety ceiling.

Any default should include:
- A stable name and unit.
- A default value and absolute maximum.
- A documented compatibility rationale.
- Whether it is host-wide, per package, per invocation or per instance.
- A metric and bounded diagnostic when it is approached/exceeded.
- A version/evolution policy so raising a default does not silently lower safety.

This report intentionally leaves numeric values undecided because no release-corpus measurements or supported-host resource envelope were produced during this source review.

## 6. Test and verification matrix

| Test class | Required cases | Expected invariant |
|---|---|---|
| Downloader | Content-Length below/at/above; unknown length; chunked stream; body exceeds after valid Content-Length; slow body; local file over cap; local directory with one over-limit file and aggregate overflow. | The cap is enforced by bytes actually read, not only metadata; partial file/stage is removed. |
| Archive metadata | Entry count at/over limit; negative/overflowing sizes where accepted by parser; oversized path/name; excessive depth; many empty files; duplicate paths. | Reject before unbounded metadata growth or filesystem writes. |
| Archive expansion | Expanded total exactly at/one byte over; per-file at/over; high expansion ratio; gzip stream with excessive padding/work; cancellation between preflight and extraction. | Enforce totals during preflight and recheck while extracting; never exceed stage quota. |
| Installer | Many concurrent installs; disk quota failure; cancellation; malformed archive after partial extraction; commit failure. | Stage cleanup is complete, old active generation remains intact and no partial artifact is visible. |
| Legacy JSON | Request exactly at/over; response exactly at/over; unbounded stdout; unbounded stderr; malformed JSON after reaching cap; cancellation on output overflow. | Memory retained by host is bounded; child is stopped; truncated response is never accepted. |
| gRPC | Request/response just under/over the explicit message budget; server and client limits disagree; concurrent large responses. | Host and SDK reject consistently; message framing cannot bypass semantic envelope limit. |
| WASI | Guest grows memory to/over the page cap; writes stdout/stderr to/over cap; infinite compute; large stdin; repeated unique module loads; simultaneous cold compiles; cache eviction while instance is active. | Memory/output/concurrency/cache are bounded; module interruption is prompt; active compiled module remains valid until all instances release it. |
| Aggregate admission | Concurrent installs of distinct packages; many package identities; pooled process workers across identities; WASI invocations across identities; all dimensions saturated together. | Process-wide totals cannot exceed host ceilings; requests are rejected or queued with bounded wait and cancellation. |
| Error semantics | Every resource dimension fails at the boundary and one unit over; transport-specific paths map to common error category. | Stable non-retryable classification, bounded diagnostics, no secret/raw output leakage. |
| Compatibility | Golden existing packages and representative Assembly payloads under selected defaults; explicit larger operator override. | Defaults preserve supported workloads or document the precise opt-in needed; no silent unbounded fallback. |

## 7. Decisions required from contract owners

| Decision | Recommendation for review | Owner |
|---|---|---|
| Policy ownership | Host owns absolute ceilings; Module/Executor may only request lower budgets; invocation policy may further lower them. | Architect; Security |
| Numeric defaults | Derive from current release-corpus and workload measurements, then add a documented safety margin. | Security; performance reviewer |
| Process-wide quotas | Require a shared admission controller in addition to per-runtime worker limits. | Architect; Security |
| Protocol payload semantics | Define one serialized Request/Response byte budget, explicitly applied by JSON, gRPC and WASI. | Architect; Reviewer |
| Archive semantics | Separate compressed-byte, expanded-byte, per-file, entry-count, path and ratio ceilings. | Security; Reviewer |
| WASI memory/cache | Approve linear-memory page limit, aggregate execution admission and compiled-cache lifecycle/eviction model. | Security; Architect |
| Failure behavior | Stable resource-exhausted error, non-retryable by default, stop work, clean stage and bounded diagnostics. | Architect; Security |
| Operator overrides | Permit lowering and bounded, explicit increases only within an absolute host safety ceiling; never allow package metadata to raise the host limit. | Security; Architect |
| Telemetry | Emit per-dimension counters/histograms and bounded rejection reasons without logging payloads or secrets. | Security; Reviewer |

## 8. Implementation sequence after approval

1. **Measure and baseline:** add a read-only corpus report for current release artifacts, representative request/response payloads and supported deployment profiles.
2. **Define policy types:** add a single host-owned resource-budget structure with units, defaults, maxima and scope; do not add a second ad hoc set of limit constants in each subsystem.
3. **Protect installation:** implement bounded remote/local copy, archive preflight and extraction totals, stage quota and cleanup tests.
4. **Protect protocol I/O:** implement bounded JSON input/output, bounded child stdout/stderr and explicit gRPC message size configuration.
5. **Protect WASI:** add explicit memory and output budgets, compilation admission and bounded cache lifecycle.
6. **Protect aggregate usage:** add process-wide admission across package downloads, installation, native workers and WASI instances.
7. **Prove compatibility:** run adversarial boundary tests and golden existing workloads on Linux, Windows and macOS where those backends are supported.
8. **Security review:** approve numeric ceilings, residual risks, override controls, metrics and failure semantics before enabling the limits for all installations.

No hard-coded values should ship until step 1 produces measurements and Security/Architect approve the selected defaults.

## 9. Scope and approval boundary

This brief records current code behavior, existing partial controls, missing enforcement points, a shared budget architecture, the evidence required to choose numerical defaults and the verification matrix. It does not implement a limiter, alter package acceptance, change SDK behavior or declare any current numeric limit.

Existing archive path confinement, two-pass validation, install staging, worker deadlines, process-pool capacity and WASI timeout behavior must be preserved when resource ceilings are introduced. Resource limits are additional protections, not replacements for those controls.

The security findings in this brief are based on repository source and test inspection at commit 53e00b2400c158686178791635c6cdfd91d1683c. No performance benchmark, fuzz run, adversarial exploit test or production resource measurement was performed.

Neuron remains V1. ADR-006 remains proposed and issue #20 remains the approval gate.


## 10. Follow-up measurement implementation (2026-12-14)

The first sequence item now has an executable, read-only measurement path in the repository:

- `scripts/measure_resource_corpus.py` accepts labelled files, directories, tar archives and ZIP packages. It streams regular payload contents without extracting archives, refuses symlink roots, does not follow directory symlinks, and records regular/dir/link/special entry counts, compressed/source bytes, expanded regular-file bytes, maximum file size, path length/depth, traversal/absolute path occurrences and payload-expansion ratio.
- It emits per-sample results plus p50, p95, p99 and maximum summaries using nearest-rank percentiles, grouped by caller-supplied release/platform/runtime/workload labels. Local source paths are omitted from the report.
- Optional entry and expanded-byte cutoffs stop the audit run. These are operator-selected measurement cutoffs only; they are not proposed runtime defaults, approved host ceilings or proof of input safety.
- `scripts/test_measure_resource_corpus.py` covers tar and ZIP packages, regular files, nested directory trees, symlink roots and entries, hardlinks/special entries, traversal paths, non-extraction, optional cutoffs, summary percentiles, input parsing and JSON output.
- The CI workflow has a dedicated Python 3.12 unit/smoke-test job. The release-validation job also runs the tool against every archive produced by the five-target release build and uploads a separate `neuron-ci-resource-measurements` JSON artifact. The measurement report remains distinct from the `neuron-ci-preview` package artifact.

**What is measured now:** the CI release workflow can produce a reproducible, commit-specific package candidate dataset for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64 and windows/amd64 (ZIP where the runner has `zip`, otherwise the release script's tar.gz fallback). The report is a build-candidate baseline, not a published-release percentile claim.

**What remains unmeasured:** the repository's GitHub Releases listing was empty on 2026-12-14, so no published V1 release corpus was available for collection. Tracked fixture files used by the audit-tool smoke test are not representative Assembly traffic. Real Request/Response distributions by transport, WASM module/memory/cache observations, process stdout/stderr distributions and supported-host concurrency/disk/memory profiles still require representative workload collection or dedicated load tests.

The tool deliberately does not choose numeric values or introduce runtime enforcement. In particular, ZIP central-directory metadata is loaded by Python's standard library into memory, so ZIP measurement is for trusted CI/release candidates and is not a hostile-archive validation path. CI package measurements must be reviewed alongside actual workloads and host profiles before Security/Architect/Reviewer approve any V1 resource ceilings. Issue #20 remains open.


## 11. First five-platform CI candidate measurement (2026-12-14)

The exact release-candidate build on commit `5b44d52deec52a16ea631040780b1455aab7ca0f` was measured by the new CI release job. Its machine-readable report is the `neuron-ci-resource-measurements` artifact (GitHub artifact ID `16738836254`) from workflow run `49261898850`. The matching package bundle is `neuron-ci-preview` (artifact ID `16737139473`).

| CI candidate | Archive bytes | Expanded regular-file bytes | Largest file bytes | Payload/archive ratio |
|---|---:|---:|---:|---:|
| darwin/amd64 tar.gz | 15,497,764 | 41,178,912 | 27,743,040 | 2.6571 |
| darwin/arm64 tar.gz | 14,395,831 | 38,895,348 | 26,444,642 | 2.7018 |
| linux/amd64 tar.gz | 15,226,015 | 40,165,700 | 27,000,994 | 2.6380 |
| linux/arm64 tar.gz | 13,824,598 | 37,749,060 | 25,624,738 | 2.7306 |
| windows/amd64 ZIP | 15,584,814 | 41,395,200 | 27,759,616 | 2.6561 |

Across these five archives, compressed archive bytes have nearest-rank p50 15,226,015, p95 15,584,814 and max 15,584,814. Expanded regular-file bytes have p50 38,895,348, p95 41,395,200 and max 41,395,200. Largest-file bytes have p50 26,444,642, p95/max 27,759,616. The expansion ratio has p50 2.6571, p95/max 2.7306. The package entries each contained two regular files and one directory entry; the auditor observed no symlinks, hardlinks, special entries or traversal/absolute paths in these candidates.

The overall six-input CI group also includes the 511-byte `SHA256SUMS` file. The package-only values above are taken from the five archive sample rows, not the combined six-input aggregate.

**Interpretation boundary:** five platform builds from a single CI commit are not a production corpus, published-release population or statistically stable percentile sample. These values describe the current release packaging output on the CI runner, not arbitrary user Modules, Assembly payloads, runtime stdout/stderr, WASI growth/cache, concurrent installs or supported host profiles. They are useful as a baseline for regression detection across future release builds; they are not proposed byte ceilings or a basis for enabling enforcement.

The current evidence supports only a repeatable package-build measurement path. Published V1 release assets, representative invocation payloads, WASI memory/cache/output and host concurrency/disk/memory observations remain required before numeric defaults can be reviewed. Issue #20 remains open.

## 12. CI WASI fixture profile (2026-12-14)

A fixture-only profiling path was added in the `runtime-profile` scope. It calls the same internal WASI execution path as normal provider requests; profile collection is opt-in and the normal `Execute` path does not start the memory sampler. The separate CI job writes `neuron-ci-wasi-resource-profiles` (artifact ID `16748360608`) from workflow run `49277935133`, profile job conclusion `success`, on commit `4421eac64f634d6e68f569aeb86c1680f2be631e`.

The first run produced nine observations on `linux/amd64`, Go `1.26.5`, Wazero `v1.12.0`:

| Fixture / workload class | WASM module bytes | Request bytes | Stdout bytes | Initial linear memory | 1 ms sampled peak |
|---|---:|---:|---:|---:|---:|
| Release pipeline checked-in fixture | 3,357,971 | 496 | 615 | 2,752,512 | 3,407,872 |
| Small JSON echo fixture | 3,357,971 | 28 | 149 | 2,752,512 | 3,407,872 |
| Synthetic 64 KiB payload | 3,357,971 | 65,559 | 131,216 | 2,752,512 | 4,718,592 |
| Synthetic 16 MiB guest allocation | 3,370,086 | 40 | 101 | 2,818,048 | 20,709,376 |
| CPU-bound timeout fixture | 1,854,851 | 30 | 0 | 2,097,152 | 2,424,832 |

The release fixture also ran across four independent concurrent instances. Each request was 496 bytes and each instance sampled 3,407,872 bytes of WASI linear memory; execution durations ranged from approximately 6.17 ms to 8.18 ms in that CI run. The CPU fixture was interrupted at its 100 ms deadline (observed call duration about 100.68 ms). The synthetic memory fixture retained a 16,777,216-byte guest allocation; the host sampler observed 20,709,376 bytes of linear memory at its largest 1 ms sample.

The shared compiled-module cache contained three entries. Their source WASM files totalled 8,582,908 bytes. This is source-module storage size, not compiled-code memory, process RSS or an eviction threshold. Cold compile measurements for the three distinct fixtures were approximately 1.21 s (echo), 1.16 s (memory fixture) and 650 ms (spin); warm echo execution used the compiled cache. These timings describe this one hosted runner and must not be generalized to other machines.

**Interpretation boundary:** the report includes one checked-in application fixture, a small protocol fixture and explicitly synthetic payload, memory and CPU stress cases. It does not measure production Assembly distributions, real customer WASI modules, native process/gRPC transport, process RSS, supported-host concurrency, cache eviction or disk/memory envelopes. Linear-memory peak is sampled every 1 ms and is therefore a lower bound; it is not a safe maximum. No default or hard ceiling is derived from this report.

The profiler job passed on its exact code commit. The broader Go workspace lane on that same commit was blocked at the repository's formatting gate before vet/tests/build; formatting corrections are being revalidated on the current branch head before this implementation is considered fully CI-validated.

### Exact-head validation follow-up

On final implementation head `d2ecd837ef76a7949a5e62ca782ff6536cdede3a`, the PR-triggered CI run `49279418058` passed all eight jobs, including the Go race suite, TypeScript full development validation, release matrix, Windows capability-runtime store, schema contracts, resource-corpus audit, module integrity and the WASI profile job. The .NET SDK PR run `49279418073` passed. The PR-triggered profile artifact is `16747996812`.

The push-triggered CI run `49279322325` passed seven jobs but failed the Go workspace job on `nore/internal/instance.TestStopSweepsOnlyAfterRuntimeGoroutinesFinish`; the failure asserts the execution became terminal during the test's synthetic drain wait. The same full Go race suite passed on the identical commit in PR run `49279418058`. The .NET SDK push run `49279322269` passed. This is recorded as an inconsistent test outcome, not silently counted as a green push run.

The current PR head is fully green on the PR-triggered main CI and .NET workflows; the push-run discrepancy remains visible for reviewer consideration. The profiler itself passed in both main CI workflows. No V1 resource ceiling, default or contract change follows from these fixtures.

## 13. Revalidated WASI fixture profile on the consolidated scope (2026-12-15)

The profile collector and opt-in WASI instrumentation were revalidated on exact branch head `23c666dac9773d32da4103c4013002c29026053a`. Push-triggered main CI run `49280802716` passed all eight jobs, including the Go workspace race suite and the dedicated WASI profile job. Pull-request-triggered main CI run `49280810701` also passed all eight jobs. The .NET SDK workflows passed on push (`49280802705`) and pull request (`49280810732`). The push-run profile artifact is `neuron-ci-wasi-resource-profiles`, artifact ID `16746309604`.

The downloaded JSON report contains nine observations on `linux/amd64`, Go `1.26.5`, Wazero `v1.12.0`. Key measurements:

| Workload | Request bytes | Stdout bytes | Initial WASI linear memory | 1 ms sampled peak |
|---|---:|---:|---:|---:|
| Checked-in release-pipeline fixture | 496 | 615 | 2,752,512 | 3,407,872 |
| Small echo protocol fixture | 28 | 149 | 2,752,512 | 3,407,872 |
| Synthetic 64 KiB payload | 65,559 | 131,216 | 2,752,512 | 4,718,592 |
| Synthetic 16 MiB guest allocation | 40 | 101 | 2,818,048 | 20,709,376 |
| Four concurrent release-fixture instances (each) | 496 | 601 | 2,752,512 | 3,407,872 |
| Synthetic CPU timeout | 30 | 0 | 2,097,152 | 2,424,832 |

The guest memory fixture requested 16,777,216 bytes; the WASI host sampler observed 20,709,376 bytes at its largest 1 ms sample. Four concurrent release-fixture instances each completed with a warm compiled-module cache. The spin fixture was interrupted at its configured 100 ms deadline. The shared cache contained three compiled entries whose source WASM files totalled 8,582,908 bytes; that sum is not compiled-code memory or RSS.

The report explicitly separates the checked-in example and protocol fixture from synthetic payload, guest-memory and CPU-timeout cases. The 1 ms sampled peak remains a lower bound, compile and execution timing is runner-specific, and no production traffic, native process/gRPC distribution, supported-host memory/RSS, cache eviction or disk/concurrency envelope is measured. No quota or numeric V1 default is inferred. Issue #20 remains open.

## 14. WASI protocol and resource-boundary recheck (2026-12-17)

The current runtime-profile head is 611ac83b3d26ae656f17473a2fd1a9261f434706. A focused recheck of nore/internal/mechanism/wasm/runtime.go confirms:

- The WASI provider now defaults an omitted protocol to json.v1 and rejects any explicitly configured protocol other than json.v1. Regression coverage rejects grpc and an unknown protocol value. This closes a protocol/descriptor mismatch; it does not add a new transport or change the public Executor protocol.
- Request serialization is still materialized as a byte slice before guest execution. There is no host-owned maximum serialized request size at this provider boundary.
- Guest stdout and stderr are still written to unbounded bytes.Buffer values. The buffers are retained until execution returns; stderr is also interpolated into error messages. The existing execution timeout limits duration, not bytes retained.
- Each distinct entrypoint can add a compiled module to the process-global map. There is no entry-count/weight ceiling, eviction policy or active-instance reference lifecycle in this cache. Module source bytes are read in full before compilation.
- WASI module memory has no explicit per-instance page ceiling in the inspected runtime configuration. The opt-in 1 ms memory sampler is measurement only and cannot enforce a ceiling.

Exact-head CI evidence: push CI run 50068644810 completed successfully, and push and PR Executor .NET runs 50068644824 and 50068656562 completed successfully. PR CI run 50068656513 was still in progress at the time of this addendum; its seven non-TypeScript jobs had completed successfully. These results validate the current protocol fix and existing tests, not the unimplemented resource ceilings.

No numeric limit, eviction policy, admission behavior or public configuration was introduced. The correct next implementation step remains dependent on Issue #20 approval of host policy ownership, failure semantics, memory/output budgets and cache lifecycle. Neuron remains V1.
## 15. WASI cold-compilation coordination (2026-12-17)

The process-wide WASI compiled-module cache now coalesces concurrent first-use compilation by frozen entrypoint path. The first caller performs the file read and Wazero compilation; concurrent callers wait on that in-flight result instead of compiling duplicate copies which would later be discarded. This reduces avoidable simultaneous compiler work without setting a cache-size ceiling, changing module acceptance or selecting a resource-policy default.

Waiters retain independent contexts: a canceled waiter returns its own cancellation without canceling the compile leader; if the leader's context cancels, a waiter with a live context retries rather than inheriting the leader's cancellation. Regression tests cover same-entrypoint compilation coalescing and both cancellation directions. Separate entrypoints continue compiling concurrently; coordination is per entrypoint rather than a process-wide compile lock. A regression test holds two distinct compilations until both have entered the compiler. Warm-cache lookups use a shared read lock, so repeated executions are not serialized by the cold-start coordination path.

This is a coordination improvement only. It does not bound the number or total weight of distinct cached modules, the source bytes read for one module, compiled-code memory, WASI linear memory, or output capture. Those remain subject to the host-owned resource policy and Issue #20 approval. Validation is running on the latest branch head.

## 16. Exact-head validation of WASI compile coordination (2026-12-18)

The compile-coordination implementation and regression tests (including a deterministic waiter barrier that removes scheduler-dependent sleeps from the coalescing test) at `fd53b49cbc5e818a811a6d9e4cd03536225fc139` passed all four GitHub Actions workflows on the exact same head:
- Push CI: [50113050333](https://github.com/neuron-runtime/neuron/actions/runs/50113050333) — all seven jobs passed, including Go workspace, release build matrix, TypeScript SDK, Windows runtime-store, Module schema contracts, resource-corpus audit and standalone Module integrity.
- PR CI: [50113063120](https://github.com/neuron-runtime/neuron/actions/runs/50113063120) — all seven jobs passed.
- Push Executor .NET: [50113050355](https://github.com/neuron-runtime/neuron/actions/runs/50113050355) — passed.
- PR Executor .NET: [50113063083](https://github.com/neuron-runtime/neuron/actions/runs/50113063083) — passed.

This validates the implemented cache coordination, cancellation and parallelism regression coverage in CI. It does not close the resource-policy gaps catalogued above: WASI stdout/stderr remain unbounded `bytes.Buffer` captures, WASI linear memory has no explicit configured ceiling, compiled-module cache entries have no visible eviction/byte budget, and there is no process-wide WASI admission budget. These changes require an explicit V1 policy decision and Issue #20 approvals; CI success is not a substitute for that decision.

## 17. WASI instance cleanup on all execution paths (2026-12-18)

The execution path now installs a cleanup defer immediately after successful module instantiation. It releases the per-invocation WASI module on every subsequent return path, including missing `_start`, guest traps, non-zero exits, response-decoding failures and successful responses. Wazero may already close modules on `proc_exit` or context interruption; cleanup checks `IsClosed` and remains idempotent. If explicit cleanup fails, that failure is joined with the original execution error rather than replacing it.

This closes a lifecycle gap in the previous flow: non-exit guest errors and protocol failures could return before reaching the normal explicit-close block. The shared compiled module remains cached and unaffected; only the per-execution instantiated module is closed.

A focused unit test covers open-module cleanup, already-closed idempotence and preservation of close errors. Exact-head GitHub Actions validation is pending for this change. No memory/output/cache ceilings or V1 resource-policy defaults were introduced. Issue #20 remains the approval gate for those policy decisions.

## 18. WASI runtime shutdown admission and draining (2026-12-18)

The process-wide WASI runtime now enforces its shutdown precondition instead of relying on callers to coordinate it correctly.

- Start, Health and Execute register as active operations. Shutdown atomically closes admission, so no new operation can begin once teardown starts.
- Shutdown waits for already-admitted operations to drain before closing compiled modules and the Wazero runtime.
- The wait is bounded by the caller's context. If that context expires, admission remains closed and a later Close call can retry teardown after outstanding work exits.
- Successful shutdown is idempotent; subsequent Close calls return without attempting to close the Wazero runtime again.
- Execute holds one operation lease across compilation, instantiation, guest execution and per-invocation cleanup. Health holds one lease across compilation. Nested operation registration is deliberately avoided so an admitted operation can finish after shutdown closes admission.
- The no-`_start` failure now relies on the common deferred cleanup path, preserving any module-close error rather than discarding it.

Regression coverage verifies that shutdown waits for active work, rejects new work, and can be retried after a canceled wait. Existing close-failure tests continue to cover cleanup attempts across all cached modules and the runtime.

This is lifecycle coordination, not a resource-budget policy. It does not select memory, output, cache-size or admission-count defaults. Exact-head CI is pending for the implementation.


## 15. WASI compiled-cache artifact identity (2026-12-18)

The process-wide compiled-module cache previously keyed entries only by entrypoint path. If a frozen artifact was replaced or rewritten at the same path, a warm lookup could silently continue executing bytecode compiled from the previous file while profiling and diagnostics referred to the new path contents.

The cache now records the filesystem identity, size and modification time associated with the successful compile. Warm lookups verify that the entrypoint still identifies that same file version. A mismatch fails closed with an explicit frozen-artifact mutation error rather than silently reusing stale bytecode or recompiling under an identity that is expected to be immutable.

Cold compilation also verifies the artifact around the read and again after compilation. If the path changes during either interval, the compiled result is rejected and closed instead of being inserted into the cache. Cache metadata is removed alongside compiled-module handles during successful individual cleanup and process-runtime shutdown.

Regression coverage exercises:
- Same-path, same-size in-place mutation after a successful compile.
- Artifact mutation while compilation is deliberately blocked in flight.
- Rejection without recompiling stale cache entries, closing the rejected compiled result, and leaving no invalid cache entry behind.

This is an artifact-identity/correctness guard, not a byte quota, memory ceiling, cache eviction policy or replacement for immutable artifact storage. It does not select any numeric V1 resource default and does not change the proposed policy awaiting Issue #20 approval.


## 19. Host-configured WASI output capture limits (2026-12-18)

The WASI provider now supports optional host-owned output capture ceilings through provider.Spec.Config.output_limits:

- stdout_bytes: maximum stdout bytes retained for response decoding.
- stderr_bytes: maximum stderr bytes retained for diagnostics.

The writer retains at most the configured byte count but continues accepting/draining guest writes. This avoids turning a host capture ceiling into guest-visible short writes or blocking the guest on a full pipe. After _start returns, stdout or stderr overflow fails the invocation explicitly; truncated stdout is never decoded as a complete protocol response. The execution timeout retains precedence when the guest is interrupted by its deadline. Invalid, zero, negative, fractional, overflowing and unknown limit values are rejected at provider Start.

The setting is optional and does not select a numeric default. If the host does not provide output_limits, the existing unbounded capture behavior remains for compatibility while Issue #20 approval is pending. The mechanism bounds retained output only when explicitly configured; it does not yet establish a default, enforce request serialization limits, or bound guest linear memory/cache/process-wide concurrency.

Regression coverage includes exact retained-byte behavior while draining overflow writes, legacy zero-limit behavior, configuration parsing and rejection, actual echo-module stdout overflow, and invalid configuration at Start.


## 20. Host-configured WASI serialized request limits (2026-12-18)

The WASI provider now accepts an optional host-owned serialized request ceiling through `provider.Spec.Config.request_limits.max_bytes`. The request is JSON-encoded and measured before module compilation or instantiation. A request exceeding the configured ceiling is rejected with its encoded size and configured limit; no guest code runs and no cold compilation is triggered for that invocation. The setting is optional and has no numeric default, preserving compatibility pending V1 policy approval.

Regression coverage validates integral and invalid configuration values, rejects unknown keys and malformed configuration objects, verifies Start rejects invalid configuration, and exercises an oversized request against the real echo WASI fixture while asserting that the module was not compiled. This bounds the serialized stdin payload only; it does not bound caller-side request object allocation before serialization, module source bytes, guest linear memory, cache weight or process-wide execution concurrency. Issue #20 remains the approval gate for default limits and broader V1 resource policy.


## 21. Host-configured WASI module artifact size limits (2026-12-18)

The WASI provider now accepts an optional host-owned source artifact ceiling through `provider.Spec.Config.module_limits.max_bytes`. The configured value is checked against the size reported by the opened file descriptor before the module bytes are read into memory or passed to Wazero compilation. The check also applies to warm compiled-cache lookups, so a new instance cannot bypass its own lower host ceiling merely because another instance compiled the same entrypoint earlier. The shared compile path retains its frozen-file identity checks and rejects non-regular artifacts.

The setting is opt-in and has no numeric default; omitting it preserves existing V1 behavior while Issue #20 resource-policy approvals remain pending. Invalid object shapes, unknown keys, zero, fractional and otherwise invalid byte counts are rejected at Start.

Regression coverage includes parser cases, rejection of an oversized real WASI fixture before compilation, rejection on a warm cache hit for a second instance with a lower configured ceiling, and Start-time validation. This bounds the source artifact size read/compiled by a configured instance; it does not bound compiled-code memory, total cache weight across distinct modules, guest linear memory or process-wide compilation concurrency.


### Module-limit concurrency and bounded-read hardening

The per-instance ceiling is also enforced correctly when concurrent instances share a cold compile. A waiter with a stricter ceiling revalidates the cached artifact after the leader finishes; a waiter with a looser ceiling does not inherit a stricter leader's policy-only rejection and can retry compilation under its own policy. Non-policy compilation failures continue to propagate to waiters.

The artifact reader now enforces the configured limit while reading, retaining at most the configured ceiling plus one detection byte. This closes the growth window where an artifact could become larger after the initial descriptor Stat and otherwise be fully buffered before the post-read identity check rejected it. Tests cover exact-limit acceptance, bounded over-limit reads, unlimited compatibility, and both directions of different per-instance limits during shared compilation.


## 22. Host-configured per-instance WASI execution admission (2026-12-18)

The WASI provider now accepts an optional host-owned concurrent guest-execution ceiling through `provider.Spec.Config.execution_limits.max_concurrent`. Each started capability-runtime instance owns an admission semaphore. Execute waits for a slot before registering a process-runtime operation, compiling or instantiating a module, or entering guest code. Calls beyond the configured in-flight count wait without consuming guest execution resources; a caller's context cancels that wait. A canceled waiter does not consume or leak a slot. Releasing an execution returns the slot on every subsequent return path through a defer.

The setting is per capability-runtime instance, not a process-wide or cross-instance budget. It bounds concurrent guest invocations for that instance only; it does not bound the number of waiting callers, total concurrent executions across instances, compilation of distinct entrypoints, or memory allocated before Execute is called. The admission primitive uses a mutex and notification channel rather than allocating a semaphore buffer proportional to the configured limit, so a large host-supplied value does not itself trigger a correspondingly large allocation. It is opt-in with no numeric default, preserving compatibility while Issue #20 approvals remain pending. Malformed objects, unknown keys, zero, fractional and platform-overflowing values are rejected at Start.

Regression coverage validates parser behavior, actual admission concurrency under twelve contending callers, cancellation while queued, slot reuse after cancellation, unlimited legacy behavior, and Start-time rejection of invalid configuration. The semaphore is deliberately independent of Wazero's process-wide runtime lifecycle lock: admission waiters do not count as active runtime operations until they actually obtain a slot.


## 23. Stale compiled-module retirement (2026-12-18)

The process-wide WASI compiled-module cache now retires a cached module when its frozen entrypoint disappears or its filesystem identity/version metadata changes. The stale handle is removed from future cache lookups immediately, preventing the old compiled code from remaining the active cache entry or being returned for a changed artifact.

Compiled modules already obtained by concurrent operations cannot be closed immediately: those operations may still be instantiating from the handle. Retired modules therefore enter a deferred-cleanup queue. When the final admitted runtime operation drains, the runtime closes queued retired modules before signalling shutdown drain completion. Failed closes remain queued for a later cleanup attempt; shutdown also attempts every retired handle and the live cache before closing the Wazero runtime. Successfully closed handles are not retried, and a successful runtime close clears any remaining handles.

Regression coverage verifies stale cache removal, deferred close until an operation drain, and retention/retry of a failed retired-module close during shutdown. This is cache reclamation tied to artifact invalidation, not an LRU or capacity-based eviction policy; no cache budget or eviction policy is being selected ahead of Issue #20 approval.


## 24. Bounded WASI execution admission queue (2026-12-18)

The optional per-instance `execution_limits` configuration now also accepts `max_waiters`. When `max_concurrent` slots are occupied, at most the configured number of additional Execute callers may wait for admission. Further callers fail immediately with a queue-full error rather than accumulating unbounded blocked goroutines. `max_waiters` requires `max_concurrent`; both values must be positive integral values within platform capacity. Omitting `max_waiters` preserves the previous unbounded-wait compatibility behavior.

The admission primitive tracks active and waiting counts under its mutex and maintains a FIFO queue. Releasing a slot transfers ownership directly to the oldest queued caller rather than broadcasting a wakeup to every waiter. Cancellation removes an ungranted caller from the queue; if cancellation races with a grant, the granted slot is returned and immediately handed to the next waiter. The bound is on queued calls per capability-runtime instance; it is not a process-wide limit and does not bound caller goroutines created before they invoke Execute.

Tests cover parsing, queue-full rejection, cancellation/dequeue accounting, slot reuse, and rejection of a waiter limit without an execution concurrency ceiling.

## 25. Aggregate WASI output capture ceiling (2026-12-18)

The optional `output_limits` configuration now accepts `combined_bytes` in addition to `stdout_bytes` and `stderr_bytes`. The aggregate ceiling is shared by both output streams, so a guest cannot retain up to each independent stream ceiling and thereby multiply the host's intended output-memory budget. Each stream still enforces its own optional ceiling; the aggregate ceiling independently constrains the sum of retained stdout and stderr bytes.

When either ceiling is reached, the host continues draining guest writes and records overflow rather than returning short writes into the guest. After `_start` completes, execution fails with a stream-specific or aggregate overflow error, and truncated stdout is never decoded as a protocol response. The shared aggregate budget is synchronized because stdout and stderr may be written independently. An omitted aggregate ceiling retains legacy unbounded behavior; no V1 default is selected.

Regression coverage includes configuration parsing, aggregate overflow when both streams remain below their individual ceilings, concurrent writes against the shared budget, and end-to-end rejection of an echo module whose stdout exceeds only the aggregate ceiling.

## 26. Fair FIFO WASI execution admission (2026-12-18)

Per-instance execution admission now uses explicit FIFO handoff. Previously, a slot release broadcast to every blocked caller; they raced to reacquire the mutex, allowing later arrivals to contend with older waiters and causing avoidable wakeups under load. The queue now grants each available slot directly to its oldest waiter and accounts for the slot before waking that caller. New calls cannot bypass an existing queue.

Cancellation is handled on both sides of the grant boundary. An ungranted canceled waiter is removed from the queue. If cancellation races with a slot already granted, the waiter returns that slot, which is immediately handed to the next queued caller. The configured waiter ceiling continues to bound queued calls, and slot accounting remains independent of the shared Wazero runtime operation-drain lifecycle.

Regression coverage verifies FIFO order across multiple waiters, rejects bypass of the first queued caller, exercises cancellation after a grant, and confirms that slots remain reusable after the queue drains.


## 27. Synchronized WASI output snapshots (2026-12-18)

The stdout/stderr capture writer now keeps its backing buffer private and synchronizes all supported reads as well as writes. Length, string, byte-slice and overflow snapshots acquire the same mutex used by guest writes. Byte snapshots are copied, so protocol decoding or diagnostic consumers cannot retain a mutable alias into the capture buffer or mutate bytes retained by the host.

This closes the remaining unsynchronized read paths around output capture. The execution path checks overflow through the synchronized accessor and decodes a stable byte snapshot. Regression coverage runs concurrent writers while repeatedly taking all snapshot types, verifies the final retained byte count, and confirms returned byte slices cannot mutate captured output.


## 28. Host-configured WASI guest execution timeout (2026-12-18)

WASI instances can now set an explicit execution_limits.timeout_ms in provider configuration. The value is validated as a positive integral millisecond count and rejected if it cannot fit in time.Duration. The setting controls guest execution only; cold compilation retains its separate compile budget, and a caller-provided earlier deadline still takes precedence. Omitting the setting preserves the existing provider timeout, so no new V1 default is introduced.

Regression coverage includes omitted, integer, integral-float, zero, fractional, invalid-object and duration-overflow parsing, Start-time rejection of invalid configuration, and an end-to-end non-terminating guest fixture that must be interrupted by the configured timeout.

## 29. Caller deadline precedence for WASI execution (2026-12-18)

WASI execution now preserves the caller's context error when the caller's cancellation or deadline ends guest execution before the host-configured execution timeout. The host timeout is reported only when its own derived deadline expires while the caller context remains live. This avoids misreporting an earlier caller deadline as the instance's configured timeout and keeps the cancellation contract observable to callers through `errors.Is`.

Regression coverage compiles a non-terminating guest before invocation, configures a longer host timeout, then supplies a shorter caller deadline. The execution must return an error matching `context.DeadlineExceeded` without reporting the host timeout.

## 30. Graceful per-instance WASI shutdown (2026-12-18)

A WASI capability-runtime instance now owns an admission lifecycle independent of the process-wide Wazero runtime. Calling the instance's `Close` permanently stops new `Execute` and `Health` work, rejects queued callers, and waits for calls that already acquired admission to finish. This applies both when concurrency is explicitly bounded and when legacy unlimited concurrency is used; the latter is now tracked for draining without imposing a limit.

The close wait is bounded by the caller's context. If that context expires, admission remains closed and a later `Close` call can complete the drain. Repeated successful closes are idempotent. Per-instance shutdown does not close shared compiled modules or the process-wide Wazero runtime, which remain owned by the provider.

Regression coverage verifies that queued work is rejected, active work is allowed to drain before Close returns, new work is rejected after closure, and a canceled Close can be retried after active work finishes.

The integration-level shutdown regression now holds a non-terminating guest inside `Execute`, verifies that a short `Close` context expires rather than returning early, confirms the timed-out close has still stopped new instance work, cancels the running invocation, and retries `Close` successfully. This covers the complete instance-admission-to-shared-runtime operation path rather than only the admission primitive.

## 31. Deterministic cancellation for WASI instance close (2026-12-18)

Instance shutdown now checks an already-canceled close context after stopping admission and before waiting on the drain channel. This removes a select race where both the caller context and an already-completed drain could be ready and Go could nondeterministically return success. A canceled Close still leaves admission stopped and can be retried with a live context. Regression coverage verifies both the returned cancellation and the retained closed-admission state.

## 32. Context-aware concurrent provider shutdown (2026-12-18)

Process-wide WASI shutdown now coordinates concurrent Provider.Close callers without holding a mutex across the drain and teardown. One caller owns each shutdown attempt; concurrent callers wait on that attempt's completion channel while selecting on their own contexts. A caller whose deadline expires can return promptly without delaying or canceling the active shutdown owner. When an attempt ends without fully closing the runtime, a waiting caller with a live context can retry teardown.

The drain path also checks an already-canceled context before selecting against an already-ready drain signal, preserving deterministic cancellation semantics. Regression coverage verifies that a concurrent shutdown waiter returns its own deadline rather than blocking behind another owner. This changes shutdown coordination only; provider-wide shutdown remains irreversible after successful teardown, and no resource policy defaults are introduced.

## 33. Provider shutdown integration coverage (2026-12-18)

Added an isolated-runtime integration test for process-wide provider shutdown while a WASI guest is executing. The test verifies that shutdown stops new `Start` admission immediately, waits for the in-flight guest rather than tearing down Wazero underneath it, returns the caller's deadline when draining cannot finish in time, and can be retried successfully after the guest is canceled. It also verifies repeated shutdown after successful teardown is idempotent. The test uses its own Wazero runtime so it does not poison the process-global runtime shared by the rest of the package tests.

## 34. Compilation waiter takeover during provider shutdown (2026-12-18)

The provider shutdown lifecycle now has an integration regression covering the interaction between in-flight compilation coalescing and process-wide teardown. The test holds a cold-compilation leader inside the compiler, joins a second already-admitted operation to that compilation, begins provider shutdown, and then cancels the leader. The waiter must retry compilation with its own live context even though shutdown has stopped new admission; shutdown must continue waiting until both admitted operations finish before closing the compiled cache and Wazero runtime.

The test reuses the compilation suite's cancellation-aware runtime fixture and observes the waiter's entry into the in-flight wait directly. It therefore avoids timing-based assumptions about whether the waiter joined before shutdown. It also asserts that post-shutdown admission is rejected, exactly one waiter takeover compile occurs, and the runtime closes with no cached module handles left behind. This preserves the ownership rule: shutdown rejects new operations but does not revoke work already admitted into the runtime lifecycle.

## 35. Retain compiled modules after failed rejection cleanup (2026-12-18)

A successful Wazero compilation can still be rejected before cache publication when the frozen artifact changes during compilation. The provider attempts to close that newly compiled module immediately. If the close itself fails, the compiled-module handle must remain owned by the runtime: dropping it would make cleanup impossible to retry and could leak compiler resources until process exit.

The compilation path now records such failed-cleanup handles in the retired-module queue. Normal operation drain and provider shutdown use the existing retry path; shutdown retains the handle if cleanup still fails and clears it only after successful module cleanup or successful runtime teardown. A deterministic regression test replaces the artifact while compilation is gated, forces the first module close to fail, and verifies provider shutdown retries and completes cleanup.

This is an internal resource-lifecycle correction. It does not change V1 configuration, defaults, or public provider contracts.

## 36. Compilation waiters retry after concurrent artifact replacement (2026-12-18)

When an artifact is replaced while a compilation leader is working, the leader correctly rejects the compiled output because it no longer corresponds to the entrypoint path. Previously, all callers already waiting on that compilation inherited the leader's artifact-change error, even when the replacement artifact was stable and ready to compile.

Artifact snapshot and post-compilation identity failures now use a typed internal error. Each waiter may retry once against the current path contents; repeated replacement remains an error rather than causing an unbounded retry loop. The leader still receives its original failure, and independent waiter cancellation and per-instance module-size policy remain unchanged.

A deterministic concurrency regression test gates the leader, replaces the artifact, and verifies the leader is rejected while a joined waiter compiles and caches the replacement. This is an internal V1 runtime lifecycle correction and does not alter public configuration or defaults.
## 37. Detect in-place WASM artifact mutation during compilation (2026-12-18)

Filesystem identity, size, and modification time are useful guards against ordinary artifact replacement, but they are not a content-integrity proof. A writer can modify a file in place and restore its previous size and timestamp while a compilation is in progress. In that case, metadata-only validation could publish compiled output for bytes that no longer match the frozen entrypoint.

The post-compilation validation now reopens the entrypoint, streams its contents through SHA-256, and compares the digest with the exact byte slice supplied to Wazero. It also verifies the open file and path identity before and after hashing. This catches same-inode, same-size, restored-timestamp mutations without allocating a second full module buffer. The artifact-change sentinel is preserved, so existing waiter retry and rejected-module cleanup behavior continues to apply.

A deterministic gated-compilation regression rewrites the module in place with different same-length bytes, restores the original modification time, and verifies that the compiled result is rejected and closed rather than cached. This strengthens internal V1 artifact integrity without introducing a new public configuration or default.
## 38. Verify frozen artifact content on warm-cache hits (2026-12-18)

The previous integrity check protected compilation publication, but a later in-place rewrite could preserve the cached file's inode, size, and modification time. A warm-cache lookup that checked metadata alone could therefore return bytecode for an artifact whose current contents no longer matched the bytes originally compiled.

The compiled-module cache now retains the SHA-256 digest of each successfully compiled artifact alongside its file identity. Both warm-cache lookup paths stream the current file through a bounded digest verification before returning the compiled module. A mismatch retires the stale cache entry through the existing deferred-close lifecycle and returns the typed artifact-change error; it does not silently recompile a path whose frozen artifact has been mutated. Digest metadata is removed with its corresponding module during retirement and shutdown.

A regression test compiles once, rewrites the file in place while preserving its identity, size, and modification time, and verifies that the warm-cache hit rejects and retires the compiled module without recompiling or closing it before operation drain. This closes the gap between compile-time and warm-cache integrity checks without changing public V1 configuration or defaults.
