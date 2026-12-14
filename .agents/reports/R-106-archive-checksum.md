# R-106 — Local archive/raw checksum semantics and gaps

Agent: explore (read-only).

## Semantics

- Local registry payload selection: canonical archive -> manifest `artifact.path` -> platform
  artifact (`application/capabilityruntime/source/local/registry.go:64-119`).
- Archive selected: checksum is digest of archive bytes (`registry.go:278-295`; test
  `TestPackageArchiveUsesArchiveChecksum`, `registry_test.go:130-210`).
- Raw selected: checksum is manifest platform SHA-256 (`registry.go:296-303`).
- Installer verifies downloaded file against non-empty `pkg.Artifact.SHA256`; SHA256SUMS is
  GitHub-only (`application/capabilityruntime/installer.go:233-255`).
- Hardened extractor rejects dot segments, traversal, symlinks, non-regular entries
  (`application/internal/artifact/archive.go:216-230`).
- `build.sh` computes platform checksums, removes exact-name archives, writes root-level
  canonical tar.gz (`examples/capability-runtimes/build.sh:39-96`).
- `Verify` requires canonical archive name and platform digests
  (`application/capabilityruntime/verify.go:95-124`).

## Gaps

- No registry test for raw platform artifact SHA-256 selection.
- No test for archive digest read error / corrupted archive at install boundary.
- No repeated-build/stale-archive regression; suffix fallback selection is order-dependent
  (`registry.go:309-327`).
- `BuildLocal` discovers only `runtime.json`; archive-only version dirs supported by
  `DiscoverVersion` are invisible to `BuildLocal` (`application/internal/runtimectl/build.go:245-295`).
- Extractor has no `./foo`-prefixed entry test.
- Installer raw-path checksum mismatch untested for local packages.

## Defect found

- `ExtractTarGz` double-opens the destination root and leaks the second handle (and does a
  redundant stat/mkdir) after `root = os.OpenRoot(dst)` at
  `application/internal/artifact/archive.go:76-80,148-158`.

## Proposed tests

- raw artifact uses manifest platform checksum; missing platform key -> empty checksum.
- archive preferred over raw; digest read error surfaces.
- exact archive name preferred over suffix fallback; ambiguous fallback pinned.
- install fails on corrupted archive / wrong raw checksum.
- repeated pack/build replaces stale archive and digest tracks bytes.
- extractor rejects `./` entries.
- fix the `ExtractTarGz` handle leak with a regression test.
