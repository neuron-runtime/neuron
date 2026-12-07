package runtimectl

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/neuron-runtime/neuron/application/capabilityruntime/source/local"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// BuildOptions controls how BuildLocal materializes local capability runtimes.
type BuildOptions struct {
	// MaxWorkers bounds how many capability runtime build commands run concurrently.
	// Zero means one at a time (the safe default: builds share the project).
	MaxWorkers int

	// Force rebuilds every capability runtime even when its cached inputs are
	// unchanged, then reinstalls it from the freshly built payload.
	Force bool

	// ProjectRoot is exported to build commands as NEURON_PROJECT_ROOT so a
	// package can reference sibling source in its monorepo. It also locates the
	// project-local .neuron build cache; without it builds run uncached.
	ProjectRoot string

	// Status receives one line per capability runtime decision (cached / built /
	// installed / error). Used by the CLI to render aggregate progress.
	Status func(typ, version, message string)
}

// RuntimeBuildAction is the stable description of what BuildLocal did for one
// capability runtime. Status messages are human-facing; these values are for
// callers that need to assert cache behavior.
type RuntimeBuildAction string

const (
	// RuntimeBuildActionBuilt means build.command ran to produce a missing payload.
	RuntimeBuildActionBuilt RuntimeBuildAction = "built"
	// RuntimeBuildActionRebuilt means build.command ran because inputs changed or
	// --force was set.
	RuntimeBuildActionRebuilt RuntimeBuildAction = "rebuilt"
	// RuntimeBuildActionCached means an unchanged build and installed copy were reused.
	RuntimeBuildActionCached RuntimeBuildAction = "cached"
	// RuntimeBuildActionInstalled means a prebuilt payload was installed without a command.
	RuntimeBuildActionInstalled RuntimeBuildAction = "installed"
)

// RuntimeBuildResult is one capability runtime's outcome in a BuildReport.
type RuntimeBuildResult struct {
	Type    string             `json:"type"`
	Version string             `json:"version"`
	Action  RuntimeBuildAction `json:"action"`
}

// BuildReport is the stable, ordered outcome of BuildLocal. Entries follow the
// discovery order of the local roots, not completion order.
type BuildReport struct {
	Runtimes []RuntimeBuildResult `json:"runtimes"`
}

// localJob pairs a local search root with one discovered version directory.
type localJob struct {
	root string
	spec *local.VersionSpec
}

// BuildLocal materializes every capability runtime under the catalog's local roots into
// the store. A capability runtime whose build inputs changed (or whose payload is
// missing) runs build.command in its version directory and is reinstalled from the
// produced payload. Unchanged inputs reuse both the built artifact and the installed
// copy through the project-local .neuron cache. Force disables that reuse.
//
// A local capability runtime with neither an existing payload nor a build.command is a
// hard error naming the capability runtime; builds never silently skip a broken
// definition. Callers without a ProjectRoot run uncached with the original
// "build only when the payload is missing" behavior.
func (c *Catalog) BuildLocal(ctx context.Context, opts BuildOptions) (*BuildReport, error) {
	if opts.MaxWorkers < 1 {
		opts.MaxWorkers = 1
	}

	jobs, err := collectLocalJobs(c.Roots())
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return &BuildReport{}, nil
	}

	report := &BuildReport{Runtimes: make([]RuntimeBuildResult, len(jobs))}
	sem := make(chan struct{}, opts.MaxWorkers)
	var wg sync.WaitGroup
	mu := sync.Mutex{}
	var firstErr error

	for i, job := range jobs {
		wg.Add(1)
		go func(index int, job localJob) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			result, err := c.ensureLocalCapabilityRuntime(ctx, job, opts)
			report.Runtimes[index] = result
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				notifyStatus(opts.Status, job.spec.Type, job.spec.Version, "failed: "+err.Error())
			}
		}(i, job)
	}

	wg.Wait()
	return report, firstErr
}

// ensureLocalCapabilityRuntime makes sure job's version dir is buildable and installed.
func (c *Catalog) ensureLocalCapabilityRuntime(ctx context.Context, job localJob, opts BuildOptions) (RuntimeBuildResult, error) {
	spec := job.spec
	result := RuntimeBuildResult{Type: spec.Type, Version: spec.Version}

	cacheEnabled := opts.ProjectRoot != ""
	var fingerprint string
	cached := false
	if cacheEnabled {
		var err error
		fingerprint, err = computeBuildFingerprint(spec, opts.ProjectRoot)
		if err != nil {
			return result, err
		}
		path, err := buildCachePath(opts.ProjectRoot, spec.Type, spec.Version)
		if err != nil {
			return result, err
		}
		cached = readBuildCache(path, fingerprint)
	}

	// The local payload must exist even when the store already holds this
	// version: a later resolve reads the local package and materializes its
	// artifact, so a cached skip without a payload fails registration.
	payloadPresent := payloadExists(spec.Artifact)
	needsBuild := !payloadPresent || opts.Force || (cacheEnabled && !cached)
	built := false
	if needsBuild && spec.BuildCommand != "" {
		notifyStatus(opts.Status, spec.Type, spec.Version, "building")

		if err := runCapabilityRuntimeBuild(ctx, spec, opts.ProjectRoot); err != nil {
			return result, fmt.Errorf("build capability runtime %s@%s: %w", spec.Type, spec.Version, err)
		}

		// Re-discover: the build should have produced the payload. It may
		// legitimately change what payload is resolved (e.g. build emitted a
		// canonical archive when artifact.path pointed at a directory).
		red, err := local.DiscoverVersion(job.root, spec.Type, spec.Version)
		if err != nil {
			return result, fmt.Errorf("capability runtime %s@%s: after build.command the payload is unresolvable: %w", spec.Type, spec.Version, err)
		}
		spec = red
		built = true
	}

	if !payloadExists(spec.Artifact) {
		hint := fmt.Sprintf("artifact %q was not produced", spec.Artifact)
		if spec.Manifest != nil && spec.Manifest.Artifact != nil && spec.Manifest.Artifact.Path != "" {
			hint = fmt.Sprintf("artifact.path %q was not produced by the build command", spec.Manifest.Artifact.Path)
		}
		return result, fmt.Errorf("build capability runtime %s@%s: command ran but %s", spec.Type, spec.Version, hint)
	}

	// Only an unchanged cached build may reuse the installed copy. A rebuilt or
	// forced artifact must replace it, otherwise the stale store entry wins.
	if !opts.Force && !built && (cached || !cacheEnabled) {
		if installed, err := c.Store.Get(ctx, spec.Type, spec.Version); err == nil && installed != nil {
			notifyStatus(opts.Status, spec.Type, spec.Version, "using cached version")
			result.Action = RuntimeBuildActionCached
			return result, nil
		}
	}

	// A cache miss is explicit authorization to replace the installed copy:
	// the fingerprint says local inputs changed. The installer still verifies
	// the new package and computes its digest; removing the old immutable entry
	// here is what allows a changed prebuilt artifact to be installed instead
	// of failing with an integrity conflict.
	replaceInstalled := opts.Force || built || (cacheEnabled && !cached)
	if replaceInstalled {
		if err := c.Store.Remove(ctx, spec.Type, spec.Version); err != nil && !isStoreNotFound(err) {
			verb := "reinstall"
			if opts.Force {
				verb = "force-reinstall"
			}
			return result, fmt.Errorf("%s capability runtime %s@%s: %w", verb, spec.Type, spec.Version, err)
		}
	}

	pkg, err := local.PackageFromSpec(spec)
	if err != nil {
		return result, fmt.Errorf("resolve local capability runtime package %s@%s: %w", spec.Type, spec.Version, err)
	}
	installResult, err := c.Installer.Install(ctx, pkg)
	if err != nil {
		return result, fmt.Errorf("install capability runtime %s@%s: %w", spec.Type, spec.Version, err)
	}
	if installResult.AlreadyPresent {
		notifyStatus(opts.Status, spec.Type, spec.Version, "using cached version")
		result.Action = RuntimeBuildActionCached
	} else {
		notifyStatus(opts.Status, spec.Type, spec.Version, "installed")
		switch {
		case built && payloadPresent:
			result.Action = RuntimeBuildActionRebuilt
		case built:
			result.Action = RuntimeBuildActionBuilt
		default:
			result.Action = RuntimeBuildActionInstalled
		}
	}

	if cacheEnabled {
		// Fingerprint after the build so files generated by build.command are
		// included in the record that the next run compares against.
		finalFingerprint, err := computeBuildFingerprint(spec, opts.ProjectRoot)
		if err != nil {
			return result, err
		}
		path, err := buildCachePath(opts.ProjectRoot, spec.Type, spec.Version)
		if err != nil {
			return result, err
		}
		if err := writeBuildCache(path, finalFingerprint); err != nil {
			return result, fmt.Errorf("record capability runtime %s@%s build cache: %w", spec.Type, spec.Version, err)
		}
	}
	return result, nil
}

// versionDirToTypVersion maps a local version directory path to its logical
// (type, version) pair. A type must satisfy the capability-runtime type grammar,
// and the version must be a safe single path segment. Invalid or unrelated
// directories return empty strings so archive discovery can ignore them.
func versionDirToTypVersion(relPath string) (typ, version string) {
	segments := strings.Split(filepath.ToSlash(relPath), "/")
	if len(segments) < 2 {
		return "", ""
	}
	version = segments[len(segments)-1]
	typ = strings.Join(segments[:len(segments)-1], ":")
	if _, err := capabilityrt.TypePath(typ); err != nil {
		return "", ""
	}
	if err := capabilityrt.ValidatePathSegment(version); err != nil {
		return "", ""
	}
	return typ, version
}

// collectLocalJobs walks every local root for version directories and derives
// their logical (type, version) from the directory layout. Duplicate
// (type, version) pairs across roots collapse to the first root (implicit
// project root wins).
func collectLocalJobs(roots []string) ([]localJob, error) {
	var jobs []localJob
	seen := make(map[string]bool)

	for _, root := range roots {
		manifests := findLocalManifests(root)
		sort.Strings(manifests)
		for _, mpath := range manifests {
			rel, err := filepath.Rel(root, mpath)
			if err != nil {
				return nil, err
			}
			typ, version := versionDirToTypVersion(filepath.Dir(rel))
			if typ == "" {
				continue
			}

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

		// Also discover archive-only version directories — directories that
		// ship a canonical package archive but no runtime.json. These are
		// processed after the manifest loop so that manifest-discovered entries
		// take priority via the existing `seen` dedup by typ@version.
		archiveDirs := findLocalArchiveDirs(root)
		for _, adir := range archiveDirs {
			rel, err := filepath.Rel(root, adir)
			if err != nil {
				return nil, err
			}
			typ, version := versionDirToTypVersion(rel)
			if typ == "" {
				continue
			}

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
	}
	return jobs, nil
}

// findLocalManifests walks root and returns every runtime.json path that sits
// at least two directory levels deep (owner/.../version/runtime.json).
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

// findLocalArchiveDirs walks root and returns every valid version directory
// that ships a canonical package archive (a file whose name ends with
// PackageArchiveSuffix) but no runtime.json. Invalid parent directories are
// not pruned: a valid nested version directory may still exist beneath them.
// These directories are discovered after the manifest loop so that
// manifest-discovered entries take priority via the existing seen dedup.
func findLocalArchiveDirs(root string) []string {
	var out []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			return nil
		}
		// Skip the root itself and directories whose relative layout cannot
		// resolve to a valid capability runtime type/version pair.
		if path == root {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		if typ, version := versionDirToTypVersion(rel); typ == "" || version == "" {
			return nil
		}
		// Check if this dir has a runtime.json — if so, skip (already handled
		// by findLocalManifests in the manifest loop).
		hasManifest := false
		entries, readErr := os.ReadDir(path)
		if readErr == nil {
			for _, e := range entries {
				if e.Name() == capabilityrt.ManifestFile {
					hasManifest = true
					break
				}
			}
		}
		if hasManifest {
			return nil // already handled by findLocalManifests
		}
		// Check if this dir has a canonical package archive.
		hasArchive := false
		if readErr == nil {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), capabilityrt.PackageArchiveSuffix) {
					hasArchive = true
					break
				}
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

// payloadExists reports whether path names a file or directory on disk.
func payloadExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// runCapabilityRuntimeBuild executes the manifest build.command in the version
// directory through the platform shell. It receives only the allowlisted
// environment from buildEnvironment and remains bound to ctx for cancellation.
func runCapabilityRuntimeBuild(ctx context.Context, spec *local.VersionSpec, projectRoot string) error {
	full := spec.BuildCommand
	dir := spec.Root
	env := buildEnvironment(projectRoot, dir)

	var shell, flag string
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	} else {
		shell, flag = "/bin/sh", "-c"
	}

	c := exec.CommandContext(ctx, shell, flag, full)
	c.Dir = dir
	c.Env = env
	c.Stdout = os.Stderr
	c.Stderr = os.Stderr
	return c.Run()
}

// isStoreNotFound reports whether err is a store miss (delete of a missing
// capability runtime is treated as idempotent).
func isStoreNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), "not found")
}

func notifyStatus(fn func(string, string, string), typ, version, msg string) {
	if fn != nil {
		fn(typ, version, msg)
	}
}
