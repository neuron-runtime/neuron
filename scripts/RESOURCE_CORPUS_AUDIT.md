# Neuron V1 resource corpus audit

`measure_resource_corpus.py` is a read-only measurement tool for building the evidence required by the V1 resource-budget decision brief. It measures supplied package archives, extracted trees, binaries, and representative workload files. It does not set or recommend runtime limits.

## Run it

The tool uses only the Python standard library.

```sh
python3 scripts/measure_resource_corpus.py \
  --input release:capability-linux-amd64=dist/neuron-capability-linux-amd64.tar.gz \
  --input release:capability-windows-amd64=dist/neuron-capability-windows-amd64.tar.gz \
  --input installed-tree:capability-linux-amd64=staged/linux-amd64 \
  --input workload:assembly-request=corpus/assembly-request.json \
  --input workload:executor-response=corpus/executor-response.json \
  --output resource-corpus-report.json
```

Each `--input` has the form `GROUP:LABEL=PATH`. Repeat it for every sample. Use stable labels that identify package/runtime, platform, transport, and workload shape. Groups are summarized independently and together. The full local path is intentionally omitted from the report; only its basename is retained.

Accepted inputs are regular files, directories, tar archives (`.tar`, `.tar.gz`, `.tgz`, `.tar.bz2`, and `.tar.xz`), and ZIP archives (`.zip`). Tar inputs are streamed and are never extracted. Directory traversal does not follow symlinks. Symlinks, hardlinks, and special tar entries are counted separately. ZIP members are streamed without extraction; Python's ZIP reader loads the central directory into memory, so ZIP measurement is intended for trusted CI/release candidates rather than hostile-input validation.

## Measurements and interpretation

The JSON report includes per-sample values and p50, p95, p99, and maximum summaries using the nearest-rank percentile method.

For tar and ZIP archives, `source_bytes` and `archive_bytes` are the compressed archive size. `expanded_file_bytes` is the number of actual bytes read from regular-file entries; it excludes tar headers, padding, directories, and links. `payload_expansion_ratio` is regular-file payload bytes divided by compressed archive bytes.

For ZIP files, `compressed_entry_bytes` is the sum of compressed sizes reported for regular file members. For a directory, byte totals are the sum of logical regular-file sizes. For an ordinary file, source and payload bytes are the file size. These logical sizes are not allocated disk usage. The tool records entry counts, file counts, maximum file size, path byte length/depth, symlink/hardlink/special-entry counts, and absolute/traversal path occurrences.

Optional `--max-entries` and `--max-expanded-bytes` arguments are audit cutoffs to stop a measurement run. They are not Neuron runtime budgets, recommended defaults, or evidence that an input is safe. No cutoff is applied by default.

## Corpus coverage required before selecting limits

Build separate groups for:

- Every supported release package and platform, including compressed archive and installed-tree measurements.
- Representative Assembly Request and Response payloads, separated by transport and realistic workload shape.
- Current WASM modules and any available memory-growth, stdout/stderr, and compiled-cache observations.
- Supported deployment profiles and concurrency envelopes. These require operational measurements and cannot be inferred from package files alone.

A file corpus alone cannot measure peak memory, CPU/decompression time, request concurrency, WASI linear-memory growth, cache residency, or process-wide admission. Record those separately with reproducible benchmark/load-test methodology. Keep provenance (release/tag, commit, platform, workload source, measurement date, and tool version) alongside each collected report.

## Current evidence boundary

The repository currently contains no published GitHub Releases, so there is not yet a published Neuron V1 release corpus to measure. CI preview artifacts are not substitutes for a supported-release corpus. A dedicated CI job tests the tool against small tracked fixtures. The release-validation job also measures the five current cross-platform CI release candidates and uploads a separate report artifact. Those CI candidates are useful build baselines, but they are not published releases or representative production workloads and must not be used alone to select production resource ceilings.

The first collection pass should use the actual supported release artifacts and representative workloads. Security, Architect, and Reviewer must approve the budget model, compatibility envelope, numeric defaults, and failure semantics before runtime limit enforcement is introduced.
