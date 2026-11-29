package runtimectl

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/neuron-runtime/neuron/application/capabilityruntime/source/local"
	"github.com/neuron-runtime/neuron/application/internal/artifact"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

const (
	// buildCacheSchemaVersion changes when the fingerprint inputs or their
	// encoding change, so an older cache record can never be reused.
	buildCacheSchemaVersion = 1

	buildCacheDirectory = "capability-runtimes"
	buildCacheFile      = "build-cache.json"
)

// buildEnvironmentAllowlist is the complete set of ambient variables a local
// build may observe. Nothing else from the parent environment is forwarded to
// build.command or hashed into its cache key: build commands run untrusted
// files from the project tree, and token-bearing variables must not leak into
// a fingerprint that is written to disk.
//
// The list contains only toolchain-location and platform variables. Variables
// that can carry credentials (proxies, registries, tokens, GOFLAGS) are
// deliberately absent. GOCACHE and GOMODCACHE are cache locations, not tokens:
// forwarding them lets a `go build` command reuse the caller's downloaded
// modules instead of re-fetching them when HOME is isolated.
var buildEnvironmentAllowlist = []string{
	"CGO_ENABLED",
	"COMSPEC",
	"GOARCH",
	"GOCACHE",
	"GOMODCACHE",
	"GOOS",
	"HOME",
	"LOCALAPPDATA",
	// In-repository capability runtime fixtures build their sources from this
	// absolute testdata path. It carries no credentials and was available to
	// build.command before the allowlist was introduced.
	"NEURON_ACCEPTANCE_TESTDATA",
	"PATHEXT",
	"PATH",
	"SystemRoot",
	"TEMP",
	"TMP",
	"TMPDIR",
}

// buildEnvironment returns the exact environment for build.command: allowlisted
// ambient values plus the two derived paths every local build needs. The legacy
// NEURON_EXECUTOR_DIR alias is retained for scripts generated before the name
// was corrected to NEURON_CAPABILITY_RUNTIME_DIR; both carry the same value.
func buildEnvironment(projectRoot, versionDir string) []string {
	env := make([]string, 0, len(buildEnvironmentAllowlist)+3)
	for _, name := range buildEnvironmentAllowlist {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return append(env,
		"NEURON_PROJECT_ROOT="+projectRoot,
		"NEURON_CAPABILITY_RUNTIME_DIR="+versionDir,
		"NEURON_EXECUTOR_DIR="+versionDir,
	)
}

// buildCacheRecord is the metadata stored after a successful local build. The
// cache is untrusted project-local state: only its fingerprint string is ever
// compared, and a malformed or outdated record is treated as a miss.
type buildCacheRecord struct {
	SchemaVersion int       `json:"schemaVersion"`
	Fingerprint   string    `json:"fingerprint"`
	BuiltAt       time.Time `json:"builtAt"`
}

// buildCachePath returns the project-local metadata path for one capability
// runtime: <projectRoot>/.neuron/capability-runtimes/<type>/<version>/build-cache.json.
func buildCachePath(projectRoot, typ, version string) (string, error) {
	if strings.TrimSpace(projectRoot) == "" {
		return "", fmt.Errorf("project root is required for the capability runtime build cache")
	}
	if err := capabilityrt.ValidatePathSegment(version); err != nil {
		return "", fmt.Errorf("capability runtime %s: cache version %q: %w", typ, version, err)
	}
	typePath, err := capabilityrt.TypePath(typ)
	if err != nil {
		return "", fmt.Errorf("capability runtime cache path: %w", err)
	}
	return filepath.Join(projectRoot, ".neuron", buildCacheDirectory, typePath, version, buildCacheFile), nil
}

// readBuildCache reports whether the record at path matches fingerprint.
func readBuildCache(path, fingerprint string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var record buildCacheRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return false
	}
	return record.SchemaVersion == buildCacheSchemaVersion && record.Fingerprint == fingerprint
}

// writeBuildCache records fingerprint atomically enough that a concurrent
// build never reads a partially written record.
func writeBuildCache(path, fingerprint string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create capability runtime cache directory: %w", err)
	}
	data, err := json.MarshalIndent(buildCacheRecord{
		SchemaVersion: buildCacheSchemaVersion,
		Fingerprint:   fingerprint,
		BuiltAt:       time.Now().UTC(),
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode capability runtime cache record: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".build-cache-*.tmp")
	if err != nil {
		return fmt.Errorf("create capability runtime cache record: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write capability runtime cache record: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close capability runtime cache record: %w", err)
	}
	// Remove-then-rename is required on Windows, where rename cannot replace an
	// existing file. A cache record is advisory, so the brief gap only causes a
	// rebuild.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace capability runtime cache record: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("commit capability runtime cache record: %w", err)
	}
	return nil
}

// fingerprintEntry is one named input to a build fingerprint. Names are unique
// and length-framed so distinct trees cannot produce the same byte stream.
type fingerprintEntry struct {
	name  string
	value string
}

type buildFingerprint struct {
	entries []fingerprintEntry
}

func (f *buildFingerprint) add(name, value string) {
	f.entries = append(f.entries, fingerprintEntry{name: name, value: value})
}

// digest returns the repository's standard sha256 digest of the canonical,
// name-sorted input stream.
func (f *buildFingerprint) digest() string {
	sort.Slice(f.entries, func(i, j int) bool { return f.entries[i].name < f.entries[j].name })
	var stream bytes.Buffer
	var length [8]byte
	for _, entry := range f.entries {
		binary.BigEndian.PutUint64(length[:], uint64(len(entry.name)))
		_, _ = stream.Write(length[:])
		_, _ = stream.WriteString(entry.name)
		binary.BigEndian.PutUint64(length[:], uint64(len(entry.value)))
		_, _ = stream.Write(length[:])
		_, _ = stream.WriteString(entry.value)
	}
	return artifact.DigestBytes(stream.Bytes())
}

// computeBuildFingerprint hashes every build input that is safe to hash:
//
//   - identity (type, version), platform, Go toolchain version, and build command
//   - the raw manifest bytes plus the declared runtime kind and protocol
//   - the whole version directory tree, including lockfiles and build scripts
//   - only the allowlisted environment variables
//
// Declared outputs (artifact.path, platform artifacts, canonical archives) and
// the project's .neuron metadata directory are excluded so a build cannot
// invalidate its own cache. Symlinks are hashed as link targets and are never
// followed, so a link cannot pull file contents from outside the tree.
func computeBuildFingerprint(spec *local.VersionSpec, projectRoot string) (string, error) {
	if spec == nil {
		return "", fmt.Errorf("capability runtime spec is nil")
	}
	root, err := filepath.Abs(spec.Root)
	if err != nil {
		return "", err
	}

	fp := &buildFingerprint{}
	fp.add("cache-schema", fmt.Sprint(buildCacheSchemaVersion))
	fp.add("type", spec.Type)
	fp.add("version", spec.Version)
	fp.add("project-root", filepath.ToSlash(projectRoot))
	fp.add("version-dir", filepath.ToSlash(root))
	fp.add("build-command", spec.BuildCommand)
	fp.add("host-platform", capabilityrt.HostPlatform())
	fp.add("go-version", runtime.Version())
	if spec.Manifest != nil {
		fp.add("runtime-kind", spec.Manifest.Runtime.Type)
		fp.add("runtime-protocol", spec.Manifest.Runtime.Protocol)
	}
	fp.add("manifest", artifact.DigestBytes(spec.ManifestData))

	names := append([]string(nil), buildEnvironmentAllowlist...)
	sort.Strings(names)
	for _, name := range names {
		value, ok := os.LookupEnv(name)
		if !ok {
			value = "<unset>"
		}
		fp.add("env:"+name, value)
	}

	// Only a declared build.command produces outputs. For a prebuilt payload the
	// artifact is the source input, so it must be hashed rather than excluded.
	excludeOutputs := strings.TrimSpace(spec.BuildCommand) != ""
	var outputs []string
	if excludeOutputs {
		outputs = declaredOutputPrefixes(spec)
	}
	neuronDir := ""
	if strings.TrimSpace(projectRoot) != "" {
		absProject, err := filepath.Abs(projectRoot)
		if err != nil {
			return "", err
		}
		neuronDir = filepath.Join(absProject, ".neuron")
	}

	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if neuronDir != "" && (abs == neuronDir || strings.HasPrefix(abs, neuronDir+string(os.PathSeparator))) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if isDeclaredOutput(rel, outputs) {
			return nil
		}
		if excludeOutputs {
			if absDir, _ := filepath.Abs(filepath.Dir(path)); absDir == root && strings.HasSuffix(info.Name(), capabilityrt.PackageArchiveSuffix) {
				return nil
			}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			fp.add("symlink:"+rel, target)
			return nil
		}
		if !info.Mode().IsRegular() {
			fp.add("special:"+rel, info.Mode().String())
			return nil
		}
		digest, err := artifact.DigestFile(path)
		if err != nil {
			return err
		}
		fp.add("file:"+rel, digest)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("fingerprint capability runtime %s@%s inputs: %w", spec.Type, spec.Version, err)
	}
	return fp.digest(), nil
}

// declaredOutputPrefixes returns the slash-separated paths, relative to the
// version directory, whose contents are build outputs rather than inputs.
func declaredOutputPrefixes(spec *local.VersionSpec) []string {
	var out []string
	add := func(value string) {
		value = filepath.ToSlash(filepath.Clean(value))
		if value == "" || value == "." || filepath.IsAbs(value) || strings.HasPrefix(value, "../") {
			return
		}
		out = append(out, value)
	}
	if spec.Artifact != "" {
		if rel, err := filepath.Rel(spec.Root, spec.Artifact); err == nil {
			add(rel)
		}
	}
	if spec.Manifest != nil {
		if spec.Manifest.Artifact != nil {
			add(spec.Manifest.Artifact.Path)
		}
		for _, platform := range spec.Manifest.Platforms {
			add(platform.Artifact)
		}
	}
	add(capabilityrt.PackageArchiveName(spec.Type, spec.Version))
	return out
}

func isDeclaredOutput(rel string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
	}
	return false
}
