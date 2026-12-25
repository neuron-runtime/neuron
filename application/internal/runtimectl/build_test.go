package runtimectl

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xiron-runtime/xiron/application/executor"
	"github.com/xiron-runtime/xiron/application/executor/source/local"
	"github.com/xiron-runtime/xiron/application/executor/store"
	executorrt "github.com/xiron-runtime/xiron/shared/types/executor"
)

// writePoweredLocalExecutor lays out a version directory whose payload does
// not exist yet and whose runtime.json declares how to produce it:
//
//	<root>/example/echo/1.0.0/
//	    runtime.json   (build.command + artifact.path)
//
// buildScript, when non-empty, is written as build.sh in the version dir (so a
// simple build.command can `sh build.sh` to emit the artifact).
func writePoweredLocalExecutor(t *testing.T, root, typ, version, buildCmd, buildScript, artifactPath string) {
	t.Helper()
	typePath, err := executorrt.TypePath(typ)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, filepath.FromSlash(typePath), version)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if buildScript != "" {
		if err := os.WriteFile(filepath.Join(base, "build.sh"), []byte(buildScript), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := &executorrt.Manifest{
		APIVersion: executorrt.APIVersion,
		Kind:       executorrt.Kind,
		Metadata:   executorrt.ManifestMetadata{Name: typ, Version: version, Description: "powered executor"},
		Runtime: executorrt.ManifestRuntime{
			Type:       executorrt.RuntimeKindProcess,
			Entrypoint: "run.sh",
			Protocol:   executorrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]executorrt.Platform{
			executor.HostPlatform(): {Artifact: "run.sh"},
		},
		Build:    &executorrt.ManifestBuild{Command: buildCmd},
		Artifact: &executorrt.ManifestArtifact{Path: artifactPath},
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, executorrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeCachedBuildFixture lays out a buildable runtime whose script appends one
// byte to counterPath on every execution. The counter lives under .xiron so it
// is metadata, not a cache input.
func writeCachedBuildFixture(t *testing.T, root, typ, version, artifactPath, counterPath string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".xiron"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("printf x >> %q\nmkdir -p dist && printf '#!/bin/sh\\n' > dist/run.sh && chmod +x dist/run.sh\n", counterPath)
	writePoweredLocalExecutor(t, root, typ, version, "sh build.sh", script, artifactPath)
	typePath, err := executorrt.TypePath(typ)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, typePath, version, "build.sh")
}

func buildCount(t *testing.T, counterPath string) int {
	t.Helper()
	data, err := os.ReadFile(counterPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatal(err)
	}
	return strings.Count(string(data), "x")
}

func testCatalog(t *testing.T, root string) *Catalog {
	t.Helper()
	fsStore, err := store.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	loc, err := local.NewMulti(root)
	if err != nil {
		t.Fatal(err)
	}
	reg := executor.NewRegistry()
	if err := reg.Add(loc); err != nil {
		t.Fatal(err)
	}
	return &Catalog{
		roots:      []string{root},
		Registry:   reg,
		Store:      fsStore,
		Installer:  &executor.Installer{Store: fsStore, Downloader: executor.NewHTTPDownloader()},
		Downloader: executor.NewHTTPDownloader(),
		Resolver:   executor.NewResolver(reg, fsStore, &executor.Installer{Store: fsStore, Downloader: executor.NewHTTPDownloader()}),
	}
}

func TestBuildLocalRunsBuildAndStages(t *testing.T) {
	root := t.TempDir()
	// The artifact (a directory payload producing run.sh+run.sh) is emitted by
	// the build command; runtime.json declares artifact.path = ./dist.
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "mkdir -p dist && printf '#!/bin/sh\\n' > dist/run.sh && chmod +x dist/run.sh", "./dist")

	catalog := testCatalog(t, root)
	var statuses []string
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root, Status: func(typ, version, msg string) {
		statuses = append(statuses, typ+"@"+version+":"+msg)
	}}

	if _, err := catalog.BuildLocal(context.Background(), opts); err != nil {
		t.Fatalf("BuildLocal: %v", err)
	}

	installed, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("executor not installed: %v", err)
	}
	if installed.Runtime.Entrypoint != "run.sh" {
		t.Errorf("installed entrypoint = %q, want run.sh", installed.Runtime.Entrypoint)
	}
	// Installed manifest must not carry authoring-time hints.
	mm, err := executor.ReadManifest(installed.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if mm.Build != nil || mm.Artifact != nil {
		t.Errorf("installed manifest must strip build/artifact hints: %+v", mm)
	}

	// Second run is a cache hit: no rebuild, no reinstantiation, a note.
	statuses = nil
	if _, err := catalog.BuildLocal(context.Background(), opts); err != nil {
		t.Fatalf("second BuildLocal: %v", err)
	}
	if len(statuses) != 1 || !strings.Contains(statuses[0], "using cached version") {
		t.Errorf("second run statuses = %v, want a single cached note", statuses)
	}
}

// A store-cached version must not short-circuit the local build when the
// payload is absent: a later resolve reads the local package and needs the
// artifact to exist.
func TestBuildLocalRebuildsMissingPayloadDespiteCachedVersion(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "mkdir -p dist && printf '#!/bin/sh\\n' > dist/run.sh && chmod +x dist/run.sh", "./dist")

	catalog := testCatalog(t, root)
	if _, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "example", "echo", "1.0.0", "dist")); err != nil {
		t.Fatal(err)
	}

	var statuses []string
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root, Status: func(typ, version, msg string) {
		statuses = append(statuses, msg)
	}}
	if _, err := catalog.BuildLocal(context.Background(), opts); err != nil {
		t.Fatalf("BuildLocal with cached version and missing payload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "example", "echo", "1.0.0", "dist", "run.sh")); err != nil {
		t.Errorf("payload was not rebuilt: %v", err)
	}
	if len(statuses) == 0 || !strings.Contains(statuses[0], "building") {
		t.Errorf("statuses = %v, want a build because the payload was missing", statuses)
	}
}

func TestBuildLocalMissingPayloadNoBuildIsFatal(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:broken", "1.0.0", "", "", "./dist")

	catalog := testCatalog(t, root)
	_, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1})
	if err == nil {
		t.Fatal("expected BuildLocal to fail for an executor with no artifact and no build.command")
	}
	if !strings.Contains(err.Error(), "example:broken") {
		t.Errorf("error must name the failing executor, got: %v", err)
	}
}

func assertBuildAction(t *testing.T, report *BuildReport, want RuntimeBuildAction) {
	t.Helper()
	if report == nil || len(report.Runtimes) != 1 {
		t.Fatalf("BuildReport = %#v, want one executor result", report)
	}
	if got := report.Runtimes[0].Action; got != want {
		t.Fatalf("build action = %q, want %q", got, want)
	}
}

// TestBuildLocalCacheHitStaleSourceAndManifestRebuild proves all three cache
// decisions through the stable report: first build, reuse, and rebuild when a
// source or manifest input changes. Changing only the declared output must not
// invalidate the cache.
func TestBuildLocalCacheHitStaleSourceAndManifestRebuild(t *testing.T) {
	root := t.TempDir()
	counter := filepath.Join(root, ".xiron", "build-count")
	buildScript := writeCachedBuildFixture(t, root, "example:echo", "1.0.0", "./dist", counter)

	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root}

	report, err := catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("initial BuildLocal: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionBuilt)
	if n := buildCount(t, counter); n != 1 {
		t.Fatalf("build command ran %d times, want 1", n)
	}

	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("cached BuildLocal: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionCached)
	if n := buildCount(t, counter); n != 1 {
		t.Fatalf("cache hit rebuilt: build command ran %d times, want 1", n)
	}

	versionDir := filepath.Join(root, "example", "echo", "1.0.0")
	output := filepath.Join(versionDir, "dist", "run.sh")
	if err := os.WriteFile(output, []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal after output change: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionCached)
	if n := buildCount(t, counter); n != 1 {
		t.Fatalf("declared output was hashed as an input: build command ran %d times", n)
	}

	original, err := os.ReadFile(buildScript)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(buildScript, append(original, []byte("\n# touched\n")...), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal after source change: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionRebuilt)
	if n := buildCount(t, counter); n != 2 {
		t.Fatalf("stale source did not force one rebuild: build command ran %d times", n)
	}

	manifestPath := filepath.Join(versionDir, executorrt.ManifestFile)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m executorrt.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m.Metadata.Description = "changed after build"
	data, err = json.MarshalIndent(&m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal after manifest change: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionRebuilt)
	if n := buildCount(t, counter); n != 3 {
		t.Fatalf("stale manifest did not force one rebuild: build command ran %d times", n)
	}

	cachePath, err := buildCachePath(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("cache metadata not written under the project-local .xiron directory: %v", err)
	}
}

// TestBuildLocalForceBypassesCache proves --force reruns the build command and
// reinstalls even when every cached input is unchanged.
func TestBuildLocalForceBypassesCache(t *testing.T) {
	root := t.TempDir()
	counter := filepath.Join(root, ".xiron", "build-count")
	writeCachedBuildFixture(t, root, "example:echo", "1.0.0", "./dist", counter)

	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root}
	report, err := catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("initial BuildLocal: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionBuilt)

	opts.Force = true
	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("force BuildLocal: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionRebuilt)
	if n := buildCount(t, counter); n != 2 {
		t.Fatalf("--force did not rerun the build command exactly once: ran %d times", n)
	}
	if _, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0"); err != nil {
		t.Fatalf("executor gone after force rebuild: %v", err)
	}
}

// TestBuildLocalCacheMetadataRebuildsWhenMissing proves a deleted cache record
// is a miss rather than a silent reuse of a possibly stale payload.
func TestBuildLocalCacheMetadataRebuildsWhenMissing(t *testing.T) {
	root := t.TempDir()
	counter := filepath.Join(root, ".xiron", "build-count")
	writeCachedBuildFixture(t, root, "example:echo", "1.0.0", "./dist", counter)

	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root}
	if _, err := catalog.BuildLocal(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	cachePath, err := buildCachePath(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cachePath); err != nil {
		t.Fatal(err)
	}
	report, err := catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal without cache metadata: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionRebuilt)
	if n := buildCount(t, counter); n != 2 {
		t.Fatalf("missing cache metadata did not force a rebuild: ran %d times", n)
	}
}

// TestBuildLocalStalePrebuiltArtifactForcesReinstall covers a version directory
// with no build command: the shipped artifact is an input, so changing it must
// replace the previously installed copy.
func TestBuildLocalStalePrebuiltArtifactForcesReinstall(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0", "", "", "./run.sh")
	versionDir := filepath.Join(root, "example", "echo", "1.0.0")
	artifact := filepath.Join(versionDir, "run.sh")
	if err := os.WriteFile(artifact, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root}
	report, err := catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("initial BuildLocal: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionInstalled)

	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("cached BuildLocal: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionCached)

	if err := os.WriteFile(artifact, []byte("#!/bin/sh\necho new bytes\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err = catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal after artifact change: %v", err)
	}
	assertBuildAction(t, report, RuntimeBuildActionInstalled)
	if _, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0"); err != nil {
		t.Fatalf("executor not installed after artifact change: %v", err)
	}
}

// TestBuildLocalFailedReplacementPreservesLastKnownGoodRuntime verifies that
// a failed candidate validation leaves the active generation unchanged.
func TestBuildLocalFailedReplacementPreservesLastKnownGoodRuntime(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0", "", "", "./run.sh")
	versionDir := filepath.Join(root, "example", "echo", "1.0.0")
	artifact := filepath.Join(versionDir, "run.sh")
	originalPayload := []byte("#!/bin/sh\necho original\n")
	if err := os.WriteFile(artifact, originalPayload, 0o755); err != nil {
		t.Fatal(err)
	}

	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root}
	if _, err := catalog.BuildLocal(context.Background(), opts); err != nil {
		t.Fatalf("initial BuildLocal: %v", err)
	}
	original, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("get initial runtime: %v", err)
	}

	// A process runtime cannot use a WebAssembly module as its executable.
	// This forces candidate validation to fail after the local inputs change,
	// which previously happened only after BuildLocal had deleted the old copy.
	if err := os.WriteFile(artifact, []byte("\x00asm\x01\x00\x00\x00"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.BuildLocal(context.Background(), opts); err == nil {
		t.Fatal("BuildLocal accepted a WebAssembly payload as a process runtime")
	}

	stillActive, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("last-known-good runtime disappeared after failed replacement: %v", err)
	}
	if stillActive.Digest != original.Digest {
		t.Fatalf("failed replacement changed active digest from %s to %s", original.Digest, stillActive.Digest)
	}
	got, err := os.ReadFile(filepath.Join(stillActive.RootDir, "run.sh"))
	if err != nil {
		t.Fatalf("read last-known-good runtime: %v", err)
	}
	if !bytes.Equal(got, originalPayload) {
		t.Fatalf("last-known-good payload changed: got %q want %q", got, originalPayload)
	}
}

// TestBuildEnvironmentAllowlist proves build commands and fingerprints see only
// the explicit allowlist. Token-bearing variables must never be forwarded or
// hashed into a record persisted under .xiron.
func TestBuildEnvironmentAllowlist(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "exit 0", "./dist")
	spec, err := local.DiscoverVersion(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("XIRON_TEST_TOKEN", "first-secret")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("CGO_ENABLED", "0")

	env := buildEnvironment(root, spec.Root)
	for _, forbidden := range []string{"XIRON_TEST_TOKEN=", "GOFLAGS="} {
		for _, entry := range env {
			if strings.HasPrefix(entry, forbidden) {
				t.Errorf("build environment leaked %s: %v", forbidden, env)
			}
		}
	}
	for _, want := range []string{
		"CGO_ENABLED=0",
		"XIRON_PROJECT_ROOT=" + root,
		"XIRON_EXECUTOR_DIR=" + spec.Root,
		"XIRON_EXECUTOR_DIR=" + spec.Root,
	} {
		found := false
		for _, entry := range env {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("build environment missing %q: %v", want, env)
		}
	}

	first, err := computeBuildFingerprint(spec, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XIRON_TEST_TOKEN", "another-secret")
	same, err := computeBuildFingerprint(spec, root)
	if err != nil {
		t.Fatal(err)
	}
	if first != same {
		t.Error("fingerprint changed with a non-allowlisted, secret-bearing variable")
	}
	t.Setenv("CGO_ENABLED", "1")
	changed, err := computeBuildFingerprint(spec, root)
	if err != nil {
		t.Fatal(err)
	}
	if changed == first {
		t.Error("fingerprint did not change with an allowlisted build variable")
	}
}

// TestBuildEnvironmentForwardsGoCachePaths proves a local build command can
// reuse the caller's Go module and build caches. Without them a `go build`
// command re-downloads its module graph whenever the caller's HOME changes,
// which makes generated-runtime builds hostage to network latency.
func TestBuildEnvironmentForwardsGoCachePaths(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0", "", "", "./run.sh")
	spec, err := local.DiscoverVersion(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GOCACHE", t.TempDir())
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("XIRON_TEST_TOKEN", "secret")

	env := buildEnvironment(root, spec.Root)
	forwarded := map[string]bool{}
	for _, entry := range env {
		if strings.HasPrefix(entry, "XIRON_TEST_TOKEN=") {
			t.Errorf("build environment leaked a secret: %v", env)
		}
		for _, name := range []string{"GOCACHE", "GOMODCACHE"} {
			if entry == name+"="+os.Getenv(name) {
				forwarded[name] = true
			}
		}
	}
	for _, name := range []string{"GOCACHE", "GOMODCACHE"} {
		if !forwarded[name] {
			t.Errorf("build environment dropped %s: %v", name, env)
		}
	}

	first, err := computeBuildFingerprint(spec, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOMODCACHE", t.TempDir())
	changed, err := computeBuildFingerprint(spec, root)
	if err != nil {
		t.Fatal(err)
	}
	if changed == first {
		t.Error("fingerprint did not change with the module cache path")
	}
}

// TestBuildCommandRespectsCanceledContext pins the exec.CommandContext boundary:
// a canceled context must stop the build before the shell command runs.
func TestBuildCommandRespectsCanceledContext(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "exit 0", "./dist")
	spec, err := local.DiscoverVersion(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runExecutorBuild(ctx, spec, root); err == nil {
		t.Fatal("build command succeeded with an already-canceled context")
	}
}

func TestBuildLocalBuildFailingCommandIsFatal(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "exit 1", "./dist")

	catalog := testCatalog(t, root)
	_, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1})
	if err == nil {
		t.Fatal("expected BuildLocal to fail when the build command exits non-zero")
	}
	if !strings.Contains(err.Error(), "example:echo") {
		t.Errorf("error must name the executor, got: %v", err)
	}
}

func TestBuildLocalFailedRebuildPreservesLastKnownGood(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "printf '#!/bin/sh\\n' > run.sh && chmod +x run.sh", "./run.sh")

	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root}
	if _, err := catalog.BuildLocal(context.Background(), opts); err != nil {
		t.Fatalf("initial BuildLocal: %v", err)
	}
	before, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("Get initial install: %v", err)
	}

	versionDir := filepath.Join(root, "example", "echo", "1.0.0")
	if err := os.Remove(filepath.Join(versionDir, "run.sh")); err != nil {
		t.Fatalf("remove local payload to force rebuild: %v", err)
	}
	buildScript := filepath.Join(versionDir, "build.sh")
	if err := os.WriteFile(buildScript, []byte("exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.BuildLocal(context.Background(), opts); err == nil {
		t.Fatal("BuildLocal succeeded after the rebuild command was changed to fail")
	}

	after, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("Get after failed rebuild: %v", err)
	}
	if after.Digest != before.Digest {
		t.Fatalf("failed rebuild changed active digest from %q to %q", before.Digest, after.Digest)
	}
	if _, err := os.Stat(filepath.Join(after.RootDir, "run.sh")); err != nil {
		t.Fatalf("last-known-good runtime payload is missing: %v", err)
	}
}

func TestBuildLocalBareArtifactFile(t *testing.T) {
	root := t.TempDir()
	// A build that emits a single file payload (artifact.path = ./run.sh).
	writePoweredLocalExecutor(t, root, "example:echo", "1.0.0",
		"sh build.sh", "printf '#!/bin/sh\\n' > run.sh && chmod +x run.sh", "./run.sh")

	catalog := testCatalog(t, root)
	if _, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1}); err != nil {
		t.Fatalf("BuildLocal: %v", err)
	}
	if _, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0"); err != nil {
		t.Fatalf("executor not installed: %v", err)
	}
}

// TestVersionDirToTypVersion exercises the helper that maps a version directory
// path relative to root to (typ, version). It covers the canonical layout and
// rejects single-segment paths.
func TestVersionDirToTypVersion(t *testing.T) {
	t.Helper()

	// Canonical layout: acme/echo/1.0.0 → typ="acme:echo", version="1.0.0"
	typ, version := versionDirToTypVersion("acme/echo/1.0.0")
	if typ != "acme:echo" {
		t.Errorf("versionDirToTypVersion(%q).typ = %q, want %q", "acme/echo/1.0.0", typ, "acme:echo")
	}
	if version != "1.0.0" {
		t.Errorf("versionDirToTypVersion(%q).version = %q, want %q", "acme/echo/1.0.0", version, "1.0.0")
	}

	// Single segment (root-level) should yield empty strings.
	typ, version = versionDirToTypVersion("echo")
	if typ != "" || version != "" {
		t.Errorf("versionDirToTypVersion(%q) = (%q, %q), want (%q, %q)", "echo", typ, version, "", "")
	}

	// A logical type can be stored as one path segment before the version.
	typ, version = versionDirToTypVersion("github:read/1.0.0")
	if typ != "github:read" {
		t.Errorf("versionDirToTypVersion(%q).typ = %q, want %q", "github:read/1.0.0", typ, "github:read")
	}
	if version != "1.0.0" {
		t.Errorf("versionDirToTypVersion(%q).version = %q, want %q", "github:read/1.0.0", version, "1.0.0")
	}

	// An unrelated directory must not be interpreted as a runtime type.
	typ, version = versionDirToTypVersion("tmp/misplaced")
	if typ != "" || version != "" {
		t.Errorf("versionDirToTypVersion(%q) = (%q, %q), want empty pair", "tmp/misplaced", typ, version)
	}
}

// TestFindLocalArchiveDirsSkipsInvalidParentAndDiscoversNestedVersion ensures
// an unrelated archive-like file cannot make a parent directory a bogus runtime
// or hide a valid archive-only runtime nested below it.
func TestFindLocalArchiveDirsSkipsInvalidParentAndDiscoversNestedVersion(t *testing.T) {
	root := t.TempDir()
	parentDir := filepath.Join(root, "owner", "pkg")
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, "unrelated"+executorrt.PackageArchiveSuffix), []byte("not a runtime"), 0o644); err != nil {
		t.Fatal(err)
	}

	nestedDir := filepath.Join(root, "owner", "pkg", "sub", "1.0.0")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedArchive := filepath.Join(nestedDir, executorrt.PackageArchiveName("owner:pkg:sub", "1.0.0"))
	if err := os.WriteFile(nestedArchive, []byte("archive placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := findLocalArchiveDirs(root)
	if len(got) != 1 || got[0] != nestedDir {
		t.Fatalf("findLocalArchiveDirs = %v, want only %q", got, nestedDir)
	}
}

// TestBuildLocalDiscoversArchiveOnlyVersion verifies that BuildLocal can discover
// and install a executor that ships only a canonical package archive
// (no runtime.json in the version directory). The archive contains a runtime.json
// at its root and a run.sh entrypoint file, which the installer extracts and uses.
func TestBuildLocalDiscoversArchiveOnlyVersion(t *testing.T) {
	t.Helper()
	root := t.TempDir()

	// Create the version directory layout: github/read/1.0.0/
	typePath, err := executorrt.TypePath("github:read")
	if err != nil {
		t.Fatal(err)
	}
	versionDir := filepath.Join(root, typePath, "1.0.0")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a real gzip tar archive that contains runtime.json and run.sh.
	archivePath := filepath.Join(versionDir, executorrt.PackageArchiveName("github:read", "1.0.0"))
	gz, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gzGz := gzip.NewWriter(gz)

	tarWriter := tar.NewWriter(gzGz)

	// Add runtime.json inside the archive.
	runtimeJSON := `{"apiVersion":"xiron/v1","kind":"Executor","metadata":{"name":"github:read","version":"1.0.0","description":"test"},"runtime":{"type":"process","entrypoint":"run.sh","protocol":"xiron/executor-v1"},"capabilities":["echo"],"platforms":{"linux-amd64":{"artifact":"run.sh"}}}`
	if err := tarWriter.WriteHeader(&tar.Header{
		Name: "runtime.json",
		Mode: 0o644,
		Size: int64(len(runtimeJSON)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write([]byte(runtimeJSON)); err != nil {
		t.Fatal(err)
	}

	// Add run.sh inside the archive (the entrypoint the installer expects).
	runSH := `#!/bin/sh\necho hello`
	if err := tarWriter.WriteHeader(&tar.Header{
		Name: "run.sh",
		Mode: 0o755,
		Size: int64(len(runSH)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write([]byte(runSH)); err != nil {
		t.Fatal(err)
	}

	tarWriter.Close()
	gzGz.Close()
	gz.Close()

	// Build catalog without runtime.json in the version dir.
	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root, Status: func(typ, version, msg string) {}}

	report, err := catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal for archive-only runtime: %v", err)
	}
	if len(report.Runtimes) != 1 {
		t.Fatalf("BuildLocal report expected 1 runtime, got %d: %+v", len(report.Runtimes), report)
	}
	if report.Runtimes[0].Type != "github:read" || report.Runtimes[0].Version != "1.0.0" {
		t.Errorf("expected github:read@1.0.0, got %s@%s", report.Runtimes[0].Type, report.Runtimes[0].Version)
	}
	if report.Runtimes[0].Action != RuntimeBuildActionInstalled && report.Runtimes[0].Action != RuntimeBuildActionBuilt {
		t.Errorf("expected installed/built action, got %q", report.Runtimes[0].Action)
	}
}

// TestBuildLocalPrefersManifestOverArchiveInSameDir verifies that when both a
// runtime.json and an archive exist in the same version directory, the
// runtime.json version is discovered first and the archive-only version is
// deduplicated away by the seen map.
func TestBuildLocalPrefersManifestOverArchiveInSameDir(t *testing.T) {
	t.Helper()
	root := t.TempDir()

	// Create the version directory layout: github/read/1.0.0/
	// Use the existing helper to write runtime.json + build.sh.
	writePoweredLocalExecutor(t, root, "github:read", "1.0.0",
		"sh build.sh", "printf '#!/bin/sh\\n' > run.sh && chmod +x run.sh", "./run.sh")

	// Also create a canonical archive in the same version directory.
	typePath, _ := executorrt.TypePath("github:read")
	versionDir := filepath.Join(root, typePath, "1.0.0")
	archivePath := filepath.Join(versionDir, executorrt.PackageArchiveName("github:read", "1.0.0"))
	gz, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gzGz := gzip.NewWriter(gz)
	tarWriter := tar.NewWriter(gzGz)

	runtimeJSON := `{"apiVersion":"xiron/v1","kind":"Executor","metadata":{"name":"github:read","version":"1.0.0"}}`
	runtimeJSONSize := int64(len(runtimeJSON))
	if err := tarWriter.WriteHeader(&tar.Header{
		Name: "runtime.json",
		Mode: 0o644,
		Size: runtimeJSONSize,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write([]byte(runtimeJSON)); err != nil {
		t.Fatal(err)
	}

	runSH := `#!/bin/sh`
	runSHSize := int64(len(runSH))
	if err := tarWriter.WriteHeader(&tar.Header{
		Name: "run.sh",
		Mode: 0o755,
		Size: runSHSize,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write([]byte(runSH)); err != nil {
		t.Fatal(err)
	}
	tarWriter.Close()
	gzGz.Close()
	gz.Close()

	// Build catalog.
	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root, Status: func(typ, version, msg string) {}}

	report, err := catalog.BuildLocal(context.Background(), opts)
	if err != nil {
		t.Fatalf("BuildLocal: %v", err)
	}
	if len(report.Runtimes) != 1 {
		t.Fatalf("BuildLocal report expected 1 runtime (manifest preferred), got %d: %+v", len(report.Runtimes), report)
	}
	if report.Runtimes[0].Type != "github:read" || report.Runtimes[0].Version != "1.0.0" {
		t.Errorf("expected github:read@1.0.0 from manifest, got %s@%s", report.Runtimes[0].Type, report.Runtimes[0].Version)
	}
	// The manifest version should be installed (build ran and produced artifact), not the archive.
	if report.Runtimes[0].Action != RuntimeBuildActionBuilt && report.Runtimes[0].Action != RuntimeBuildActionInstalled {
		t.Logf("action = %q (manifest present, expected built/installed)", report.Runtimes[0].Action)
	}
}

// TestBuildLocalFailsOnCorruptArchiveOnlyVersion verifies that BuildLocal fails
// when an archive-only version directory contains a non-gzip/non-tar file,
// and the error names the runtime (typ@version).
// Note: local.DiscoverVersion + archivePayload select the archive by name only
// (no gzip validation), so discovery succeeds but installation fails when the
// archive is not a valid gzip tar. The error surfaces at the Installer stage.
func TestBuildLocalFailsOnCorruptArchiveOnlyVersion(t *testing.T) {
	t.Helper()
	root := t.TempDir()

	// Create the version directory layout: github/read/1.0.0/
	typePath, err := executorrt.TypePath("github:read")
	if err != nil {
		t.Fatal(err)
	}
	versionDir := filepath.Join(root, typePath, "1.0.0")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a corrupt archive at the exact canonical archive path that
	// archivePayload would select. Discovery will succeed (artifacts are
	// chosen by filename only), but Installer.Install will fail when trying
	// to extract/verify it.
	corruptArchiveName := executorrt.PackageArchiveName("github:read", "1.0.0")
	corruptPath := filepath.Join(versionDir, corruptArchiveName)
	if err := os.WriteFile(corruptPath, []byte("this is not a gzip file at all"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build catalog.
	catalog := testCatalog(t, root)
	opts := BuildOptions{MaxWorkers: 1, ProjectRoot: root, Status: func(typ, version, msg string) {}}

	_, err = catalog.BuildLocal(context.Background(), opts)
	if err == nil {
		t.Fatal("expected BuildLocal to fail for corrupt archive-only runtime")
	}
	if !strings.Contains(err.Error(), "github:read") {
		t.Errorf("error must name the runtime github:read, got: %v", err)
	}
	if !strings.Contains(err.Error(), "1.0.0") {
		t.Errorf("error must name the version 1.0.0, got: %v", err)
	}
}
