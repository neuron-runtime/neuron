package build

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/compiler/manifest"
	"github.com/neuron-runtime/neuron/application/config"
	"github.com/neuron-runtime/neuron/application/project"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

func testConfig() config.Config {
	return config.Config{
		CapabilityRuntimes: config.CapabilityRuntimesConfig{
			DefaultRegistries: []string{"local"},
			Registries: []config.CapabilityRuntimeRegistry{
				{Name: "local", URL: "./capabilityRuntimes"},
			},
		},
		Runtime: config.RuntimeConfig{
			Execution: config.ExecutionConfig{Mode: "wait", Timeout: "30m"},
			Workers:   config.WorkerConfig{Min: 1, Max: 4},
		},
		Inspector: config.InspectorConfig{Enabled: true, Address: "127.0.0.1:7433"},
	}
}

func testM() *manifest.Assembly {
	return &manifest.Assembly{
		Capabilities: []manifest.Capability{
			{
				Name: "hello",
				CapabilityRuntime: manifest.CapabilityRuntimeSpec{
					Name:     "example:echo",
					Version:  "^1.0.0",
					Registry: "local",
				},
			},
		},
	}
}

// TestBuildCommandExposesForceFlag pins the explicit `neuron build --force`
// surface. The same flag set is read by Handler, so a registered flag is what
// makes --force reach the build pipeline.
func TestBuildCommandExposesForceFlag(t *testing.T) {
	cmd := New()
	flag := cmd.Flags().Lookup("force")
	if flag == nil {
		t.Fatal("`neuron build` has no explicit --force flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("--force default = %q, want false", flag.DefValue)
	}
	if err := cmd.Flags().Set("force", "true"); err != nil {
		t.Fatalf("set --force: %v", err)
	}
	forced, err := cmd.Flags().GetBool("force")
	if err != nil || !forced {
		t.Fatalf("GetBool(force) = %v, %v; want true", forced, err)
	}
}

func TestBuildExecutionConfigurations(t *testing.T) {
	ec := buildExecutionConfigurations(testConfig(), testM())

	if len(ec.CapabilityRuntimeRegistries) != 1 || ec.CapabilityRuntimeRegistries[0].Name != "local" {
		t.Fatalf("registries = %#v, want the configured local registry", ec.CapabilityRuntimeRegistries)
	}
	if ec.Runtime.Execution.Mode != "wait" || ec.Runtime.Execution.Timeout != "30m" {
		t.Errorf("runtime = %#v, want mode/execution from config", ec.Runtime.Execution)
	}
	if ec.Runtime.Workers.Max != 4 {
		t.Errorf("workers = %#v, want config max 4", ec.Runtime.Workers)
	}
	if !ec.Inspector.Enabled {
		t.Errorf("inspector = %#v, want enabled from config", ec.Inspector)
	}
	if len(ec.CapabilityRuntimeRequirements) != 1 {
		t.Fatalf("requirements = %d, want 1 indexed from manifest capabilities", len(ec.CapabilityRuntimeRequirements))
	}
	if req := ec.CapabilityRuntimeRequirements[0]; req.Name != "example:echo" || req.Capabilities[0] != "hello" {
		t.Errorf("requirement = %#v, want example:echo for hello", req)
	}
}

// A selective `neuron build --assembly X` must reuse the previously built entry
// for an unrelated Assembly Y rather than rebuild it, so Y's manifest and frozen
// capability runtime set are preserved unchanged. This is the decision that
// makes independent rebuilds possible.
func TestCarryForwardReusesUnselectedAssembly(t *testing.T) {
	prior := project.AssemblyBuild{
		Name:         "y",
		ManifestPath: ".neuron/assemblies/y/manifest.json",
		Fingerprint:  "fp-y",
	}
	record := &project.BuildRecord{Assemblies: []project.AssemblyBuild{prior}}

	got, ok := carryForward(record, "y")
	if !ok {
		t.Fatal("carryForward did not reuse the previously built Assembly")
	}
	if !reflect.DeepEqual(got, prior) {
		t.Errorf("carryForward = %#v, want the prior entry unchanged", got)
	}
}

// With no prior build, or no prior entry for the Assembly, there is nothing to
// carry forward and the Assembly must be built so the record stays complete.
func TestCarryForwardMissesAreRebuilt(t *testing.T) {
	if _, ok := carryForward(nil, "y"); ok {
		t.Error("carryForward reused an entry from a nil record")
	}

	record := &project.BuildRecord{Assemblies: []project.AssemblyBuild{{Name: "x"}}}
	if _, ok := carryForward(record, "y"); ok {
		t.Error("carryForward reused an entry for an Assembly with no prior build")
	}
}

// writeFrozenInstalledRuntime places an installed artifact in the store and returns
// the matching entry from a prior build record. No local source root is created:
// the installed artifact is the only source a frozen build can use.
func writeFrozenInstalledRuntime(t *testing.T, storeDir, typ, version, registry string) capabilityrt.ResolvedCapabilityRuntime {
	t.Helper()
	typePath, err := capabilityrt.TypePath(typ)
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("d", 64)
	dir := filepath.Join(storeDir, filepath.FromSlash(typePath), version, strings.TrimPrefix(digest, "sha256:"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, capabilityrt.ManifestFile)
	manifest := `{"apiVersion":"neuron/v1","kind":"CapabilityRuntime","metadata":{"name":"` + typ + `","version":"` + version + `"},"runtime":{"type":"process","entrypoint":"run.sh"},"capabilities":["echo"]}`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime := capabilityruntime.RuntimeSpec{Type: capabilityrt.RuntimeKindProcess, Entrypoint: "run.sh"}
	record := capabilityruntime.InstallRecord{
		Type:         typ,
		Version:      version,
		Digest:       digest,
		Registry:     registry,
		RootDir:      dir,
		ManifestPath: manifestPath,
		Runtime:      runtime,
	}
	if err := capabilityruntime.WriteInstallRecord(filepath.Join(dir, capabilityrt.InstallFile), record); err != nil {
		t.Fatal(err)
	}
	return capabilityrt.ResolvedCapabilityRuntime{
		Type:            typ,
		ResolvedVersion: version,
		Registry:        registry,
		Digest:          record.Digest,
		Runtime: capabilityrt.RuntimeInfo{
			Type:       runtime.Type,
			Entrypoint: runtime.Entrypoint,
		},
	}
}

func frozenTestConfig(root string) config.Config {
	cfg := testConfig()
	cfg.ProjectDir = root
	cfg.CapabilityRuntimes.Registries = nil
	cfg.CapabilityRuntimes.LocalRoots = nil
	cfg.CapabilityRuntimes.StoreDir = filepath.Join(root, "store")
	cfg.CapabilityRuntimes.DefaultRegistries = []string{"local"}
	return cfg
}

// A frozen rebuild has no local sources, so its floating requirement must be
// pinned to the exact version already resolved by the current build record.
func TestResolveFrozenCapabilityRuntimesUsesInstalledArtifactWhenRegistryUnavailable(t *testing.T) {
	root := t.TempDir()
	cfg := frozenTestConfig(root)
	frozen := writeFrozenInstalledRuntime(t, cfg.CapabilityRuntimes.StoreDir, "example:echo", "1.0.0", "local")
	requirements := []manifest.CapabilityRuntimeRequirement{{Name: "example:echo"}}

	got, err := resolveFrozenCapabilityRuntimes(context.Background(), cfg, requirements, []capabilityrt.ResolvedCapabilityRuntime{frozen}, nil)
	if err != nil {
		t.Fatalf("resolve frozen capability runtimes: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("resolved %d capability runtimes, want 1: %#v", len(got), got)
	}
	if got[0].ResolvedVersion != "1.0.0" {
		t.Errorf("resolved version = %q, want the frozen 1.0.0 artifact", got[0].ResolvedVersion)
	}
	if got[0].RequestedVersion != "" {
		t.Errorf("requested version = %q, want the author's floating requirement", got[0].RequestedVersion)
	}
	if got[0].Digest != frozen.Digest {
		t.Errorf("digest = %q, want the installed artifact digest %q", got[0].Digest, frozen.Digest)
	}
}

// Reusing a frozen artifact must not hide a registry that was never configured
// or that differs from the one named by the previous build record.
func TestResolveFrozenCapabilityRuntimesUnconfiguredRegistryStillErrors(t *testing.T) {
	root := t.TempDir()
	cfg := frozenTestConfig(root)
	requirements := []manifest.CapabilityRuntimeRequirement{{Name: "example:echo", Registry: "local"}}

	cases := []struct {
		name  string
		prior []capabilityrt.ResolvedCapabilityRuntime
	}{
		{name: "no prior build"},
		{name: "prior build from another registry", prior: []capabilityrt.ResolvedCapabilityRuntime{{
			Type: "example:echo", ResolvedVersion: "1.0.0", Registry: "github",
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveFrozenCapabilityRuntimes(context.Background(), cfg, requirements, tc.prior, nil)
			if err == nil {
				t.Fatal("resolution succeeded with an unconfigured registry")
			}
			if !strings.Contains(err.Error(), `capability runtime registry not configured: "local"`) {
				t.Errorf("error = %q, want an unconfigured local registry error", err)
			}
		})
	}
}
