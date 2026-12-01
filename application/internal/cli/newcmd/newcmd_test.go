package newcmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

func TestGenerateCapabilityRuntimeNestedName(t *testing.T) {
	dir := t.TempDir()
	description := "nested \"runtime\" with a tab\tand unicode ✓"
	if err := generateCapabilityRuntime(context.Background(), "team:svc:echo", dir, description, "echo.call"); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "neuron", "capabilityRuntimes", "team", "svc", "echo", "1.0.0")
	wantFiles := []string{"build.sh", "echo.go", "go.mod", "go.sum", "runtime.json"}
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatal(err)
	}
	var gotFiles []string
	for _, entry := range entries {
		gotFiles = append(gotFiles, entry.Name())
	}
	if strings.Join(gotFiles, ",") != strings.Join(wantFiles, ",") {
		t.Fatalf("generated files = %v, want %v", gotFiles, wantFiles)
	}

	mainSource := readGenerated(t, target, "echo.go")
	for _, want := range []string{
		`executor "github.com/neuron-runtime/neuron/packages/executor-sdks/golang"`,
		`capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"`,
		`log.Printf("Initializing %s capability runtime", "team:svc:echo")`,
		"capabilityrt.ProtocolV1",
		`"capability": "echo.call"`,
	} {
		if !strings.Contains(mainSource, want) {
			t.Errorf("generated Go source does not contain %q:\n%s", want, mainSource)
		}
	}
	for _, legacy := range []string{"bufio.NewScanner", "neuron/capability-runtime-v1-json", "type Request struct"} {
		if strings.Contains(mainSource, legacy) {
			t.Errorf("generated Go source still contains legacy protocol code %q", legacy)
		}
	}

	rawManifest := readGenerated(t, target, "runtime.json")
	var manifest capabilityrt.Manifest
	if err := json.Unmarshal([]byte(rawManifest), &manifest); err != nil {
		t.Fatalf("decode generated manifest: %v", err)
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("generated manifest is invalid: %v", err)
	}
	if manifest.Metadata.Name != "team:svc:echo" || manifest.Metadata.Version != "1.0.0" || manifest.Metadata.Description != description {
		t.Errorf("metadata = %#v, want nested name, version and escaped description", manifest.Metadata)
	}
	if manifest.Runtime.Protocol != capabilityrt.ProtocolV1 {
		t.Errorf("protocol = %q, want %q", manifest.Runtime.Protocol, capabilityrt.ProtocolV1)
	}
	if manifest.Runtime.Type != "process" || manifest.Runtime.Entrypoint != "echo" {
		t.Errorf("runtime = %#v, want a process runtime with the last path segment as entrypoint", manifest.Runtime)
	}
	if len(manifest.Capabilities) != 1 || manifest.Capabilities[0] != "echo.call" {
		t.Errorf("capabilities = %v, want [echo.call]", manifest.Capabilities)
	}
	if manifest.Artifact == nil || manifest.Artifact.Path != "echo" {
		t.Errorf("artifact = %#v, want the single produced binary", manifest.Artifact)
	}
	if manifest.Build == nil || manifest.Build.Command != "./build.sh" {
		t.Errorf("build = %#v, want ./build.sh", manifest.Build)
	}
	platform := capabilityrt.HostPlatform()
	if len(manifest.Platforms) != 1 || manifest.Platforms[platform].Artifact != "echo" {
		t.Errorf("platforms = %#v, want exactly %q -> echo", manifest.Platforms, platform)
	}
	if manifest.Platforms[platform].SHA256 != "" || strings.Contains(rawManifest, "sha256") {
		t.Errorf("local authoring manifest must omit artifact checksums: %s", rawManifest)
	}

	goMod := readGenerated(t, target, "go.mod")
	if !strings.Contains(goMod, "module github.com/team/svc/echo") {
		t.Errorf("generated module path is wrong:\n%s", goMod)
	}
	if !strings.Contains(goMod, "go "+sdkGoVersion(t)) {
		t.Errorf("generated go.mod does not use the SDK Go version:\n%s", goMod)
	}
	if !strings.Contains(goMod, sdkModulePath+" v0.0.0") {
		t.Errorf("generated go.mod does not require the official SDK:\n%s", goMod)
	}
	for _, want := range []string{
		"replace " + sdkModulePath + " => " + moduleRoot(t, "packages/executor-sdks/golang"),
		"replace " + sharedModulePath + " => " + moduleRoot(t, "shared"),
		"not portable",
		"Removal condition",
	} {
		if !strings.Contains(goMod, want) {
			t.Errorf("generated go.mod does not contain %q:\n%s", want, goMod)
		}
	}
	if strings.Contains(goMod, "=> ../../") {
		t.Errorf("generated go.mod still uses a repository-relative replace:\n%s", goMod)
	}
	if got := readGenerated(t, target, "go.sum"); got != string(readFile(t, filepath.Join(moduleRoot(t, "packages/executor-sdks/golang"), "go.sum"))) {
		t.Error("generated go.sum does not match the SDK checksum file")
	}
}

func TestGenerateCapabilityRuntimeRejectsUnsafeNames(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"echo", "at least one"},
		{":echo", "segment is empty"},
		{"owner:", "segment is empty"},
		{"owner:..", "reserved"},
		{"owner:../escape", "unsupported character"},
		{"../owner:echo", "unsupported character"},
		{"/owner:echo", "unsupported character"},
		{`owner:bad"name`, "unsupported character"},
		{"owner:bad name", "unsupported character"},
		{"owner:echo", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			err := generateCapabilityRuntime(context.Background(), tc.name, dir, "", "")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("valid nested name rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "neuron")); !os.IsNotExist(err) {
				t.Errorf("generation created files before rejecting name: stat error %v", err)
			}
		})
	}
}

func TestGenerateCapabilityRuntimeRejectsUnsafeCapabilityName(t *testing.T) {
	dir := t.TempDir()
	err := generateCapabilityRuntime(context.Background(), "owner:echo", dir, "", `bad"capability`)
	if err == nil || !strings.Contains(err.Error(), "invalid capability name") {
		t.Fatalf("error = %v, want invalid capability name", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "neuron")); !os.IsNotExist(err) {
		t.Errorf("generation created files before rejecting capability name: stat error %v", err)
	}
}

func TestGenerateCapabilityRuntimePreflightsConflicts(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, target string)
		want    string
	}{
		{
			name: "generated file",
			prepare: func(t *testing.T, target string) {
				writeGenerated(t, filepath.Join(target, "go.mod"), "stale")
			},
			want: "go.mod already exists",
		},
		{
			name: "release workflow",
			prepare: func(t *testing.T, target string) {
				writeGenerated(t, filepath.Join(target, ".github", "workflows", "release.yml"), "stale")
			},
			want: "release.yml already exists",
		},
		{
			name: "directory is a file",
			prepare: func(t *testing.T, target string) {
				writeGenerated(t, target, "stale")
			},
			want: "exists but is not a directory",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "neuron", "capabilityRuntimes", "owner", "echo", "1.0.0")
			tc.prepare(t, target)

			err := generateCapabilityRuntime(context.Background(), "owner:echo", dir, "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(target, "runtime.json")); err == nil {
				t.Error("preflight wrote into the target after detecting a conflict")
			}
		})
	}
}

func TestCapabilityRuntimeHelpDescribesCanonicalProtocol(t *testing.T) {
	cmd, _, err := New().Find([]string{"capability-runtime"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{capabilityrt.ProtocolV1, "not portable"} {
		if !strings.Contains(cmd.Long, want) {
			t.Errorf("command help does not mention %q: %s", want, cmd.Long)
		}
	}
}

func readGenerated(t *testing.T, dir, name string) string {
	t.Helper()
	return string(readFile(t, filepath.Join(dir, name)))
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeGenerated(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repoRoot resolves the source tree independently of the generator's runtime.Caller.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../../../")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func moduleRoot(t *testing.T, rel string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func sdkGoVersion(t *testing.T) string {
	t.Helper()
	for _, line := range strings.Split(string(readFile(t, filepath.Join(moduleRoot(t, "packages/executor-sdks/golang"), "go.mod"))), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	t.Fatal("SDK go.mod has no Go version")
	return ""
}
