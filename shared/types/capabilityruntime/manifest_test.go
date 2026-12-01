package capabilityruntime

import (
	"strings"
	"testing"
)

func TestPackageArchiveName(t *testing.T) {
	cases := []struct {
		name, version string
		want          string
	}{
		{"github:read", "1.2.0", "github-read-1.2.0" + PackageArchiveSuffix},
		{"example:echo", "1.0.0", "example-echo-1.0.0" + PackageArchiveSuffix},
		{"neuron-runtime/github:read", "v1.0.0", "neuron-runtime-github-read-v1.0.0" + PackageArchiveSuffix},
		{"  github:read  ", " 2.0.0 ", "github-read-2.0.0" + PackageArchiveSuffix},
	}
	for _, tc := range cases {
		if got := PackageArchiveName(tc.name, tc.version); got != tc.want {
			t.Errorf("PackageArchiveName(%q, %q) = %q, want %q", tc.name, tc.version, got, tc.want)
		}
	}
}

func TestPackageArchiveConstants(t *testing.T) {
	if !strings.HasSuffix(PackageArchiveSuffix, ".tar.gz") {
		t.Errorf("PackageArchiveSuffix %q must end in .tar.gz", PackageArchiveSuffix)
	}
	if PackageArchiveName("a", "1") == "" {
		t.Error("PackageArchiveName must never return an empty name")
	}
}

// releaseTestManifest is valid under both validators: an installed-style
// manifest with a prebuilt artifact and a hex checksum.
func releaseTestManifest() *Manifest {
	return &Manifest{
		APIVersion: APIVersion,
		Kind:       Kind,
		Metadata:   ManifestMetadata{Name: "example:echo", Version: "1.0.0"},
		Runtime: ManifestRuntime{
			Type:       RuntimeKindProcess,
			Entrypoint: "bin/echo",
			Protocol:   ProtocolV1,
		},
		Capabilities: []string{"echo"},
		Platforms: map[string]Platform{
			HostPlatform(): {Artifact: "echo", SHA256: strings.Repeat("a", 64)},
		},
	}
}

func TestManifestValidateNil(t *testing.T) {
	var m *Manifest
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "manifest is nil") {
		t.Errorf("nil manifest: err = %v, want a nil-manifest error", err)
	}
	if err := m.ValidateRelease(); err == nil || !strings.Contains(err.Error(), "manifest is nil") {
		t.Errorf("nil release manifest: err = %v, want a nil-manifest error", err)
	}
}

// TestManifestValidateRejectsUnsafeFields covers every universal rule. Each
// case mutates one field of an otherwise valid manifest so the failure is
// attributable to that rule alone.
func TestManifestValidateRejectsUnsafeFields(t *testing.T) {
	validChecksum := strings.Repeat("a", 64)
	cases := []struct {
		name   string
		mutate func(*Manifest)
		want   string
	}{
		{"unsupported apiVersion", func(m *Manifest) { m.APIVersion = "neuron/v2" }, "apiVersion"},
		{"unsupported kind", func(m *Manifest) { m.Kind = "Other" }, "kind"},
		{"missing name", func(m *Manifest) { m.Metadata.Name = "" }, "metadata.name is required"},
		{"unsafe name", func(m *Manifest) { m.Metadata.Name = "../evil:read" }, "metadata.name"},
		{"missing version", func(m *Manifest) { m.Metadata.Version = "" }, "metadata.version is required"},
		{"unsafe version", func(m *Manifest) { m.Metadata.Version = "../1.0.0" }, "metadata.version"},
		{"missing runtime type", func(m *Manifest) { m.Runtime.Type = "" }, "runtime.type is required"},
		{"unknown runtime type", func(m *Manifest) { m.Runtime.Type = "bare-metal" }, "unknown runtime.type"},
		{"unknown protocol", func(m *Manifest) { m.Runtime.Protocol = "neuron/runtime-v99" }, "unknown runtime.protocol"},
		{"missing entrypoint", func(m *Manifest) { m.Runtime.Entrypoint = "" }, "runtime.entrypoint is required"},
		{"absolute entrypoint", func(m *Manifest) { m.Runtime.Entrypoint = "/bin/echo" }, "runtime.entrypoint"},
		{"traversal entrypoint", func(m *Manifest) { m.Runtime.Entrypoint = "bin/../echo" }, "runtime.entrypoint"},
		{"backslash entrypoint", func(m *Manifest) { m.Runtime.Entrypoint = `bin\echo` }, "runtime.entrypoint"},
		{"no capabilities", func(m *Manifest) { m.Capabilities = nil }, "at least one capability"},
		{"empty capability", func(m *Manifest) { m.Capabilities = []string{""} }, "capabilities[0] is empty"},
		{"duplicate capability", func(m *Manifest) { m.Capabilities = []string{"echo", "echo"} }, "duplicate capability"},
		{"unsafe platform key", func(m *Manifest) {
			m.Platforms = map[string]Platform{"../evil": {Artifact: "echo"}}
		}, "platform key"},
		{"missing platform artifact", func(m *Manifest) {
			m.Platforms = map[string]Platform{HostPlatform(): {SHA256: validChecksum}}
		}, "artifact is required"},
		{"unsafe platform artifact", func(m *Manifest) {
			m.Platforms = map[string]Platform{HostPlatform(): {Artifact: "../echo"}}
		}, ".artifact"},
		{"short checksum", func(m *Manifest) {
			m.Platforms = map[string]Platform{HostPlatform(): {Artifact: "echo", SHA256: "deadbeef"}}
		}, "sha256"},
		{"non-hex checksum", func(m *Manifest) {
			m.Platforms = map[string]Platform{HostPlatform(): {Artifact: "echo", SHA256: strings.Repeat("z", 64)}}
		}, "sha256"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := releaseTestManifest()
			tc.mutate(m)
			err := m.Validate()
			if err == nil {
				t.Fatalf("Validate accepted an invalid manifest: %+v", m)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// TestManifestValidateAllowsLocalAuthoring proves the strict validator does
// not require release-only fields: a source manifest may omit platforms,
// checksums, and protocol while still being installable locally.
func TestManifestValidateAllowsLocalAuthoring(t *testing.T) {
	m := releaseTestManifest()
	m.Platforms = nil
	m.Runtime.Protocol = ""
	if err := m.Validate(); err != nil {
		t.Fatalf("local authoring manifest rejected by Validate: %v", err)
	}
	if err := m.ValidateRelease(); err == nil || !strings.Contains(err.Error(), "platforms are required") {
		t.Errorf("local authoring manifest release error = %v, want a platforms requirement", err)
	}
}

// TestValidateReleaseSeparatesReleaseRules proves ValidateRelease is a strict
// superset of Validate and that checksum syntax has a single authoritative
// implementation: ValidateRelease only adds the requirement that a checksum
// be present.
func TestValidateReleaseSeparatesReleaseRules(t *testing.T) {
	m := releaseTestManifest()
	if err := m.ValidateRelease(); err != nil {
		t.Fatalf("valid release rejected: %v", err)
	}
	m.Platforms[HostPlatform()] = Platform{Artifact: "echo", SHA256: "sha256:" + strings.Repeat("b", 64)}
	if err := m.ValidateRelease(); err != nil {
		t.Errorf("prefixed sha256 rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Manifest)
		want   string
	}{
		{"base validation still applies", func(m *Manifest) { m.APIVersion = "neuron/v2" }, "apiVersion"},
		{"no platforms", func(m *Manifest) { m.Platforms = nil }, "platforms are required"},
		{"missing checksum", func(m *Manifest) {
			m.Platforms = map[string]Platform{HostPlatform(): {Artifact: "echo"}}
		}, "sha256 is required"},
		{"malformed checksum", func(m *Manifest) {
			m.Platforms = map[string]Platform{HostPlatform(): {Artifact: "echo", SHA256: "deadbeef"}}
		}, "not a valid sha256"},
		{"build hint in release", func(m *Manifest) { m.Build = &ManifestBuild{Command: "go build"} }, "build and artifact hints"},
		{"artifact hint in release", func(m *Manifest) { m.Artifact = &ManifestArtifact{Path: "echo"} }, "build and artifact hints"},
		{"wasm runtime without wasm platform", func(m *Manifest) { m.Runtime.Type = RuntimeKindWasm }, `requires a "wasm32-wasi" platform`},
		{"native runtime without native platform", func(m *Manifest) {
			m.Platforms = map[string]Platform{PlatformWasm: {Artifact: "echo.wasm", SHA256: strings.Repeat("a", 64)}}
		}, "requires a native platform"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := releaseTestManifest()
			tc.mutate(m)
			err := m.ValidateRelease()
			if err == nil {
				t.Fatalf("ValidateRelease accepted an invalid release: %+v", m)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ValidateRelease error %q does not mention %q", err, tc.want)
			}
		})
	}
}
