package local_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/capabilityruntime/source/local"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// writeVersionDir lays out <type path>/<version>/runtime.json under root.
func writeVersionDir(t *testing.T, root, typ, version, renamed string) string {
	t.Helper()
	base := filepath.Join(root, filepath.FromSlash(mustTypePath(t, typ)), version)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	// "renamed" lets a test ship a manifest claiming a different identity.
	name := typ
	ver := version
	if renamed != "" {
		name = renamed
		ver = renamed
	}
	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: name, Version: ver},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindProcess,
			Entrypoint: "run.sh",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
	}
	if err := os.WriteFile(filepath.Join(base, capabilityrt.ManifestFile), mustMarshal(t, m), 0o644); err != nil {
		t.Fatal(err)
	}
	return base
}

func mustTypePath(t *testing.T, typ string) string {
	t.Helper()
	p, err := capabilityrt.TypePath(typ)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustMarshal(t *testing.T, m *capabilityrt.Manifest) []byte {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNewMultiUnionAcrossRoots(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()

	// Type "acme:echo" exists in only rootA; type "acme:ping" only in rootB;
	// "acme:both" appears in both with different versions.
	writeVersionDir(t, rootA, "acme:echo", "1.0.0", "")
	writeVersionDir(t, rootA, "acme:both", "1.0.0", "")
	writeVersionDir(t, rootB, "acme:ping", "2.0.0", "")
	writeVersionDir(t, rootB, "acme:both", "2.1.0", "")

	reg, err := local.NewMulti(rootA, rootB)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	types, err := reg.Types(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := map[string]bool{"acme:echo": true, "acme:ping": true, "acme:both": true}
	if len(types) != len(wantTypes) {
		t.Fatalf("Types = %v, want %d types", types, len(wantTypes))
	}
	for _, typ := range types {
		if !wantTypes[typ] {
			t.Errorf("unexpected type %q", typ)
		}
	}

	// Versions are the union across roots.
	versions, err := reg.Versions(ctx, "acme:both")
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 2 {
		t.Fatalf("Versions(acme:both) = %v, want both 1.0.0 and 2.1.0", versions)
	}

	// Package resolves from whichever root hosts the version.
	if pkg, err := reg.Package(ctx, "acme:both", "1.0.0"); err != nil || pkg == nil {
		t.Fatalf("Package 1.0.0 from first root: %v %v", pkg, err)
	}
	if pkg, err := reg.Package(ctx, "acme:both", "2.1.0"); err != nil || pkg == nil {
		t.Fatalf("Package 2.1.0 from second root: %v %v", pkg, err)
	}
	if _, err := reg.Package(ctx, "acme:both", "99.0.0"); err != capabilityruntime.ErrNotFound {
		t.Errorf("missing version: err = %v, want ErrNotFound", err)
	}
}

func TestNewMultiRejectsEmptyOrMissingRoots(t *testing.T) {
	if _, err := local.NewMulti(); err == nil {
		t.Fatal("NewMulti() with no roots must error")
	}
	if _, err := local.NewMulti("/does/not/exist"); err == nil {
		t.Fatal("NewMulti with a missing root must error")
	}
}


func TestPackageRawPlatformArtifactUsesManifestChecksum(t *testing.T) {
	root := t.TempDir()
	versionDir := writeVersionDir(t, root, "acme:raw", "1.0.0", "")
	payload := []byte("raw platform runtime")
	payloadDigest := sha256.Sum256(payload)
	platformSHA256 := "sha256:" + hex.EncodeToString(payloadDigest[:])

	manifest := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: "acme:raw", Version: "1.0.0"},
		Runtime: capabilityrt.ManifestRuntime{
			Type: capabilityrt.RuntimeKindProcess, Entrypoint: "run.sh", Protocol: capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.HostPlatform(): {Artifact: "run.sh", SHA256: platformSHA256},
		},
	}
	if err := os.WriteFile(filepath.Join(versionDir, capabilityrt.ManifestFile), mustMarshal(t, manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "run.sh"), payload, 0o755); err != nil {
		t.Fatal(err)
	}

	registry, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := registry.Package(context.Background(), "acme:raw", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Artifact.Name != "run.sh" {
		t.Fatalf("raw artifact name = %q, want run.sh", pkg.Artifact.Name)
	}
	if pkg.Artifact.SHA256 != platformSHA256 {
		t.Fatalf("raw artifact checksum = %q, want manifest platform checksum %q", pkg.Artifact.SHA256, platformSHA256)
	}
}

func TestPackageCorruptArchiveUsesArchiveBytesChecksum(t *testing.T) {
	root := t.TempDir()
	versionDir := writeVersionDir(t, root, "acme:corrupt", "1.0.0", "")
	payload := []byte("raw platform runtime")
	payloadDigest := sha256.Sum256(payload)
	platformSHA256 := "sha256:" + hex.EncodeToString(payloadDigest[:])
	manifest := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: "acme:corrupt", Version: "1.0.0"},
		Runtime: capabilityrt.ManifestRuntime{
			Type: capabilityrt.RuntimeKindProcess, Entrypoint: "run.sh", Protocol: capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.HostPlatform(): {Artifact: "run.sh", SHA256: platformSHA256},
		},
	}
	if err := os.WriteFile(filepath.Join(versionDir, capabilityrt.ManifestFile), mustMarshal(t, manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "run.sh"), payload, 0o755); err != nil {
		t.Fatal(err)
	}

	// Keep the gzip magic bytes so the canonical archive is selected, but make
	// the remaining stream invalid. Selection must still hash the archive bytes.
	corruptArchive := []byte{0x1f, 0x8b, 0x00, 0x00, 0xff}
	archivePath := filepath.Join(versionDir, capabilityrt.PackageArchiveName("acme:corrupt", "1.0.0"))
	if err := os.WriteFile(archivePath, corruptArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	archiveDigest := sha256.Sum256(corruptArchive)
	wantArchiveSHA256 := "sha256:" + hex.EncodeToString(archiveDigest[:])

	registry, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := registry.Package(context.Background(), "acme:corrupt", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Artifact.SHA256 != wantArchiveSHA256 {
		t.Fatalf("corrupt archive checksum = %q, want archive-byte digest %q", pkg.Artifact.SHA256, wantArchiveSHA256)
	}
	if pkg.Artifact.SHA256 == platformSHA256 {
		t.Fatalf("corrupt archive checksum reused platform digest %q", platformSHA256)
	}
}

// TestPackageArchiveUsesArchiveChecksum verifies that a local canonical package
// archive is pinned by the digest of the archive bytes, not the platform binary
// digest embedded in runtime.json. The installer verifies the downloaded
// archive before extraction, so those two digests are not interchangeable.
func TestPackageArchiveUsesArchiveChecksum(t *testing.T) {
	root := t.TempDir()
	versionDir := writeVersionDir(t, root, "acme:echo", "1.0.0", "")
	payload := []byte("local capability runtime executable")
	platformDigest := sha256.Sum256(payload)
	platformSHA256 := "sha256:" + hex.EncodeToString(platformDigest[:])

	manifest := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: "acme:echo", Version: "1.0.0"},
		Runtime: capabilityrt.ManifestRuntime{
			Type: capabilityrt.RuntimeKindProcess, Entrypoint: "run.sh", Protocol: capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			"linux-amd64": {Artifact: "run.sh", SHA256: platformSHA256},
		},
	}
	manifestData := mustMarshal(t, manifest)
	if err := os.WriteFile(filepath.Join(versionDir, capabilityrt.ManifestFile), manifestData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "run.sh"), payload, 0o755); err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(versionDir, capabilityrt.PackageArchiveName("acme:echo", "1.0.0"))
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(archiveFile)
	tw := tar.NewWriter(gz)
	for _, entry := range []struct {
		name string
		data []byte
	}{{capabilityrt.ManifestFile, manifestData}, {"run.sh", payload}} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0o755, Size: int64(len(entry.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}

	archiveBytes, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archiveDigest := sha256.Sum256(archiveBytes)
	wantArchiveSHA256 := "sha256:" + hex.EncodeToString(archiveDigest[:])

	registry, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := registry.Package(context.Background(), "acme:echo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Artifact.SHA256 != wantArchiveSHA256 {
		t.Fatalf("archive checksum = %q, want archive digest %q", pkg.Artifact.SHA256, wantArchiveSHA256)
	}
	if pkg.Artifact.SHA256 == platformSHA256 {
		t.Fatalf("archive checksum incorrectly reused platform binary digest %q", pkg.Artifact.SHA256)
	}
}
