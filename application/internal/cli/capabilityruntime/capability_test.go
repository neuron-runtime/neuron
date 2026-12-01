package capabilityruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/config"
	"github.com/neuron-runtime/neuron/application/internal/runtimectl"
	"github.com/spf13/cobra"
)

func executeCommand(t *testing.T, cmd *cobra.Command, ctx context.Context, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	if ctx != nil {
		cmd.SetContext(ctx)
	}
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func stubPack(t *testing.T, fn func(capabilityruntime.PackOptions) (*capabilityruntime.PackResult, error)) {
	t.Helper()
	previous := packArchive
	packArchive = fn
	t.Cleanup(func() { packArchive = previous })
}

func stubVerify(t *testing.T, fn func(capabilityruntime.VerifyOptions) (*capabilityruntime.VerifyResult, error)) {
	t.Helper()
	previous := verifyPackage
	verifyPackage = fn
	t.Cleanup(func() { verifyPackage = previous })
}

func fakePackResult() *capabilityruntime.PackResult {
	return &capabilityruntime.PackResult{
		Type:        "example:echo",
		Version:     "1.2.0",
		ArchivePath: "/tmp/example-echo-1.2.0-capability-runtime.neuron.tar.gz",
		Digest:      "abc123",
		Platforms:   []string{"linux/amd64", "darwin/arm64"},
	}
}

func fakeVerifyResult(path string) *capabilityruntime.VerifyResult {
	return &capabilityruntime.VerifyResult{
		Type:      "example:echo",
		Version:   "1.2.0",
		Path:      path,
		Digest:    "abc123",
		Platforms: []string{"linux/amd64"},
	}
}

func TestCanonicalGroupExposesAllDomainOperations(t *testing.T) {
	tree := New()
	cases := []struct {
		args    []string
		name    string
		wantRes []string
	}{
		{[]string{"list"}, "list", nil},
		{[]string{"inspect", "example:echo@1.2.0"}, "inspect", []string{"example:echo@1.2.0"}},
		{[]string{"build"}, "build", nil},
		{[]string{"pack", "example:echo@1.2.0"}, "pack", []string{"example:echo@1.2.0"}},
		{[]string{"verify", "package.tar.gz"}, "verify", []string{"package.tar.gz"}},
	}
	for _, tc := range cases {
		cmd, rest, err := tree.Find(tc.args)
		if err != nil {
			t.Fatalf("Find(%v): %v", tc.args, err)
		}
		if cmd.Name() != tc.name {
			t.Errorf("Find(%v) resolved %q, want %q", tc.args, cmd.Name(), tc.name)
		}
		if len(rest) != len(tc.wantRes) {
			t.Errorf("Find(%v) left %v unresolved, want %v", tc.args, rest, tc.wantRes)
			continue
		}
		for i, want := range tc.wantRes {
			if rest[i] != want {
				t.Errorf("Find(%v) left %v unresolved, want %v", tc.args, rest, tc.wantRes)
				break
			}
		}
	}
}

func TestDeprecatedAliasResolvesTheSameOperations(t *testing.T) {
	alias := NewDeprecatedAlias()
	for _, tc := range []struct {
		args    []string
		name    string
		wantRes []string
	}{
		{[]string{"runtime", "list"}, "list", nil},
		{[]string{"runtime", "build"}, "build", nil},
		{[]string{"runtime", "pack", "example:echo@1.2.0"}, "pack", []string{"example:echo@1.2.0"}},
		{[]string{"runtime", "verify", "package.tar.gz"}, "verify", []string{"package.tar.gz"}},
	} {
		cmd, rest, err := alias.Find(tc.args)
		if err != nil {
			t.Fatalf("Find(%v): %v", tc.args, err)
		}
		if cmd.Name() != tc.name {
			t.Errorf("Find(%v) resolved %q, want %q", tc.args, cmd.Name(), tc.name)
		}
		if len(rest) != len(tc.wantRes) {
			t.Errorf("Find(%v) left %v unresolved, want %v", tc.args, rest, tc.wantRes)
			continue
		}
		for i, want := range tc.wantRes {
			if rest[i] != want {
				t.Errorf("Find(%v) left %v unresolved, want %v", tc.args, rest, tc.wantRes)
				break
			}
		}
	}

	// The accidental `capability list` form must stay unresolved.
	if _, _, err := alias.Find([]string{"list"}); err == nil {
		t.Error("deprecated alias resolved `capability list`; list must live under runtime")
	}
}

func TestPackWiresOptionsAndWritesStructuredOutput(t *testing.T) {
	source := t.TempDir()
	var got capabilityruntime.PackOptions
	stubPack(t, func(opts capabilityruntime.PackOptions) (*capabilityruntime.PackResult, error) {
		got = opts
		return fakePackResult(), nil
	})

	stdout, stderr, err := executeCommand(t, New(), nil,
		"pack", "example:echo@1.2.0",
		"--source", source,
		"--platform", "linux/amd64",
		"--platform", "darwin/arm64",
		"--format", "json")
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if stderr != "" {
		t.Errorf("pack progress/error on stderr: %q", stderr)
	}
	if got.SourceDir != source || got.OutputDir != source {
		t.Errorf("pack directories = %q/%q, want %q", got.SourceDir, got.OutputDir, source)
	}
	if len(got.Platforms) != 2 || got.Platforms[0] != "linux/amd64" || got.Platforms[1] != "darwin/arm64" {
		t.Errorf("pack platforms = %v, want the two repeated --platform values", got.Platforms)
	}
	var decoded packOutput
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("pack stdout is not JSON: %v\n%s", err, stdout)
	}
	if decoded.Digest != "abc123" || decoded.Archive != fakePackResult().ArchivePath || decoded.Type != "example:echo" {
		t.Errorf("pack JSON = %+v", decoded)
	}
}

func TestPackDefaultsToTextOutput(t *testing.T) {
	stubPack(t, func(capabilityruntime.PackOptions) (*capabilityruntime.PackResult, error) {
		return fakePackResult(), nil
	})
	stdout, stderr, err := executeCommand(t, New(), nil, "pack", "example:echo@1.2.0", "--source", t.TempDir())
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if stderr != "" {
		t.Errorf("pack progress/error on stderr: %q", stderr)
	}
	for _, want := range []string{"name: example:echo\n", "version: 1.2.0\n", "digest: abc123\n", "archive: "} {
		if !strings.Contains(stdout, want) {
			t.Errorf("pack text output %q does not contain %q", stdout, want)
		}
	}
	if strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Errorf("pack default output is JSON: %s", stdout)
	}
}

func TestPackRejectsInvalidArguments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	called := false
	stubPack(t, func(capabilityruntime.PackOptions) (*capabilityruntime.PackResult, error) {
		called = true
		return fakePackResult(), nil
	})

	cases := [][]string{
		{},
		{"example:echo@1.2.0", "extra"},
		{"example:echo"},
		{"example:echo@1.2.0", "--format", "yaml"},
		{"example:echo@1.2.0", "--source", file},
	}
	for _, args := range cases {
		stdout, _, err := executeCommand(t, New(), nil, append([]string{"pack"}, args...)...)
		if err == nil {
			t.Errorf("pack %v succeeded, want argument validation error", args)
		}
		if stdout != "" {
			t.Errorf("pack %v wrote %q to stdout on failure", args, stdout)
		}
	}
	if called {
		t.Error("pack handler ran despite invalid arguments")
	}
}

func TestVerifyWiresOptionsAndFormats(t *testing.T) {
	var got capabilityruntime.VerifyOptions
	stubVerify(t, func(opts capabilityruntime.VerifyOptions) (*capabilityruntime.VerifyResult, error) {
		got = opts
		return fakeVerifyResult(opts.Path), nil
	})

	digest := strings.Repeat("a", 64)
	stdout, stderr, err := executeCommand(t, New(), nil, "verify", "package.tar.gz", digest, "--format", "json")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if stderr != "" {
		t.Errorf("verify progress/error on stderr: %q", stderr)
	}
	if got.Path != "package.tar.gz" || got.ExpectedDigest != digest {
		t.Errorf("verify options = %+v", got)
	}
	var decoded verifyOutput
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("verify stdout is not JSON: %v\n%s", err, stdout)
	}
	if decoded.Digest != "abc123" || decoded.Path != "package.tar.gz" || decoded.Type != "example:echo" {
		t.Errorf("verify JSON = %+v", decoded)
	}
}

func TestVerifyDefaultsToTextAndOptionalDigest(t *testing.T) {
	var got capabilityruntime.VerifyOptions
	stubVerify(t, func(opts capabilityruntime.VerifyOptions) (*capabilityruntime.VerifyResult, error) {
		got = opts
		return fakeVerifyResult(opts.Path), nil
	})
	stdout, stderr, err := executeCommand(t, New(), nil, "verify", "package.tar.gz")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if stderr != "" {
		t.Errorf("verify progress/error on stderr: %q", stderr)
	}
	if got.ExpectedDigest != "" {
		t.Errorf("expected digest = %q, want empty", got.ExpectedDigest)
	}
	for _, want := range []string{"name: example:echo\n", "digest: abc123\n", "path: package.tar.gz\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("verify text output %q does not contain %q", stdout, want)
		}
	}
	if strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Errorf("verify default output is JSON: %s", stdout)
	}
}

func TestVerifyRejectsInvalidArguments(t *testing.T) {
	called := false
	stubVerify(t, func(capabilityruntime.VerifyOptions) (*capabilityruntime.VerifyResult, error) {
		called = true
		return fakeVerifyResult("package.tar.gz"), nil
	})
	for _, args := range [][]string{{}, {"a", "b", "c"}, {"a", "--format", "xml"}} {
		stdout, _, err := executeCommand(t, New(), nil, append([]string{"verify"}, args...)...)
		if err == nil {
			t.Errorf("verify %v succeeded, want argument validation error", args)
		}
		if stdout != "" {
			t.Errorf("verify %v wrote %q to stdout on failure", args, stdout)
		}
	}
	if called {
		t.Error("verify handler ran despite invalid arguments")
	}
}

func TestDeprecatedAliasPrintsNoticeOnStderrOnly(t *testing.T) {
	stubVerify(t, func(capabilityruntime.VerifyOptions) (*capabilityruntime.VerifyResult, error) {
		return fakeVerifyResult("package.tar.gz"), nil
	})
	stdout, stderr, err := executeCommand(t, NewDeprecatedAlias(), nil, "runtime", "verify", "package.tar.gz")
	if err != nil {
		t.Fatalf("deprecated verify: %v", err)
	}
	if !strings.Contains(stderr, deprecatedAliasNotice) {
		t.Errorf("deprecation notice missing from stderr: %q", stderr)
	}
	if strings.Contains(stdout, "deprecated") {
		t.Errorf("deprecation notice leaked into stdout: %q", stdout)
	}
	if !strings.Contains(stdout, "digest: abc123") {
		t.Errorf("deprecated alias did not produce the result on stdout: %q", stdout)
	}
}

func TestVerifyErrorsAreScrubbedAndKeepTheirCause(t *testing.T) {
	cause := errors.New("registry refused")
	stubVerify(t, func(capabilityruntime.VerifyOptions) (*capabilityruntime.VerifyResult, error) {
		return nil, fmt.Errorf("download https://user:topsecret@example.com/path?token=abcdef&x=1: %w", cause)
	})
	stdout, _, err := executeCommand(t, New(), nil, "verify", "package.tar.gz")
	if err == nil {
		t.Fatal("verify succeeded, want the scrubbed error")
	}
	for _, secret := range []string{"topsecret", "abcdef", "user:"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks %q: %s", secret, err)
		}
	}
	if !strings.Contains(err.Error(), "https://***@example.com/path?token=***") {
		t.Errorf("error does not keep scrubbed URL context: %s", err)
	}
	if !errors.Is(err, cause) {
		t.Error("scrubbed error lost its cause")
	}
	if stdout != "" {
		t.Errorf("error path wrote %q to stdout", stdout)
	}
}

func TestBuildWiresCacheOptionsAndScrubsStatus(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	projectDir := t.TempDir()
	cfg := config.Config{
		ProjectDir: projectDir,
		Dev:        config.DevConfig{MaxWorkers: 3},
	}

	previous := buildLocalRuntimes
	t.Cleanup(func() { buildLocalRuntimes = previous })
	var got runtimectl.BuildOptions
	buildLocalRuntimes = func(_ context.Context, _ *runtimectl.Catalog, opts runtimectl.BuildOptions) (*runtimectl.BuildReport, error) {
		got = opts
		opts.Status("example:echo", "1.2.0", "failed: GET https://u:p@example.com/x?token=secret")
		return &runtimectl.BuildReport{}, nil
	}

	stdout, stderr, err := executeCommand(t, New(), config.NewContext(context.Background(), cfg), "build", "--force")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !got.Force || got.ProjectRoot != projectDir || got.MaxWorkers != 3 {
		t.Errorf("build options = %+v", got)
	}
	if strings.Contains(stderr, "secret") || strings.Contains(stderr, "u:p") {
		t.Errorf("build progress leaked credentials: %q", stderr)
	}
	if !strings.Contains(stderr, "https://***@example.com/x?token=***") {
		t.Errorf("build progress lost scrubbed context: %q", stderr)
	}
	if stdout != "" {
		t.Errorf("build wrote %q to stdout", stdout)
	}
}
