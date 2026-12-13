package capabilityruntime_test

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/internal/artifact"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

type verifyEntry struct {
	header tar.Header
	body   []byte
}

func writeVerifyArchive(t *testing.T, path string, entries []verifyEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		hdr := entry.header
		hdr.Size = int64(len(entry.body))
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func manifestEntry(t *testing.T, m *capabilityrt.Manifest) verifyEntry {
	t.Helper()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return verifyEntry{header: tar.Header{Name: capabilityrt.ManifestFile, Mode: 0o644}, body: data}
}

func canonicalArchivePath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(t.TempDir(), name)
}

func TestVerifyAcceptsCanonicalArchiveAndDirectory(t *testing.T) {
	source, _ := writeReleaseSource(t, "example:echo", "1.0.0")
	packed, err := capabilityruntime.Pack(capabilityruntime.PackOptions{
		SourceDir: source,
		OutputDir: filepath.Join(t.TempDir(), "dist"),
	})
	if err != nil {
		t.Fatalf("Pack: %v", err)
	}

	verified, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: packed.ArchivePath})
	if err != nil {
		t.Fatalf("Verify archive: %v", err)
	}
	if verified.Path != packed.ArchivePath || verified.Digest != packed.Digest {
		t.Errorf("verify result = %+v, want digest %q", verified, packed.Digest)
	}
	if verified.Type != "example:echo" || verified.Version != "1.0.0" {
		t.Errorf("identity = %s@%s", verified.Type, verified.Version)
	}
	if len(verified.Platforms) != 1 || verified.Platforms[0] != capabilityrt.HostPlatform() {
		t.Errorf("platforms = %v", verified.Platforms)
	}
	if err := verified.Manifest.ValidateRelease(); err != nil {
		t.Errorf("verified manifest is not release-ready: %v", err)
	}

	extracted := filepath.Join(t.TempDir(), "package")
	if err := capabilityruntime.ExtractTarGz(packed.ArchivePath, extracted); err != nil {
		t.Fatal(err)
	}
	fromDir, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: extracted})
	if err != nil {
		t.Fatalf("Verify directory: %v", err)
	}
	wantTree, err := artifact.DigestTree(extracted)
	if err != nil {
		t.Fatal(err)
	}
	if fromDir.Digest != wantTree {
		t.Errorf("directory digest = %q, want %q", fromDir.Digest, wantTree)
	}
}

func TestVerifyRejectsExpectedDigestMismatch(t *testing.T) {
	source, _ := writeReleaseSource(t, "example:echo", "1.0.0")
	packed, err := capabilityruntime.Pack(capabilityruntime.PackOptions{
		SourceDir: source,
		OutputDir: filepath.Join(t.TempDir(), "dist"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{
		Path:           packed.ArchivePath,
		ExpectedDigest: "sha256:" + string(make([]byte, 64)),
	}); !errors.Is(err, capabilityruntime.ErrChecksumMismatch) {
		t.Errorf("zero digest: error = %v, want ErrChecksumMismatch", err)
	}
	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{
		Path:           packed.ArchivePath,
		ExpectedDigest: "sha256:abc",
	}); !errors.Is(err, capabilityruntime.ErrChecksumMismatch) {
		t.Errorf("malformed digest: error = %v, want ErrChecksumMismatch", err)
	}
	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{
		Path:           packed.ArchivePath,
		ExpectedDigest: packed.Digest,
	}); err != nil {
		t.Errorf("bare hex digest should verify: %v", err)
	}
}

func TestVerifyRejectsUnsafeArchiveEntries(t *testing.T) {
	_, m := writeReleaseSource(t, "example:echo", "1.0.0")
	archiveName := capabilityrt.PackageArchiveName(m.Metadata.Name, m.Metadata.Version)

	cases := []struct {
		name  string
		entry verifyEntry
	}{
		{
			name:  "symlink",
			entry: verifyEntry{header: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777}},
		},
		{
			name:  "hardlink",
			entry: verifyEntry{header: tar.Header{Name: "hardlink", Typeflag: tar.TypeLink, Linkname: "runtime-bin", Mode: 0o644}},
		},
		{
			name:  "traversal",
			entry: verifyEntry{header: tar.Header{Name: "../escape", Mode: 0o644}, body: []byte("bad")},
		},
		{
			name:  "fifo",
			entry: verifyEntry{header: tar.Header{Name: "pipe", Typeflag: tar.TypeFifo, Mode: 0o644}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := canonicalArchivePath(t, archiveName)
			writeVerifyArchive(t, path, []verifyEntry{
				manifestEntry(t, m),
				{header: tar.Header{Name: "runtime-bin", Mode: 0o755}, body: packPayload},
				tc.entry,
			})
			if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: path}); !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
				t.Errorf("error = %v, want ErrManifestInvalid", err)
			}
		})
	}
}

func TestVerifyRejectsMissingArtifact(t *testing.T) {
	_, m := writeReleaseSource(t, "example:echo", "1.0.0")
	path := canonicalArchivePath(t, capabilityrt.PackageArchiveName(m.Metadata.Name, m.Metadata.Version))
	writeVerifyArchive(t, path, []verifyEntry{manifestEntry(t, m)})

	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: path}); !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
		t.Errorf("error = %v, want ErrManifestInvalid", err)
	}
}

func TestVerifyRejectsBadArtifactChecksum(t *testing.T) {
	_, m := writeReleaseSource(t, "example:echo", "1.0.0")
	path := canonicalArchivePath(t, capabilityrt.PackageArchiveName(m.Metadata.Name, m.Metadata.Version))
	writeVerifyArchive(t, path, []verifyEntry{
		manifestEntry(t, m),
		{header: tar.Header{Name: "runtime-bin", Mode: 0o755}, body: []byte("tampered")},
	})

	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: path}); !errors.Is(err, capabilityruntime.ErrChecksumMismatch) {
		t.Errorf("error = %v, want ErrChecksumMismatch", err)
	}
}

func TestVerifyRejectsReleaseValidationFailures(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*capabilityrt.Manifest)
	}{
		{
			name: "authoring hints",
			mutate: func(m *capabilityrt.Manifest) {
				m.Build = &capabilityrt.ManifestBuild{Command: "go build ."}
				m.Artifact = &capabilityrt.ManifestArtifact{Path: "runtime-bin"}
			},
		},
		{
			name: "missing checksum",
			mutate: func(m *capabilityrt.Manifest) {
				platform := capabilityrt.HostPlatform()
				entry := m.Platforms[platform]
				entry.SHA256 = ""
				m.Platforms[platform] = entry
			},
		},
		{
			name: "empty platform matrix",
			mutate: func(m *capabilityrt.Manifest) {
				m.Platforms = map[string]capabilityrt.Platform{}
			},
		},
		{
			name: "entrypoint not declared",
			mutate: func(m *capabilityrt.Manifest) {
				m.Runtime.Entrypoint = "not-declared"
			},
		},
		{
			name: "nested artifact",
			mutate: func(m *capabilityrt.Manifest) {
				m.Runtime.Entrypoint = "bin/runtime-bin"
				m.Platforms[capabilityrt.HostPlatform()] = capabilityrt.Platform{
					Artifact: "bin/runtime-bin",
					SHA256:   artifact.DigestBytes(packPayload),
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, m := writeReleaseSource(t, "example:echo", "1.0.0")
			tc.mutate(m)
			path := canonicalArchivePath(t, capabilityrt.PackageArchiveName(m.Metadata.Name, m.Metadata.Version))
			writeVerifyArchive(t, path, []verifyEntry{
				manifestEntry(t, m),
				{header: tar.Header{Name: "runtime-bin", Mode: 0o755}, body: packPayload},
			})
			if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: path}); !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
				t.Errorf("error = %v, want ErrManifestInvalid", err)
			}
		})
	}
}

func TestVerifyRejectsNonCanonicalArchiveName(t *testing.T) {
	_, m := writeReleaseSource(t, "example:echo", "1.0.0")
	path := canonicalArchivePath(t, "not-canonical.tar.gz")
	writeVerifyArchive(t, path, []verifyEntry{
		manifestEntry(t, m),
		{header: tar.Header{Name: "runtime-bin", Mode: 0o755}, body: packPayload},
	})

	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: path}); !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
		t.Errorf("error = %v, want ErrManifestInvalid", err)
	}
}


func TestVerifyDirectoryRejectsUnlistedSymlink(t *testing.T) {
	source, _ := writeReleaseSource(t, "example:echo", "1.0.0")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(source, "unlisted-link")); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}

	if _, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{Path: source}); !errors.Is(err, capabilityruntime.ErrManifestInvalid) {
		t.Fatalf("Verify error = %v, want ErrManifestInvalid", err)
	}
}
