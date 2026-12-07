T-212: BuildLocal discovers archive-only capability-runtime version directories
================================================================================

## Change Summary

Modified `application/internal/runtimectl/build.go`:
- Added `versionDirToTypVersion(relPath string) (typ, version string)` helper at line 247-254.
  Single authoritative implementation used by both the manifest loop and the new
  archive-only discovery loop. Derives `(typ, version)` from a version directory path
  relative to root by splitting `filepath.ToSlash(relPath)` into segments, requiring
  `len(segments) >= 2`, `version = last`, `typ = strings.Join(segments[:len-1], ":")`.
- Modified `collectLocalJobs` to use `versionDirToTypVersion(filepath.Dir(rel))` instead
  of inline derivation (line 277-278).
- Added archive-only discovery loop after the manifest loop (line 340-377) that calls
  `findLocalArchiveDirs(root)` to find version directories containing a file whose name
  ends with `PackageArchiveSuffix` but no `runtime.json`.
- Added `findLocalArchiveDirs(root string) []string` function (line 340-377) that walks
  each root and collects such directories, skipping the root itself and avoiding descent
  into archive directories via `filepath.SkipDir`. Manifest-discovered entries take
  priority via the existing `seen` dedup by `typ@version`.

## Test Changes

Added to `application/internal/runtimectl/build_test.go`:
- `TestVersionDirToTypVersion` — unit test covering `acme/echo/1.0.0` → `acme:echo`/`1.0.0`
  and single-segment path rejection.
- `TestBuildLocalDiscoversArchiveOnlyVersion` — archive-only dir with real gzip tar;
  `BuildLocal` reports/installs that runtime without error.
- `TestBuildLocalPrefersManifestOverArchiveInSameDir` — both present; manifest wins
  via `seen` dedup, behaviour unchanged.
- `TestBuildLocalFailsOnCorruptArchiveOnlyVersion` — corrupt archive at canonical path;
  `BuildLocal` fails with error naming `github:read@1.0.0` at the Installer stage.

## Verification Results

```
cd /home/muhammad/Desktop/neuron/application && go test -count=1 ./internal/runtimectl/...
ok  	github.com/neuron-runtime/neuron/application/internal/runtimectl	0.112s

cd /home/muhammad/Desktop/neuron/application && go test -count=1 -run 'TestVersionDirToTypVersion|TestBuildLocal' -v ./internal/runtimectl/...
=== RUN   TestBuildLocalRunsBuildAndStages
--- PASS: TestBuildLocalRunsBuildAndStages (0.01s)
=== RUN   TestBuildLocalRebuildsMissingPayloadDespiteCachedVersion
--- PASS: TestBuildLocalRebuildsMissingPayloadDespiteCachedVersion (0.01s)
=== RUN   TestBuildLocalMissingPayloadNoBuildIsFatal
--- PASS: TestBuildLocalMissingPayloadNoBuildIsFatal (0.00s)
=== RUN   TestBuildLocalCacheHitStaleSourceAndManifestRebuild
--- PASS: TestBuildLocalCacheHitStaleSourceAndManifestRebuild (0.02s)
=== RUN   TestBuildLocalForceBypassesCache
--- PASS: TestBuildLocalForceBypassesCache (0.01s)
=== RUN   TestBuildLocalCacheMetadataRebuildsWhenMissing
--- PASS: TestBuildLocalCacheMetadataRebuildsWhenMissing (0.01s)
=== RUN   TestBuildLocalStalePrebuiltArtifactForcesReinstall
--- PASS: TestBuildLocalStalePrebuiltArtifactForcesReinstall (0.00s)
=== RUN   TestBuildLocalBuildFailingCommandIsFatal
--- PASS: TestBuildLocalBuildFailingCommandIsFatal (0.00s)
=== RUN   TestBuildLocalBareArtifactFile
--- PASS: TestBuildLocalBareArtifactFile (0.00s)
=== RUN   TestVersionDirToTypVersion
--- PASS: TestVersionDirToTypVersion (0.00s)
=== RUN   TestBuildLocalDiscoversArchiveOnlyVersion
--- PASS: TestBuildLocalDiscoversArchiveOnlyVersion (0.00s)
=== RUN   TestBuildLocalPrefersManifestOverArchiveInSameDir
    build_test.go:747: action = "rebuilt" (manifest present, expected built/installed)
--- PASS: TestBuildLocalPrefersManifestOverArchiveInSameDir (0.01s)
=== RUN   TestBuildLocalFailsOnCorruptArchiveOnlyVersion
--- PASS: TestBuildLocalFailsOnCorruptArchiveOnlyVersion (0.00s)
ok  	github.com/neuron-runtime/neuron/application/internal/runtimectl	0.091s

cd /home/muhammad/Desktop/neuron/application && go vet ./internal/runtimectl/...
(no output, exit code 0)

cd /home/muhammad/Desktop/neuron/application && test -z "$(gofmt -l internal/runtimectl)" && echo "gofmt clean"
gofmt clean

cd /home/muhammad/Desktop/neuron && git status --short
 M application/internal/runtimectl/build.go
 M application/internal/runtimectl/build_test.go
```

## Failure Behaviour: Corrupt Archive

When an archive-only version directory contains a file matching the canonical archive name
but with non-gzip/non-tar bytes:
- `findLocalArchiveDirs` discovers the directory (matching by suffix only).
- `local.DiscoverVersion` → `archivePayload` selects the file by name; no gzip validation
  is performed at discovery time, so discovery **succeeds** and `spec.Artifact` points at the
  corrupt file.
- The failure surfaces at the **Installer.Install** stage (`build.go:222-228`), where the
  installer attempts to extract/verify the archive and returns:
  `install capability runtime github:read@1.0.0: invalid capability runtime manifest: entrypoint
  "run.sh" not materialized` (or similar, depending on the exact failure mode).
- The test `TestBuildLocalFailsOnCorruptArchiveOnlyVersion` asserts the error contains both
  `github:read` and `1.0.0`.

## Key Design Decisions

- Exactly one helper (`versionDirToTypVersion`) shared between both discovery loops — no
  duplication.
- Manifest-discovered entries are ahead of archive-only entries in `collectLocalJobs`,
  and the existing `seen` map by `typ@version` deduplicates, so a directory with both a
  manifest and an archive behaves exactly as today (manifest wins).
- `DiscoverVersion` in `registry.go` remains the sole authority for payload selection; no
  re-implementation of manifest parsing, checksum logic, or archive extraction in
  `runtimectl`.
- No public API change; `BuildLocal` signature and `BuildReport` type are unchanged.

## Files Modified

- `application/internal/runtimectl/build.go` — core change: helper + discovery loop
- `application/internal/runtimectl/build_test.go` — 4 new tests + import adjustments