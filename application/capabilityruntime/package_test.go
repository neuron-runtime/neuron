package capabilityruntime_test

import (
	"context"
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

var packPayload = []byte("#!/bin/sh\necho pack\n")

// writeReleaseSource lays out a release-ready process runtime source tree with
// one native platform artifact and a matching manifest checksum.
func writeReleaseSource(t *testing.T, typ, version string) (string, *capabilityrt.Manifest) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "runtime-bin"), packPayload, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &capabilityrt.Manifest{
		APIVersion: capabilityrt.APIVersion,
		Kind:       capabilityrt.Kind,
		Metadata:   capabilityrt.ManifestMetadata{Name: typ, Version: version, Description: "pack test"},
		Runtime: capabilityrt.ManifestRuntime{
			Type:       capabilityrt.RuntimeKindProcess,
			Entrypoint: "runtime-bin",
			Protocol:   capabilityrt.ProtocolJSONV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]capabilityrt.Platform{
			capabilityrt.HostPlatform(): {Artifact: "runtime-bin", SHA256: artifact.DigestBytes(packPayload)},
		},
	}
	writeReleaseManifest(t, root, m)
	return root, m
}

func writeReleaseManifest(t *testing.T, root string, m *capabilityrt.Manifest) {
	t.Helper()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, capabilityrt.ManifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPackProducesCanonicalSanitizedArchive(t *testing.T) {
	root, _ := writeReleaseSource(t, "example:echo", "1.0.0")
	out := filepath.Join(t.TempDir(), "dist")
	result, err := capabilityruntime.Pack(capabilityruntime.PackOptions{SourceDir: root, OutputDir: out})
	if err != nil {
		t.Fatalf("Pack: %v", err)
	}

	wantName := capabilityrt.PackageArchiveName("example:echo", "1.0.0")
	if filepath.Base(result.ArchivePath) != wantName {
		t.Errorf("archive name = %q, want %q", filepath.Base(result.ArchivePath), wantName)
	}
	if result.Type != "example:echo" || result.Version != "1.0.0" {
		t.Errorf("identity = %s@%s", result.Type, result.Version)
	}
	digest, err := artifact.DigestFile(result.ArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	if result.Digest != digest {
		t.Errorf("result digest %q, want %q", result.Digest, digest)
	}
	if len(result.Platforms) != 1 || result.Platforms[0] != capabilityrt.HostPlatform() {
		t.Errorf("platforms = %v", result.Platforms)
	}
	if result.Manifest.Build != nil || result.Manifest.Artifact != nil {
		t.Errorf("embedded manifest retained authoring hints: %+v", result.Manifest)
	}

	extracted := filepath.Join(t.TempDir(), "archive")
	if err := capabilityruntime.ExtractTarGz(result.ArchivePath, extracted); err != nil {
		t.Fatalf("ExtractTarGz: %v", err)
	}
	embedded, err := capabilityruntime.ReadManifest(filepath.Join(extracted, capabilityrt.ManifestFile))
	if err != nil {
		t.Fatalf("ReadManifest: %v", err)
	}
	if embedded.Build != nil || embedded.Artifact != nil {
		t.Errorf("archive manifest retained authoring hints: %+v", embedded)
	}
	if err := embedded.ValidateRelease(); err != nil {
		t.Errorf("embedded manifest is not release-ready: %v", err)
	}
	payload, err := os.ReadFile(filepath.Join(extracted, "runtime-bin"))
	if err != nil || string(payload) != string(packPayload) {
		t.Fatalf("embedded payload = %q, err %v", payload, err)
	}

	// An explicit matrix that exactly matches the manifest is accepted and
	// produces the same canonical bytes.
	explicit, err := capabilityruntime.Pack(capabilityruntime.PackOptions{
		SourceDir: root,
		OutputDir: filepath.Join(t.TempDir(), "dist"),
		Platforms: []string{capabilityrt.HostPlatform()},
	})
	if err != nil {
		t.Fatalf("Pack with explicit platform: %v", err)
	}
	if explicit.Digest != result.Digest {
		t.Errorf("explicit matrix changed archive digest: %q vs %q", explicit.Digest, result.Digest)
	}
}

func TestPackValidatesReleaseInputs(t *testing.T) {
	cases := []struct {
		name         string
		prepare      func(t *testing.T, root string, m *capabilityrt.Manifest) []string
		wantSentinel error
	}{
		{
			name: "authoring hints",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				m.Build = &capabilityrt.ManifestBuild{Command: "go build ."}
				m.Artifact = &capabilityrt.ManifestArtifact{Path: "runtime-bin"}
				writeReleaseManifest(t, root, m)
				return nil
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "missing checksum",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				platform := capabilityrt.HostPlatform()
				entry := m.Platforms[platform]
				entry.SHA256 = ""
				m.Platforms[platform] = entry
				writeReleaseManifest(t, root, m)
				return nil
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "empty platform matrix",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				m.Platforms = map[string]capabilityrt.Platform{}
				writeReleaseManifest(t, root, m)
				return nil
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "unknown protocol",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				m.Runtime.Protocol = "not-a-protocol"
				writeReleaseManifest(t, root, m)
				return nil
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "missing artifact file",
			prepare: func(t *testing.T, root string, _ *capabilityrt.Manifest) []string {
				if err := os.Remove(filepath.Join(root, "runtime-bin")); err != nil {
					t.Fatal(err)
				}
				return nil
			},
		},
		{
			name: "wrong artifact checksum",
			prepare: func(t *testing.T, root string, _ *capabilityrt.Manifest) []string {
				if err := os.WriteFile(filepath.Join(root, "runtime-bin"), []byte("tampered"), 0o755); err != nil {
					t.Fatal(err)
				}
				return nil
			},
			wantSentinel: capabilityruntime.ErrChecksumMismatch,
		},
		{
			name: "entrypoint not declared",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				m.Runtime.Entrypoint = "missing-bin"
				writeReleaseManifest(t, root, m)
				return nil
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "nested artifact path",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "bin", "runtime-bin"), packPayload, 0o755); err != nil {
					t.Fatal(err)
				}
				m.Runtime.Entrypoint = "bin/runtime-bin"
				m.Platforms[capabilityrt.HostPlatform()] = capabilityrt.Platform{
					Artifact: "bin/runtime-bin",
					SHA256:   artifact.DigestBytes(packPayload),
				}
				writeReleaseManifest(t, root, m)
				return nil
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "unknown requested platform",
			prepare: func(_ *testing.T, _ string, _ *capabilityrt.Manifest) []string {
				return []string{"mars-amd64"}
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "duplicate requested platform",
			prepare: func(_ *testing.T, _ string, _ *capabilityrt.Manifest) []string {
				return []string{capabilityrt.HostPlatform(), capabilityrt.HostPlatform()}
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
		{
			name: "partial requested matrix",
			prepare: func(t *testing.T, root string, m *capabilityrt.Manifest) []string {
				const other = "example-other-amd64"
				if err := os.WriteFile(filepath.Join(root, "second-bin"), packPayload, 0o755); err != nil {
					t.Fatal(err)
				}
				m.Platforms[other] = capabilityrt.Platform{Artifact: "second-bin", SHA256: artifact.DigestBytes(packPayload)}
				writeReleaseManifest(t, root, m)
				return []string{capabilityrt.HostPlatform()}
			},
			wantSentinel: capabilityruntime.ErrManifestInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, m := writeReleaseSource(t, "example:echo", "1.0.0")
			requested := tc.prepare(t, root, m)
			_, err := capabilityruntime.Pack(capabilityruntime.PackOptions{
				SourceDir: root,
				OutputDir: filepath.Join(t.TempDir(), "dist"),
				Platforms: requested,
			})
			if err == nil {
				t.Fatal("Pack succeeded for invalid release input")
			}
			if tc.wantSentinel != nil && !errors.Is(err, tc.wantSentinel) {
				t.Errorf("error = %v, want %v", err, tc.wantSentinel)
			}
		})
	}

	if _, err := capabilityruntime.Pack(capabilityruntime.PackOptions{}); err == nil {
		t.Error("Pack succeeded with an empty source directory")
	}
}

func TestPackArchiveRoundTripsThroughInstaller(t *testing.T) {
	root, _ := writeReleaseSource(t, "example:echo-roundtrip", "1.0.0")
	result, err := capabilityruntime.Pack(capabilityruntime.PackOptions{
		SourceDir: root,
		OutputDir: filepath.Join(t.TempDir(), "dist"),
	})
	if err != nil {
		t.Fatalf("Pack: %v", err)
	}
	verified, err := capabilityruntime.Verify(capabilityruntime.VerifyOptions{
		Path:           result.ArchivePath,
		ExpectedDigest: result.Digest,
	})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if verified.Type != result.Type || verified.Version != result.Version || verified.Digest != result.Digest {
		t.Fatalf("verify result disagrees with pack result: %+v", verified)
	}

	store, err := execstore.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	installer := &capabilityruntime.Installer{
		Store:      store,
		Downloader: capabilityruntime.NewHTTPDownloader(),
	}
	installed, err := installer.Install(context.Background(), &capabilityruntime.Package{
		Type:     result.Type,
		Version:  result.Version,
		Registry: "local",
		Artifact: capabilityruntime.Artifact{
			URL:    "file://" + result.ArchivePath,
			Name:   filepath.Base(result.ArchivePath),
			SHA256: result.Digest,
		},
	})
	if err != nil {
		t.Fatalf("Install packed archive: %v", err)
	}
	entry := filepath.Join(installed.Installed.RootDir, filepath.FromSlash(installed.Installed.Runtime.Entrypoint))
	payload, err := os.ReadFile(entry)
	if err != nil || string(payload) != string(packPayload) {
		t.Fatalf("installed payload = %q, err %v", payload, err)
	}
	info, err := os.Stat(entry)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Error("installed entrypoint lost its executable bit")
	}
	m, err := installed.Installed.Manifest()
	if err != nil {
		t.Fatalf("installed manifest: %v", err)
	}
	if m.Build != nil || m.Artifact != nil {
		t.Errorf("installed manifest retained authoring hints: %+v", m)
	}
	if got := installedTreeDigest(t, installed.Installed.RootDir); got != installed.Installed.Digest {
		t.Errorf("installed digest %q does not reproduce tree %q", installed.Installed.Digest, got)
	}
}
