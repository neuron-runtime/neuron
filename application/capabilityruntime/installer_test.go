package capabilityruntime_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	execstore "github.com/neuron-runtime/neuron/application/capabilityruntime/store"
	"github.com/neuron-runtime/neuron/application/internal/artifact"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

func writeInstallerReleaseSource(t *testing.T, typ, version string) (string, *capabilityrt.Manifest) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "runtime-bin"), []byte("#!/bin/sh\necho pack\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	payload, err := os.ReadFile(filepath.Join(root, "runtime-bin"))
	if err != nil {
		t.Fatal(err)
	}
	payloadDigest := sha256.Sum256(payload)
	payloadSHA256 := "sha256:" + hex.EncodeToString(payloadDigest[:])

	manifest := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata: capabilityrt.ManifestMetadata{
			Name: typ, Version: version, Description: "pack test",
		},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindProcess,
			Entrypoint: "runtime-bin",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.HostPlatform(): {
				Artifact: "runtime-bin",
				SHA256:   payloadSHA256,
			},
		},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, capabilityrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return root, manifest
}

func installerManifestBytes(t *testing.T, manifest *capabilityrt.Manifest) []byte {
	t.Helper()
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestInstallerFailsOnArchiveChecksumMismatch(t *testing.T) {
	// Pack a known archive, then install it with a wrong SHA-256 so the
	// materialization checksum verification rejects it.
	root, manifest := writeInstallerReleaseSource(t, "example:echo", "1.0.0")

	result, err := capabilityruntime.Pack(capabilityruntime.PackOptions{
		SourceDir: root,
		OutputDir: filepath.Join(t.TempDir(), "dist"),
	})
	if err != nil {
		t.Fatalf("Pack: %v", err)
	}

	// Use a wrong SHA-256 to trigger checksum mismatch.
	wrongDigest := sha256.Sum256([]byte("wrong"))
	wrongSHA256 := "sha256:" + hex.EncodeToString(wrongDigest[:])

	store, err := execstore.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}

	installer := &capabilityruntime.Installer{
		Store:      store,
		Downloader: capabilityruntime.NewHTTPDownloader(),
	}
	pkg := &capabilityruntime.Package{
		Type:     result.Type,
		Version:  result.Version,
		Registry: "local",
		Artifact: capabilityruntime.Artifact{
			URL:    "file://" + result.ArchivePath,
			Name:   filepath.Base(result.ArchivePath),
			SHA256: wrongSHA256,
		},
		Manifest: installerManifestBytes(t, manifest),
	}
	_, err = installer.Install(context.Background(), pkg)
	if err == nil {
		t.Fatal("installation should have failed on archive checksum mismatch")
	}
	if !errors.Is(err, artifact.ErrChecksumMismatch) {
		t.Fatalf("expected checksum mismatch error, got: %v", err)
	}
}

func TestInstallerRejectsCorruptArchiveAfterChecksumVerification(t *testing.T) {
	root, manifest := writeInstallerReleaseSource(t, "example:echo", "1.0.0")
	archivePath := filepath.Join(t.TempDir(), capabilityrt.PackageArchiveName("example:echo", "1.0.0"))
	corruptArchive := []byte{0x1f, 0x8b, 0x00, 0x00, 0xff}
	if err := os.WriteFile(archivePath, corruptArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	archiveDigest := sha256.Sum256(corruptArchive)
	archiveSHA256 := "sha256:" + hex.EncodeToString(archiveDigest[:])

	store, err := execstore.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{
		Store:      store,
		Downloader: capabilityruntime.NewHTTPDownloader(),
	}
	pkg := &capabilityruntime.Package{
		Type:     "example:echo",
		Version:  "1.0.0",
		Registry: "local",
		Artifact: capabilityruntime.Artifact{
			URL:    "file://" + archivePath,
			Name:   filepath.Base(archivePath),
			SHA256: archiveSHA256,
		},
		Manifest: installerManifestBytes(t, manifest),
	}

	_, err = installer.Install(context.Background(), pkg)
	if err == nil {
		t.Fatal("installation should reject the corrupt gzip archive")
	}
	if errors.Is(err, artifact.ErrChecksumMismatch) {
		t.Fatalf("archive checksum matched the supplied bytes, so failure must come from archive validation, got %v", err)
	}
	_ = root // The manifest's platform payload is intentionally not the archive.
}

func TestInstallerFailsOnRawPayloadChecksumMismatch(t *testing.T) {
	root, manifest := writeInstallerReleaseSource(t, "example:echo", "1.0.0")

	store, err := execstore.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}

	// Use a wrong SHA-256 to trigger checksum mismatch on the raw binary.
	wrongDigest := sha256.Sum256([]byte("wrong"))
	wrongSHA256 := "sha256:" + hex.EncodeToString(wrongDigest[:])

	installer := &capabilityruntime.Installer{
		Store:      store,
		Downloader: capabilityruntime.NewHTTPDownloader(),
	}
	pkg := &capabilityruntime.Package{
		Type:     "example:echo",
		Version:  "1.0.0",
		Registry: "local",
		Artifact: capabilityruntime.Artifact{
			URL:    "file://" + filepath.Join(root, "runtime-bin"),
			Name:   "runtime-bin",
			SHA256: wrongSHA256,
		},
		Manifest: installerManifestBytes(t, manifest),
	}
	_, err = installer.Install(context.Background(), pkg)
	if err == nil {
		t.Fatal("installation should have failed on raw payload checksum mismatch")
	}
	if !errors.Is(err, artifact.ErrChecksumMismatch) {
		t.Fatalf("expected checksum mismatch error, got: %v", err)
	}
}
