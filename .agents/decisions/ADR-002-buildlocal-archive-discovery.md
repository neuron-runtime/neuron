# ADR-002: BuildLocal Must Discover Archive-Only Version Directories

## Status

Accepted — `BuildLocal` now discovers version directories that ship only a canonical package archive (no `runtime.json`), consistent with the registry's `DiscoverVersion` function which already supports this layout.

## Context

The `BuildLocal` command in `application/internal/runtimectl/build.go` materializes every capability runtime under the catalog's local roots into the store. Its discovery pipeline walks each root and finds version directories from which capability runtimes are built and installed.

The current discovery flow:

1. `BuildLocal` calls `collectLocalJobs(c.Roots())` (`build.go:84`)
2. `collectLocalJobs` walks each root and calls `findLocalManifests(root)` (`build.go:288`) to find all `runtime.json` files
3. For each `runtime.json` found, it derives the `(type, version)` pair from the directory path (`build.go:263-268`)
4. It then calls `local.DiscoverVersion(root, typ, version)` (`build.go:276`) to produce a `VersionSpec`

The problem: `findLocalManifests` (`build.go:288-298`) only returns paths ending in `runtime.json`:

```go
func findLocalManifests(root string) []string {
	var out []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Name() != capabilityrt.ManifestFile {
			return nil
		}
		out = append(out, path)
		return nil
	})
	return out
}
```

Version directories that ship only a canonical package archive (no `runtime.json`) are never visited, so their `(type, version)` is never derived and `DiscoverVersion` is never called for them. This means `neuron build` silently skips archive-only capability runtimes, even though the registry's `DiscoverVersion` function (`application/capabilityruntime/source/local/registry.go:71`) already supports archive-only directories — it checks for `runtime.json` first, and if absent, falls back to the archive payload via `archivePayload`.

**Directory layout** (mirrors the installed store, minus `install.json`):

```
<root/github/read/1.2.0/
    runtime.json                ← optional
    github-read-linux-amd64     ← optional platform archive
```

A version directory with an archive but no `runtime.json` is valid and installable, but it is invisible to `BuildLocal`.

## Decision

**`collectLocalJobs` in `application/internal/runtimectl/build.go` is revised to also discover version directories that ship a canonical package archive but no `runtime.json`. After processing all `runtime.json` manifests, the function scans each root for archive-only version directories, derives their `(type, version)` from the path, and calls `local.DiscoverVersion` just as it does for manifest-found directories.**

### Minimal correct change

**File: `application/internal/runtimectl/build.go`** — `collectLocalJobs` function, after the existing manifest loop (after line 281).

**Before:** The function only processed version directories that had a `runtime.json` manifest, found via `findLocalManifests`.

**After:** The function also processes archive-only version directories. A new helper `findLocalArchiveDirs` walks the root and finds version directories that have a canonical package archive (`.tar.gz` suffix or exact `PackageArchiveName` match) but no `runtime.json`. For each such directory, the `(type, version)` is derived from the path and `local.DiscoverVersion` is called, which sets `spec.Artifact` to the archive path and returns successfully.

```go
// findLocalArchiveDirs walks root and returns every version directory
// that ships a canonical package archive but no runtime.json.
func findLocalArchiveDirs(root string) []string {
	var out []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			return nil
		}
		// Skip the root itself
		if path == root {
			return nil
		}
		// Check if this dir has a runtime.json — if so, it's already handled
		// by findLocalManifests, so skip it here.
		hasManifest := false
		entries := []os.DirEntry{}
		if readErr := os.ReadDir(path); readErr == nil {
			entries = readDir
		}
		for _, e := range entries {
			if e.Name() == capabilityrt.ManifestFile {
				hasManifest = true
				break
			}
		}
		if hasManifest {
			return nil // already handled by findLocalManifests
		}
		// Check if this dir has a canonical package archive.
		hasArchive := false
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), capabilityrt.PackageArchiveSuffix) {
				hasArchive = true
				break
			}
		}
		if hasArchive {
			out = append(out, path)
			return filepath.SkipDir // don't walk into this dir further
		}
		return nil
	})
	return out
}
```

Then in `collectLocalJobs`, after the existing manifest loop:

```go
// Also discover archive-only version directories.
archiveDirs := findLocalArchiveDirs(root)
for _, adir := range archiveDirs {
	rel, err := filepath.Rel(root, adir)
	if err != nil {
		return nil, err
	}
	segments := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
	if len(segments) < 2 {
		continue
	}
	version := segments[len(segments)-1]
	typ := strings.Join(segments[:len(segments)-1], ":")

	key := typ + "@" + version
	if seen[key] {
		continue
	}
	seen[key] = true

	spec, err := local.DiscoverVersion(root, typ, version)
	if err != nil {
		return nil, fmt.Errorf("discover capability runtime %s@%s: %w", typ, version, err)
	}
	jobs = append(jobs, localJob{root: root, spec: spec})
}
```

### Callers of the discovery function and effects

The `collectLocalJobs` function is called from `BuildLocal` (`build.go:89`). Its output (the `jobs` slice) is processed by `ensureLocalCapabilityRuntime` (`build.go:128`) for each capability runtime. The effect of adding archive-only discovery is:

- **Newly discovered archive-only runtimes** will be built (if build command exists) or installed from their archive payload, following the same pipeline as manifest-found runtimes.
- **No change** for runtimes that already have `runtime.json` — their discovery path is unchanged.
- **Downstream behavior** is governed by the existing `ensureLocalCapabilityRuntime` logic: if a build command is declared in the manifest, it runs; if not, the archive payload is used directly.

### Failure behaviours

| Scenario | Behaviour |
|---|---|
| **Archive-only dir with a corrupt inner manifest** | `DiscoverVersion` sets `spec.Artifact` to the archive path. The inner manifest is reconciled at install time (per registry.go comment), so a corrupt inner manifest does not prevent discovery. Installation may fail if the archive is untrustworthy, but that is an install-time concern, not a discovery concern. |
| **Archive-only dir whose declared identity disagrees with its path** | e.g., dir named `github:read/1.0.0` but the archive declares `type: github:write`. `DiscoverVersion` returns a `VersionSpec` with `Type: "github:read"` and `Version: "1.0.0"` derived from the path, and `Artifact` set to the archive. The identity disagreement is handled at install/time of resolution, not at discovery. |
| **Both archive and runtime.json present with conflicting identity** | `DiscoverVersion` (`registry.go:82-94`) first checks for `runtime.json`. If present, it is used (including `BuildCommand`, `Artifact.Path`, etc.). The archive is only checked as a fallback when no `runtime.json` exists. Thus runtime.json takes priority, which is the existing intentional design. |

### Required tests

Add the following test to `application/internal/runtimectl/build_test.go` (or a new test file in the `runtimectl` package):

**Test: `TestBuildLocal_DiscoverArchiveOnlyVersion`**
- **Setup:** Create a temporary directory structure with an archive-only version dir: `<tmp>/github/read/1.0.0/capability-runtime-neuron.tar.gz` (no `runtime.json`). Ensure the directory path derives `typ: "github:read"` and `version: "1.0.0"`.
- **Execute:** Call `BuildLocal` with the root set to `tmp`.
- **Expect:** The build report includes one runtime entry for `github:read@1.0.0` with `Action: "installed"` (or `"built"` if a build command is present and `--force` is set).
- **Also test:** Archive-only dir alongside a `runtime.json` dir for the same `(type, version)` — the `runtime.json` version wins due to the `seen` key dedup in `collectLocalJobs`.

**Test: `TestBuildLocal_ArchiveDirWithRuntimeJsonPrefered`**
- **Setup:** Create a version dir with both `runtime.json` and an archive.
- **Execute:** Call `BuildLocal` with the root set to the parent.
- **Expect:** The `runtime.json` version is discovered first (due to `findLocalManifests` running before `findLocalArchiveDirs`), and the archive-only version is skipped as a duplicate.

**Test: `TestFindLocalArchiveDirs_Basic`** (direct test of the helper)
- **Setup:** A temp dir with structure `<tmp>/github/read/1.0.0/archive.tar.gz` (no `runtime.json`).
- **Execute:** Call `findLocalArchiveDirs(tmp)`.
- **Expect:** Returns one entry pointing to `<tmp>/github/read/1.0.0`.

### Compatibility and Migration Notes

- **No breaking change** to public APIs. The `BuildLocal` function signature and `BuildReport` type are unchanged.
- **Existing behavior preserved** for all runtimes that have `runtime.json`. The new code only adds discovery for previously invisible archive-only directories.
- **Catalog ordering**: Since `findLocalManifests` runs first and populates the `seen` map, archive-only directories with the same `(type, version)` are silently deduplicated. If both exist, the `runtime.json` version takes precedence, which is consistent with the existing priority in `DiscoverVersion`.

### Verification

Run the existing `scripts/script.sh` validation to ensure no regressions. The new helper `findLocalArchiveDirs` is unexported and its behavior is exercised through `collectLocalJobs`'s integration with `BuildLocal`.

## Coordinator amendment (Review 2) — the code sketch above does not compile and has a path bug

Two objective defects in the sketch. Do not copy it.

1. `entries = readDir` references an undefined identifier. It must be
   `entries, _ = os.ReadDir(path)` (or `os.ReadDir` result assigned directly).
2. The `(type, version)` derivation is wrong for directory paths. The existing loop derives from a
   **file** path (`.../1.0.0/runtime.json`) and therefore applies `filepath.Dir(rel)` before
   splitting. The new loop's `adir` is already the version directory, so
   `filepath.Dir(rel)` drops the version segment: for `acme/echo/1.0.0` it yields
   segments `["acme","echo"]`, `version="echo"`, `typ="acme"`.

Normative implementation shape (single authoritative derivation):

- Introduce one helper that maps a version directory to `(typ, version)`:
  split `filepath.ToSlash(effectivePath)` where `effectivePath` is the version directory relative to
  the root, i.e. `["acme","echo","1.0.0"]` → `typ="acme:echo"`, `version="1.0.0"`; require
  `len(segments) >= 2`.
- The existing manifest loop must use the same helper on `filepath.Dir(rel)` so there is exactly one
  implementation of the derivation rule.
- Discovery directory set = every directory at depth >= 2 that contains `runtime.json` **or** a
  file whose name ends in `capabilityrt.PackageArchiveSuffix`. Deduplicate by `typ@version` with the
  existing `seen` map, manifest-discovered entries first (matching `DiscoverVersion`'s manifest
  priority).
- Do not add `findLocalArchiveDirs` as a second walk that duplicates the typ/version logic.

Also: `BuildLocal` takes `BuildOptions` (`build.go:84`); tests must call it the way
`build_test.go` already does, not with an ad-hoc signature.

Failure behaviour to pin in tests: an archive-only directory whose archive is not a valid gzip/tar
must make the build fail with an error naming the runtime, not be silently skipped.