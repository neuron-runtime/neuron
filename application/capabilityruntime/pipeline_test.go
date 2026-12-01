package capabilityruntime_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/capabilityruntime/source/local"
	execstore "github.com/neuron-runtime/neuron/application/capabilityruntime/store"
	"github.com/neuron-runtime/neuron/application/internal/artifact"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// wasmMagicHeader is the byte prefix every WebAssembly module starts with.
var wasmMagicHeader = []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}

// writeWasmCapabilityRuntimePackage lays out a wasm capability runtime package in the local
// registry layout:
//
//	<root>/example/echo/1.0.0/runtime.json
//	<root>/example/echo/1.0.0/echo.wasm
func writeWasmCapabilityRuntimePackage(t *testing.T, root, typ, version string) string {
	t.Helper()

	split, err := capabilityrt.ParseType(typ)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, filepath.FromSlash(split.ToLocalPath()), version)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}

	wasmPath := filepath.Join(base, "echo.wasm")
	if err := os.WriteFile(wasmPath, wasmMagicHeader, 0o644); err != nil {
		t.Fatal(err)
	}

	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata: capabilityrt.ManifestMetadata{
			Name:        typ,
			Version:     version,
			Description: "test wasm capability runtime",
		},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindWasm,
			Entrypoint: "echo.wasm",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Features:     []string{"io.echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.PlatformWasm: {Artifact: "echo.wasm"},
		},
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, capabilityrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return base
}

// writePackageArchive wraps a set of root-level files (runtime.json plus the
// entrypoint) into the canonical <name>-<version>-capabilityruntime.neuron.tar.gz and
// returns the archive path. The archive lacks the standalone runtime.json in
// the version directory, mirroring a released GitHub package: the inner
// manifest is authoritative.
func writePackageArchive(t *testing.T, rootDir, typ, version string, files map[string][]byte) string {
	t.Helper()
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(rootDir, capabilityrt.PackageArchiveName(typ, version))

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return archivePath
}

// writePackageArchiveCapabilityRuntime writes a canonical package archive (no
// standalone runtime.json) for an capability runtime that ships both a wasm and a
// native artifact. entrypoint and payload follow runtimeKind.
func writePackageArchiveCapabilityRuntime(t *testing.T, rootDir, typ, version, runtimeKind string) string {
	t.Helper()
	entrypoint := "echo.wasm"
	files := map[string][]byte{capabilityrt.ManifestFile: nil}
	if runtimeKind == capabilityrt.RuntimeKindProcess {
		entrypoint = "capabilityruntime.sh"
		files["capabilityruntime.sh"] = []byte("#!/bin/sh\necho '{\"output\":{}}'\n")
	} else {
		files["echo.wasm"] = wasmMagicHeader
	}

	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata: capabilityrt.ManifestMetadata{
			Name:        typ,
			Version:     version,
			Description: "package archive capability runtime",
		},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       runtimeKind,
			Entrypoint: entrypoint,
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.PlatformWasm:   {Artifact: "echo.wasm"},
			capabilityrt.HostPlatform(): {Artifact: "capabilityruntime.sh"},
		},
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	files[capabilityrt.ManifestFile] = data
	return writePackageArchive(t, rootDir, typ, version, files)
}

// installViaLocal resolves+installs typ from a local registry and returns the
// installed record.
func installViaLocal(t *testing.T, regRoot, storeRoot string, req capabilityruntime.Requirement) (*capabilityruntime.Installed, error) {
	t.Helper()
	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)
	return resolver.Resolve(context.Background(), req)
}

// writeCapabilityRuntimePackage lays out a local registry package:
//
//	<root>/github/read/1.2.0/runtime.json
//	<root>/github/read/1.2.0/capabilityruntime.sh
func writeCapabilityRuntimePackage(t *testing.T, root, typ, version string) string {
	t.Helper()

	split, err := capabilityrt.ParseType(typ)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, filepath.FromSlash(split.ToLocalPath()), version)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}

	entrypoint := "capabilityruntime.sh"
	capabilityRuntimePath := filepath.Join(base, entrypoint)
	if err := os.WriteFile(capabilityRuntimePath, []byte("#!/bin/sh\necho '{\"output\":{}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata: capabilityrt.ManifestMetadata{
			Name:        typ,
			Version:     version,
			Description: "test capability runtime",
		},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       "process",
			Entrypoint: entrypoint,
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"read"},
		Features:     []string{"io.read"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.HostPlatform(): {Artifact: entrypoint},
		},
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, capabilityrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}

	return base
}

func TestLocalRegistryPipelineTest(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	writeCapabilityRuntimePackage(t, root, "github:read", "1.2.0")
	writeCapabilityRuntimePackage(t, root, "github:read", "2.0.0")
	writeCapabilityRuntimePackage(t, root, "neuron-runtime:github:read", "1.0.0")

	reg, err := local.New(root)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}

	types, err := reg.Types(ctx)
	if err != nil {
		t.Fatalf("Types: %v", err)
	}
	if len(types) != 2 {
		t.Fatalf("Types = %v, want 2", types)
	}

	versions, err := reg.Versions(ctx, "github:read")
	if err != nil {
		t.Fatalf("Versions: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("Versions = %v, want 2", versions)
	}

	pkg, err := reg.Package(ctx, "github:read", "2.0.0")
	if err != nil {
		t.Fatalf("Package: %v", err)
	}
	if pkg.Version != "2.0.0" {
		t.Errorf("Package.Version = %q", pkg.Version)
	}
	if pkg.Artifact.URL == "" {
		t.Error("Package.Artifact should be bound to the local file")
	}
}

func TestResolveInstallPipeline(t *testing.T) {
	ctx := context.Background()

	regRoot := t.TempDir()
	storeRoot := filepath.Join(t.TempDir(), "store")
	writeCapabilityRuntimePackage(t, regRoot, "github:read", "1.2.0")
	writeCapabilityRuntimePackage(t, regRoot, "github:read", "2.0.0")

	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}

	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}

	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}

	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	// Constrained: ^1 resolves to 1.2.0 only.
	req := capabilityruntime.Requirement{Type: "github:read", Version: "^1.0.0", Registries: []string{"local"}}
	installed, err := resolver.Resolve(ctx, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if installed.Version != "1.2.0" {
		t.Errorf("resolved version = %q, want 1.2.0", installed.Version)
	}
	if installed.Registry != "local" {
		t.Errorf("registry = %q, want local", installed.Registry)
	}

	// Installed-first: resolving again returns the same artifact.
	again, err := resolver.Resolve(ctx, req)
	if err != nil {
		t.Fatalf("Resolve again: %v", err)
	}
	if again.Version != installed.Version || again.RootDir != installed.RootDir {
		t.Errorf("installed-first violated: %+v vs %+v", installed, again)
	}

	// Latest floating resolves to 2.0.0 and is installed.
	if _, err := resolver.Resolve(ctx, capabilityruntime.Requirement{Type: "github:read", Registries: []string{"local"}}); err != nil {
		t.Fatalf("Resolve latest: %v", err)
	}

	list, err := fsStore.List(ctx, "github:read")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("store list = %d, want 2", len(list))
	}

	// Get + remove.
	got, err := fsStore.Get(ctx, "github:read", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if got.RootDir == "" {
		t.Error("installed RootDir should be set")
	}
	if err := fsStore.Remove(ctx, "github:read", "1.2.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := fsStore.Get(ctx, "github:read", "1.2.0"); err == nil {
		t.Error("expected ErrNotFound after remove")
	} else if !errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

// A local package carries no digest until staged, so reinstalling identical
// content must still be idempotent rather than an integrity conflict.
func TestReinstallIdenticalLocalContentIsIdempotent(t *testing.T) {
	ctx := context.Background()

	regRoot := t.TempDir()
	storeRoot := filepath.Join(t.TempDir(), "store")
	writeCapabilityRuntimePackage(t, regRoot, "github:read", "1.2.0")

	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	req := capabilityruntime.Requirement{Type: "github:read", Version: "1.2.0", Registries: []string{"local"}}
	installed, err := resolver.Resolve(ctx, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// A freshly constructed local package has no digest yet. Installing it
	// again must compare the staged digest and become a no-op.
	pkg, err := reg.Package(ctx, "github:read", "1.2.0")
	if err != nil {
		t.Fatalf("Package: %v", err)
	}
	again, err := installer.Install(ctx, pkg)
	if err != nil {
		t.Fatalf("Install identical content: %v", err)
	}
	if !again.AlreadyPresent {
		t.Error("identical local content was not treated as already installed")
	}
	if again.Installed.Digest != installed.Digest {
		t.Errorf("digest = %q, want %q", again.Installed.Digest, installed.Digest)
	}

	list, err := fsStore.List(ctx, "github:read")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Errorf("store list = %d, want a single artifact", len(list))
	}
}

// Installing different content under an already installed identity must fail
// instead of silently replacing the immutable artifact.
func TestReinstallRejectsChangedContentUnderSameIdentity(t *testing.T) {
	ctx := context.Background()

	regRoot := t.TempDir()
	storeRoot := filepath.Join(t.TempDir(), "store")
	pkgDir := writeCapabilityRuntimePackage(t, regRoot, "github:read", "1.2.0")

	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	req := capabilityruntime.Requirement{Type: "github:read", Version: "1.2.0", Registries: []string{"local"}}
	installed, err := resolver.Resolve(ctx, req)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	original, err := os.ReadFile(filepath.Join(installed.RootDir, "capabilityruntime.sh"))
	if err != nil {
		t.Fatal(err)
	}

	// Change the artifact in the registry while keeping the identity.
	if err := os.WriteFile(filepath.Join(pkgDir, "capabilityruntime.sh"), []byte("#!/bin/sh\necho '{\"output\":{\"changed\":true}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	changed, err := reg.Package(ctx, "github:read", "1.2.0")
	if err != nil {
		t.Fatalf("Package: %v", err)
	}
	if _, err := installer.Install(ctx, changed); !errors.Is(err, capabilityruntime.ErrIntegrityConflict) {
		t.Fatalf("reinstall error = %v, want ErrIntegrityConflict", err)
	}

	got, err := os.ReadFile(filepath.Join(installed.RootDir, "capabilityruntime.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Error("installed artifact was modified by the rejected reinstall")
	}
}

func TestResolveUnconfiguredRegistry(t *testing.T) {
	ctx := context.Background()

	fsStore, err := execstore.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}

	catalog := capabilityruntime.NewRegistry()
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	req := capabilityruntime.Requirement{Type: "github:read", Registries: []string{"nope"}}
	_, err = resolver.Resolve(ctx, req)
	if err == nil {
		t.Fatal("expected error for unconfigured registry")
	}
	if !errors.Is(err, capabilityruntime.ErrRegistryNotConfigured) {
		t.Errorf("want ErrRegistryNotConfigured, got %v", err)
	}
}

func TestResolveForceReinstalls(t *testing.T) {
	// ResolveForce bypasses the installed-store fast path and reintalls the
	// selected version even when it is already present: the registry is
	// consulted and the artifact is fetched, verified, and committed fresh.
	ctx := context.Background()

	regRoot := t.TempDir()
	storeRoot := filepath.Join(t.TempDir(), "store")
	writeCapabilityRuntimePackage(t, regRoot, "github:read", "1.2.0")

	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	req := capabilityruntime.Requirement{Type: "github:read", Version: "1.2.0", Registries: []string{"local"}}

	if _, err := resolver.Resolve(ctx, req); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// An exact-pin resolve is idempotent: the store fast path answers without
	// installing anything.
	cached := &recordingObserver{}
	resolver.Observer = cached
	if _, err := resolver.Resolve(ctx, req); err != nil {
		t.Fatalf("Resolve cached: %v", err)
	}
	if len(cached.events) != 2 || cached.events[1] != "already:github:read@1.2.0" {
		t.Fatalf("cached resolve events = %v, want [resolve:github:read already:github:read@1.2.0]", cached.events)
	}

	// Force reinstalls from the registry: the installer runs again and the
	// store keeps exactly one entry for the type/version.
	forced := &recordingObserver{}
	installer.Observer = forced
	resolver.Observer = forced
	if _, err := resolver.ResolveForce(ctx, req); err != nil {
		t.Fatalf("ResolveForce: %v", err)
	}
	if len(forced.events) != 3 || forced.events[1] != "install:github:read@1.2.0" {
		t.Fatalf("force resolve events = %v, want [resolve:github:read install:github:read@1.2.0 installed:github:read@1.2.0]", forced.events)
	}

	list, err := fsStore.List(ctx, "github:read")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("store entries = %d, want exactly 1 after force reinstall", len(list))
	}
}

func TestResolveForceFloating(t *testing.T) {
	// A floating requirement under force still consults the registries and
	// reinstalls the newest matching version.
	ctx := context.Background()

	regRoot := t.TempDir()
	storeRoot := filepath.Join(t.TempDir(), "store")
	writeCapabilityRuntimePackage(t, regRoot, "github:read", "1.2.0")
	writeCapabilityRuntimePackage(t, regRoot, "github:read", "2.0.0")

	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	req := capabilityruntime.Requirement{Type: "github:read", Registries: []string{"local"}}

	if _, err := resolver.Resolve(ctx, req); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	forced, err := resolver.ResolveForce(ctx, req)
	if err != nil {
		t.Fatalf("ResolveForce: %v", err)
	}
	if forced.Version != "2.0.0" {
		t.Errorf("forced version = %q, want 2.0.0", forced.Version)
	}
	if forced.RootDir == "" {
		t.Error("forced install has no RootDir")
	}
}

func TestFrozenJSONRoundTrip(t *testing.T) {
	ctx := context.Background()

	regRoot := t.TempDir()
	storeRoot := filepath.Join(t.TempDir(), "store")
	writeCapabilityRuntimePackage(t, regRoot, "neuron-runtime:github:read", "1.2.0")

	reg, err := local.New(regRoot)
	if err != nil {
		t.Fatal(err)
	}
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	catalog := capabilityruntime.NewRegistry()
	if err := catalog.Add(reg); err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{Store: fsStore, Downloader: capabilityruntime.NewHTTPDownloader()}
	resolver := capabilityruntime.NewResolver(catalog, fsStore, installer)

	installed, err := resolver.Resolve(ctx, capabilityruntime.Requirement{Type: "neuron-runtime:github:read", Version: "^1.0.0", Registries: []string{"local"}})
	if err != nil {
		t.Fatal(err)
	}

	frozen := installed.Frozen("^1.0.0")
	if frozen.Type != "neuron-runtime:github:read" {
		t.Errorf("Frozen.Type = %q", frozen.Type)
	}
	if frozen.ResolvedVersion != "1.2.0" {
		t.Errorf("Frozen.ResolvedVersion = %q", frozen.ResolvedVersion)
	}
	if frozen.RequestedVersion != "^1.0.0" {
		t.Errorf("Frozen.RequestedVersion = %q", frozen.RequestedVersion)
	}
	if frozen.Registry != "local" {
		t.Errorf("Frozen.Registry = %q", frozen.Registry)
	}

	// Wire round-trip through JSON keeps all fields.
	data, err := json.Marshal(frozen)
	if err != nil {
		t.Fatal(err)
	}
	var back capabilityrt.ResolvedCapabilityRuntime
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.ResolvedVersion != frozen.ResolvedVersion || back.Type != frozen.Type {
		t.Errorf("JSON round-trip mismatch: %+v", back)
	}
}

func TestPackageArchiveResolveInstall(t *testing.T) {
	// A version directory containing ONLY the canonical package archive (no
	// standalone runtime.json) resolves and installs. This is the GitHub
	// distribution shape: the manifest inside the archive is authoritative.
	regRoot := t.TempDir()
	versionDir := filepath.Join(regRoot, "example", "echo", "1.0.0")
	writePackageArchiveCapabilityRuntime(t, versionDir, "example:echo", "1.0.0", capabilityrt.RuntimeKindWasm)

	installed, err := installViaLocal(t, regRoot, filepath.Join(t.TempDir(), "store"),
		capabilityruntime.Requirement{Type: "example:echo", Version: "1.0.0", Registries: []string{"local"}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if installed.Runtime.Type != capabilityrt.RuntimeKindWasm {
		t.Errorf("installed runtime type = %q, want %q", installed.Runtime.Type, capabilityrt.RuntimeKindWasm)
	}
	if installed.Platform != capabilityrt.PlatformWasm {
		t.Errorf("installed platform = %q, want %q", installed.Platform, capabilityrt.PlatformWasm)
	}
	if installed.Runtime.Entrypoint != "echo.wasm" {
		t.Errorf("installed entrypoint = %q, want echo.wasm", installed.Runtime.Entrypoint)
	}
}

func TestPackageArchiveVersionMismatch(t *testing.T) {
	// The archive's inner manifest claims type 9.9.9 under the 1.0.0 package
	// version: the install must reject the foreign artifact.
	regRoot := t.TempDir()
	versionDir := filepath.Join(regRoot, "example", "echo", "1.0.0")
	data, err := json.MarshalIndent(&capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: "example:echo", Version: "9.9.9"},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindWasm,
			Entrypoint: "echo.wasm",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.PlatformWasm: {Artifact: "echo.wasm"},
		},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writePackageArchive(t, versionDir, "example:echo", "1.0.0", map[string][]byte{
		capabilityrt.ManifestFile: data,
		"echo.wasm":               wasmMagicHeader,
	})

	_, err = installViaLocal(t, regRoot, filepath.Join(t.TempDir(), "store"),
		capabilityruntime.Requirement{Type: "example:echo", Version: "1.0.0", Registries: []string{"local"}})
	if err == nil {
		t.Fatal("expected install to reject mismatched archive version")
	}
	if !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
		t.Errorf("want ErrManifestInvalid, got %v", err)
	}
}

func TestStandaloneManifestIdentityReconciled(t *testing.T) {
	// B4: the identity reconciliation runs even when the registry supplied the
	// manifest (pkg.Manifest != nil). A standalone runtime.json whose
	// metadata.name claims another capability runtime must not install under the
	// resolved type path.
	regRoot := t.TempDir()
	versionDir := filepath.Join(regRoot, "example", "echo", "1.0.0")
	data, err := json.MarshalIndent(&capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: "other:echo", Version: "1.0.0"},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindWasm,
			Entrypoint: "echo.wasm",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.PlatformWasm: {Artifact: "echo.wasm"},
		},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, capabilityrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "echo.wasm"), wasmMagicHeader, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = installViaLocal(t, regRoot, filepath.Join(t.TempDir(), "store"),
		capabilityruntime.Requirement{Type: "example:echo", Version: "1.0.0", Registries: []string{"local"}})
	if err == nil {
		t.Fatal("expected install to reject mismatched standalone manifest name")
	}
	if !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
		t.Errorf("want ErrManifestInvalid, got %v", err)
	}
}

func TestStandaloneWasmPlatformRecorded(t *testing.T) {
	// A wasm capability runtime spread across a version directory (no archive) binds
	// the wasm32-wasi platform key and records it at install time.
	regRoot := t.TempDir()
	writeWasmCapabilityRuntimePackage(t, regRoot, "example:echo-wasm", "1.0.0")

	installed, err := installViaLocal(t, regRoot, filepath.Join(t.TempDir(), "store"),
		capabilityruntime.Requirement{Type: "example:echo-wasm", Version: "1.0.0", Registries: []string{"local"}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if installed.Platform != capabilityrt.PlatformWasm {
		t.Errorf("installed platform = %q, want %q", installed.Platform, capabilityrt.PlatformWasm)
	}
}

func TestInstallRejectsRuntimeArtifactMismatch(t *testing.T) {
	cases := []struct {
		name       string
		runtime    string
		entrypoint string
		payload    []byte
		platform   string
	}{
		{
			name:       "wasm runtime with shell entrypoint",
			runtime:    capabilityrt.RuntimeKindWasm,
			entrypoint: "echo.sh",
			payload:    []byte("#!/bin/sh\n"),
			platform:   capabilityrt.PlatformWasm,
		},
		{
			name:       "process runtime with wasm entrypoint",
			runtime:    capabilityrt.RuntimeKindProcess,
			entrypoint: "evil.wasm",
			payload:    wasmMagicHeader,
			platform:   capabilityrt.HostPlatform(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			regRoot := t.TempDir()
			split, err := capabilityrt.ParseType("example:echo")
			if err != nil {
				t.Fatal(err)
			}
			versionDir := filepath.Join(regRoot, filepath.FromSlash(split.ToLocalPath()), "1.0.0")
			if err := os.MkdirAll(versionDir, 0o755); err != nil {
				t.Fatal(err)
			}
			data, err := json.MarshalIndent(&capabilityrt.Manifest{
				APIVersion: capabilityrt.APIVersion,
				Kind:       capabilityrt.Kind,
				Metadata:   capabilityrt.ManifestMetadata{Name: "example:echo", Version: "1.0.0"},
				Runtime: capabilityrt.ManifestRuntime{
					Type:       tc.runtime,
					Entrypoint: tc.entrypoint,
					Protocol:   capabilityrt.ProtocolJSONV1,
				},
				Capabilities: []string{"echo"},
				Platforms: map[string]capabilityrt.Platform{
					tc.platform: {Artifact: tc.entrypoint},
				},
			}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(versionDir, capabilityrt.ManifestFile), data, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(versionDir, tc.entrypoint), tc.payload, 0o755); err != nil {
				t.Fatal(err)
			}

			_, err = installViaLocal(t, regRoot, filepath.Join(t.TempDir(), "store"),
				capabilityruntime.Requirement{Type: "example:echo", Version: "1.0.0", Registries: []string{"local"}})
			if err == nil {
				t.Fatal("expected install to reject runtime/artifact mismatch")
			}
			if !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
				t.Errorf("want ErrManifestInvalid, got %v", err)
			}
		})
	}
}

func TestPackageArchiveResolveInstallProcess(t *testing.T) {
	// A process package archive installs under the host platform key.
	regRoot := t.TempDir()
	versionDir := filepath.Join(regRoot, "example", "echo", "1.0.0")
	writePackageArchiveCapabilityRuntime(t, versionDir, "example:echo", "1.0.0", capabilityrt.RuntimeKindProcess)

	installed, err := installViaLocal(t, regRoot, filepath.Join(t.TempDir(), "store"),
		capabilityruntime.Requirement{Type: "example:echo", Version: "1.0.0", Registries: []string{"local"}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if installed.Runtime.Type != capabilityrt.RuntimeKindProcess {
		t.Errorf("installed runtime type = %q, want %q", installed.Runtime.Type, capabilityrt.RuntimeKindProcess)
	}
	if installed.Platform != capabilityrt.HostPlatform() {
		t.Errorf("installed platform = %q, want %q", installed.Platform, capabilityrt.HostPlatform())
	}
	want := "capabilityruntime.sh"
	if installed.Runtime.Entrypoint != want {
		t.Errorf("installed entrypoint = %q, want %q", installed.Runtime.Entrypoint, want)
	}
}

// fixedDownloader serves one immutable payload byte stream for every artifact
// URL, so identity tests can isolate the staged tree from network behavior.
type fixedDownloader struct {
	data []byte
}

func (d fixedDownloader) Download(_ context.Context, _ string, dst string) error {
	return os.WriteFile(dst, d.data, 0o755)
}

// packageManifestBytes builds a valid runtime.json with optional authoring
// hints. The installer must strip those hints before recording identity.
func packageManifestBytes(t *testing.T, typ, version, entrypoint, runtimeType, description, buildCommand string) []byte {
	t.Helper()

	platform := capabilityrt.HostPlatform()
	if runtimeType == capabilityrt.RuntimeKindWasm {
		platform = capabilityrt.PlatformWasm
	}
	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata: capabilityrt.ManifestMetadata{
			Name:        typ,
			Version:     version,
			Description: description,
		},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       runtimeType,
			Entrypoint: entrypoint,
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			platform: {Artifact: entrypoint},
		},
	}
	if buildCommand != "" {
		m.Build = &capabilityrt.ManifestBuild{Command: buildCommand}
		m.Artifact = &capabilityrt.ManifestArtifact{Path: entrypoint}
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// installStagedPackage installs a single-file package from an explicit
// manifest and payload, returning the committed record.
func installStagedPackage(t *testing.T, manifest, payload []byte, artifactName string) *capabilityruntime.Installed {
	t.Helper()

	storeRoot := filepath.Join(t.TempDir(), "store")
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{
		Store:      fsStore,
		Downloader: fixedDownloader{data: payload},
	}
	pkg := &capabilityruntime.Package{
		Type:     "example:echo",
		Version:  "1.0.0",
		Artifact: capabilityruntime.Artifact{URL: "file:///payload/echo.bin", Name: artifactName},
		Manifest: manifest,
	}
	res, err := installer.Install(context.Background(), pkg)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	return res.Installed
}

// installedTreeDigest digests a copy of the committed tree with install.json
// removed. The copy leaves the installed artifact untouched.
func installedTreeDigest(t *testing.T, root string) string {
	t.Helper()

	copyRoot := t.TempDir()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == capabilityrt.InstallFile {
			return nil
		}
		target := filepath.Join(copyRoot, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copy installed tree: %v", err)
	}
	digest, err := artifact.DigestTree(copyRoot)
	if err != nil {
		t.Fatalf("DigestTree: %v", err)
	}
	return digest
}

// TestInstallIdentityUsesSanitizedManifest pins the identity contract: the
// installed-tree digest covers the sanitized runtime.json, ignores authoring
// hints stripped from it, and never covers the generated install.json.
func TestInstallIdentityUsesSanitizedManifest(t *testing.T) {
	const typ = "example:echo"
	const version = "1.0.0"

	first := installStagedPackage(t,
		packageManifestBytes(t, typ, version, "echo.wasm", capabilityrt.RuntimeKindWasm, "first", "build-one"),
		wasmMagicHeader, "echo.wasm")
	// A different authoring hint must not change the installed tree.
	same := installStagedPackage(t,
		packageManifestBytes(t, typ, version, "echo.wasm", capabilityrt.RuntimeKindWasm, "first", "build-two"),
		wasmMagicHeader, "echo.wasm")
	// A change that survives sanitization must change identity.
	changed := installStagedPackage(t,
		packageManifestBytes(t, typ, version, "echo.wasm", capabilityrt.RuntimeKindWasm, "second", "build-one"),
		wasmMagicHeader, "echo.wasm")

	if first.Digest != same.Digest {
		t.Errorf("authoring-only build hint changed identity: %q vs %q", first.Digest, same.Digest)
	}
	if changed.Digest == first.Digest {
		t.Errorf("sanitized manifest change did not change identity: %q", changed.Digest)
	}

	for _, installed := range []*capabilityruntime.Installed{first, same, changed} {
		if got := installedTreeDigest(t, installed.RootDir); got != installed.Digest {
			t.Errorf("recorded digest %q does not reproduce committed tree %q", installed.Digest, got)
		}
		m, err := installed.Manifest()
		if err != nil {
			t.Fatalf("read installed manifest: %v", err)
		}
		if m.Build != nil || m.Artifact != nil {
			t.Errorf("installed manifest retained authoring hints: %+v", m)
		}
	}

	recordPath := filepath.Join(first.RootDir, capabilityrt.InstallFile)
	rawBefore, err := artifact.DigestTree(first.RootDir)
	if err != nil {
		t.Fatalf("DigestTree with install.json: %v", err)
	}
	if err := os.WriteFile(recordPath, []byte(`{"type":"tampered"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rawAfter, err := artifact.DigestTree(first.RootDir)
	if err != nil {
		t.Fatalf("DigestTree after install.json change: %v", err)
	}
	if rawBefore == rawAfter {
		t.Error("raw tree digest ignored an install.json change")
	}
	if got := installedTreeDigest(t, first.RootDir); got != first.Digest {
		t.Errorf("install.json change altered identity: %q, want %q", got, first.Digest)
	}
}

// TestInstallRejectsArtifactNameEscapingStage proves the installer never
// derives a filesystem path outside the staging root from an artifact name.
func TestInstallRejectsArtifactNameEscapingStage(t *testing.T) {
	ctx := context.Background()
	storeRoot := filepath.Join(t.TempDir(), "store")
	fsStore, err := execstore.NewFileassemblyStore(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{
		Store:      fsStore,
		Downloader: fixedDownloader{data: []byte("#!/bin/sh\necho '{\"output\":{}}'\n")},
	}
	manifest := packageManifestBytes(t, "example:escape", "1.0.0", "echo.sh", capabilityrt.RuntimeKindProcess, "", "")

	_, err = installer.Install(ctx, &capabilityruntime.Package{
		Type:     "example:escape",
		Version:  "1.0.0",
		Artifact: capabilityruntime.Artifact{URL: "file:///payload/echo.bin", Name: "../escaped"},
		Manifest: manifest,
	})
	if err == nil {
		t.Fatal("Install accepted an artifact name that escapes the staging root")
	}
	if _, statErr := os.Stat(filepath.Join(storeRoot, "escaped")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("escaped artifact was written outside the staging root: %v", statErr)
	}
}
