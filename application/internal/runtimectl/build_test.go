package runtimectl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/capabilityruntime/source/local"
	"github.com/neuron-runtime/neuron/application/capabilityruntime/store"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// writePoweredLocalCapabilityRuntime lays out a version directory whose payload does
// not exist yet and whose runtime.json declares how to produce it:
//
//	<root>/example/echo/1.0.0/
//	    runtime.json   (build.command + artifact.path)
//
// buildScript, when non-empty, is written as build.sh in the version dir (so a
// simple build.command can `sh build.sh` to emit the artifact).
func writePoweredLocalCapabilityRuntime(t *testing.T, root, typ, version, buildCmd, buildScript, artifactPath string) {
	t.Helper()
	typePath, err := capabilityrt.TypePath(typ)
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
	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: typ, Version: version, Description: "powered capability runtime"},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindProcess,
			Entrypoint: "run.sh",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityruntime.HostPlatform(): {Artifact: "run.sh"},
		},
		Build:    &capabilityrt.ManifestBuild{Command: buildCmd},
		Artifact: &capabilityrt.ManifestArtifact{Path: artifactPath},
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, capabilityrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeCachedBuildFixture lays out a buildable runtime whose script appends one
// byte to counterPath on every execution. The counter lives under .neuron so it
// is metadata, not a cache input.
func writeCachedBuildFixture(t *testing.T, root, typ, version, artifactPath, counterPath string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".neuron"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("printf x >> %q\nmkdir -p dist && printf '#!/bin/sh\\n' > dist/run.sh && chmod +x dist/run.sh\n", counterPath)
	writePoweredLocalCapabilityRuntime(t, root, typ, version, "sh build.sh", script, artifactPath)
	typePath, err := capabilityrt.TypePath(typ)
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
	reg := capabilityruntime.NewRegistry()
	if err := reg.Add(loc); err != nil {
		t.Fatal(err)
	}
	return &Catalog{
		roots:      []string{root},
		Registry:   reg,
		Store:      fsStore,
		Installer:  &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()},
		Downloader: capabilityruntime.NewHTTPDownloader(),
		Resolver:   capabilityruntime.NewResolver(reg, fsStore, &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}),
	}
}

func TestBuildLocalRunsBuildAndStages(t *testing.T) {
	root := t.TempDir()
	// The artifact (a directory payload producing run.sh+run.sh) is emitted by
	// the build command; runtime.json declares artifact.path = ./dist.
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0",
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
		t.Fatalf("capability runtime not installed: %v", err)
	}
	if installed.Runtime.Entrypoint != "run.sh" {
		t.Errorf("installed entrypoint = %q, want run.sh", installed.Runtime.Entrypoint)
	}
	// Installed manifest must not carry authoring-time hints.
	mm, err := capabilityruntime.ReadManifest(installed.ManifestPath)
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
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0",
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
	writePoweredLocalCapabilityRuntime(t, root, "example:broken", "1.0.0", "", "", "./dist")

	catalog := testCatalog(t, root)
	_, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1})
	if err == nil {
		t.Fatal("expected BuildLocal to fail for an capability runtime with no artifact and no build.command")
	}
	if !strings.Contains(err.Error(), "example:broken") {
		t.Errorf("error must name the failing capability runtime, got: %v", err)
	}
}

func assertBuildAction(t *testing.T, report *BuildReport, want RuntimeBuildAction) {
	t.Helper()
	if report == nil || len(report.Runtimes) != 1 {
		t.Fatalf("BuildReport = %#v, want one capability runtime result", report)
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
	counter := filepath.Join(root, ".neuron", "build-count")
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

	manifestPath := filepath.Join(versionDir, capabilityrt.ManifestFile)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m capabilityrt.Manifest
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
		t.Fatalf("cache metadata not written under the project-local .neuron directory: %v", err)
	}
}

// TestBuildLocalForceBypassesCache proves --force reruns the build command and
// reinstalls even when every cached input is unchanged.
func TestBuildLocalForceBypassesCache(t *testing.T) {
	root := t.TempDir()
	counter := filepath.Join(root, ".neuron", "build-count")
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
		t.Fatalf("capability runtime gone after force rebuild: %v", err)
	}
}

// TestBuildLocalCacheMetadataRebuildsWhenMissing proves a deleted cache record
// is a miss rather than a silent reuse of a possibly stale payload.
func TestBuildLocalCacheMetadataRebuildsWhenMissing(t *testing.T) {
	root := t.TempDir()
	counter := filepath.Join(root, ".neuron", "build-count")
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
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0", "", "", "./run.sh")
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
		t.Fatalf("capability runtime not installed after artifact change: %v", err)
	}
}

// TestBuildEnvironmentAllowlist proves build commands and fingerprints see only
// the explicit allowlist. Token-bearing variables must never be forwarded or
// hashed into a record persisted under .neuron.
func TestBuildEnvironmentAllowlist(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0",
		"sh build.sh", "exit 0", "./dist")
	spec, err := local.DiscoverVersion(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("NEURON_TEST_TOKEN", "first-secret")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("CGO_ENABLED", "0")

	env := buildEnvironment(root, spec.Root)
	for _, forbidden := range []string{"NEURON_TEST_TOKEN=", "GOFLAGS="} {
		for _, entry := range env {
			if strings.HasPrefix(entry, forbidden) {
				t.Errorf("build environment leaked %s: %v", forbidden, env)
			}
		}
	}
	for _, want := range []string{
		"CGO_ENABLED=0",
		"NEURON_PROJECT_ROOT=" + root,
		"NEURON_CAPABILITY_RUNTIME_DIR=" + spec.Root,
		"NEURON_EXECUTOR_DIR=" + spec.Root,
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
	t.Setenv("NEURON_TEST_TOKEN", "another-secret")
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
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0", "", "", "./run.sh")
	spec, err := local.DiscoverVersion(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GOCACHE", t.TempDir())
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("NEURON_TEST_TOKEN", "secret")

	env := buildEnvironment(root, spec.Root)
	forwarded := map[string]bool{}
	for _, entry := range env {
		if strings.HasPrefix(entry, "NEURON_TEST_TOKEN=") {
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
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0",
		"sh build.sh", "exit 0", "./dist")
	spec, err := local.DiscoverVersion(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runCapabilityRuntimeBuild(ctx, spec, root); err == nil {
		t.Fatal("build command succeeded with an already-canceled context")
	}
}

func TestBuildLocalBuildFailingCommandIsFatal(t *testing.T) {
	root := t.TempDir()
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0",
		"sh build.sh", "exit 1", "./dist")

	catalog := testCatalog(t, root)
	_, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1})
	if err == nil {
		t.Fatal("expected BuildLocal to fail when the build command exits non-zero")
	}
	if !strings.Contains(err.Error(), "example:echo") {
		t.Errorf("error must name the capability runtime, got: %v", err)
	}
}

func TestBuildLocalBareArtifactFile(t *testing.T) {
	root := t.TempDir()
	// A build that emits a single file payload (artifact.path = ./run.sh).
	writePoweredLocalCapabilityRuntime(t, root, "example:echo", "1.0.0",
		"sh build.sh", "printf '#!/bin/sh\\n' > run.sh && chmod +x run.sh", "./run.sh")

	catalog := testCatalog(t, root)
	if _, err := catalog.BuildLocal(context.Background(), BuildOptions{MaxWorkers: 1}); err != nil {
		t.Fatalf("BuildLocal: %v", err)
	}
	if _, err := catalog.Store.Get(context.Background(), "example:echo", "1.0.0"); err != nil {
		t.Fatalf("capability runtime not installed: %v", err)
	}
}
