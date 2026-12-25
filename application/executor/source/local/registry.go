// Package local implements a directory-backed executor registry. It exists so
// the full resolve → version-select → package → install pipeline works offline
// and in tests without a network, and it demonstrates that registries are
// pluggable: "local" is just another source.Registry.
//
// Layout (mirrors the installed store, minus install.json):
//
//	<root>/github/read/1.2.0/
//	    runtime.json
//	    github-read-linux-amd64        <- optional platform binary/archive
//
// A Registry serves one or more roots. Multiple roots behave as one "local"
// registry: types and versions are the union across roots, so the project's
// own ./xiron/executors and any configured localRoots share a single
// resolution space.
package local

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xiron-runtime/xiron/application/executor"
	"github.com/xiron-runtime/xiron/application/internal/artifact"
	executorrt "github.com/xiron-runtime/xiron/shared/types/executor"
)

// VersionSpec is a resolved view of one version directory under a local root.
// It binds the manifest to the concrete artifact payload the directory ships,
// and carries the build hint the CLI uses to materialize the payload when it
// does not exist yet.
type VersionSpec struct {
	// Root is the version directory (the build/mandate working directory).
	Root string

	// ManifData is the raw runtime.json bytes, nil when the directory ships
	// only a canonical package archive (whose inner manifest is then
	// authoritative and reconciled at install time).
	ManifestData []byte

	// Manifest is the parsed runtime.json, nil when only an archive exists.
	Manifest *executorrt.Manifest

	// Type is the logical executor type (e.g. "example:echo").
	Type string

	// Version is the package version (e.g. "1.0.0").
	Version string

	// Artifact is the absolute path to the resolved artifact payload: the
	// canonical package archive, manifest artifact.path, or the platform
	// artifact for the runtime kind. Empty when the directory declares no
	// material artifact.
	Artifact string

	// BuildCommand is the manifest's build.command ("" when none).
	BuildCommand string
}

// DiscoverVersion reads one version directory under root and reports what it
// ships. It never runs builds; it only describes. Payload discovery order:
//
//  1. canonical package archive
//  2. manifest artifact.path (file or directory)
//  3. platform artifact for the manifest's runtime kind
//
// A directory with no manifest and no archive is ErrNotFound.
func DiscoverVersion(root, typ, version string) (*VersionSpec, error) {
	versionDir, err := versionDirFor(root, typ, version)
	if err != nil {
		return nil, err
	}

	spec := &VersionSpec{Root: versionDir, Type: typ, Version: version}

	// The standalone runtime.json is optional when the version directory
	// ships an executor package archive; the archive's inner manifest is then
	// authoritative and reconciled at install time.
	manifestPath := filepath.Join(versionDir, executorrt.ManifestFile)
	data, err := os.ReadFile(manifestPath)
	if err == nil {
		m, err := executor.ParseManifest(data)
		if err != nil {
			return nil, err
		}
		spec.ManifestData = data
		spec.Manifest = m
		spec.BuildCommand = m.BuildCommand()
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// The executor package archive is the preferred payload.
	if archive, ok := archivePayload(versionDir, typ, version); ok {
		spec.Artifact = archive
		return spec, nil
	}

	if spec.Manifest == nil {
		return nil, executor.ErrNotFound
	}

	// artifact.path from the manifest, if declared and present.
	if spec.Manifest.Artifact != nil && strings.TrimSpace(spec.Manifest.Artifact.Path) != "" {
		p := filepath.Join(versionDir, filepath.FromSlash(spec.Manifest.Artifact.Path))
		spec.Artifact = p
		return spec, nil
	}

	// Platform artifact for the runtime kind.
	if platform, ok := spec.Manifest.Platforms[executor.PlatformForRuntime(spec.Manifest.Runtime.Type)]; ok && platform.Artifact != "" {
		spec.Artifact = filepath.Join(versionDir, filepath.FromSlash(platform.Artifact))
	}

	return spec, nil
}

// Registry serves executor packages laid out under one or more local roots.
type Registry struct {
	roots []string
}

// New validates and returns a local registry rooted at root.
func New(root string) (*Registry, error) {
	return NewMulti(root)
}

// NewMulti validates and returns a local registry serving every given root.
// Roots must exist and be directories; an empty root list is an error.
func NewMulti(roots ...string) (*Registry, error) {
	valid := make([]string, 0, len(roots))
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			return nil, executor.ErrNotFound // malformed config: no packages available
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			return nil, executor.ErrNotFound
		}
		valid = append(valid, abs)
	}
	if len(valid) == 0 {
		return nil, executor.ErrNotFound
	}
	return &Registry{roots: valid}, nil
}

func (r *Registry) Name() string {
	return "local"
}

func (r *Registry) Types(ctx context.Context) ([]string, error) {
	seen := make(map[string]bool)
	var types []string
	for _, root := range r.roots {
		for _, manifestPath := range r.findManifests(root) {
			rel, _ := filepath.Rel(root, manifestPath)
			dir := filepath.Dir(rel)
			segments := strings.Split(filepath.ToSlash(dir), "/")
			if len(segments) < 2 {
				continue
			}
			typ := strings.Join(segments[:len(segments)-1], ":")
			if !seen[typ] {
				seen[typ] = true
				types = append(types, typ)
			}
		}
	}
	sort.Strings(types)
	return types, nil
}

func (r *Registry) Versions(ctx context.Context, typ string) ([]string, error) {
	seen := make(map[string]bool)
	var versions []string
	var firstErr error

	for _, root := range r.roots {
		dir, err := typeDirFor(root, typ)
		if err != nil {
			firstErr = err
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				firstErr = err
			}
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !seen[e.Name()] {
				seen[e.Name()] = true
				versions = append(versions, e.Name())
			}
		}
	}

	if len(versions) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, executor.ErrNotFound
	}

	sort.Slice(versions, func(i, j int) bool {
		return versions[i] > versions[j]
	})
	return versions, nil
}

func (r *Registry) Package(ctx context.Context, typ, version string) (*executor.Package, error) {
	for _, root := range r.roots {
		pkg, err := packageFromVersionDir(root, typ, version)
		if err == nil {
			return pkg, nil
		}
		if !isNotFound(err) {
			return nil, err
		}
	}
	return nil, executor.ErrNotFound
}

// PackageFromSpec builds the wire Package a spec describes. The artifact URL
// is file-backed against the resolved payload; when the payload is absent the
// Package carries no artifact and materialization fails later.
func PackageFromSpec(spec *VersionSpec) (*executor.Package, error) {
	if spec == nil {
		return nil, nil
	}
	resolvedArtifact, err := artifactOf(spec)
	if err != nil {
		return nil, err
	}
	pkg := &executor.Package{
		Type:     spec.Type,
		Version:  spec.Version,
		Registry: "local",
		Artifact: resolvedArtifact,
	}
	if spec.Manifest == nil {
		return pkg, nil
	}
	pkg.Manifest = spec.ManifestData
	pkg.Description = spec.Manifest.Metadata.Description
	pkg.Capabilities = spec.Manifest.Capabilities
	pkg.Platforms = spec.Manifest.Platforms
	pkg.Runtime = executor.RuntimeSpec{
		Type:       spec.Manifest.Runtime.Type,
		Entrypoint: spec.Manifest.Runtime.Entrypoint,
		Protocol:   spec.Manifest.Runtime.Protocol,
		MaxWorkers: spec.Manifest.Runtime.MaxWorkers,
	}
	return pkg, nil
}

// packageFromVersionDir builds the Package for typ@version stored under root.
func packageFromVersionDir(root, typ, version string) (*executor.Package, error) {
	spec, err := DiscoverVersion(root, typ, version)
	if err != nil {
		return nil, err
	}
	if spec.Manifest == nil && spec.Artifact == "" {
		return nil, executor.ErrNotFound
	}
	return PackageFromSpec(spec)
}

// artifactOf builds the wire Artifact for a spec's resolved payload.
func artifactOf(spec *VersionSpec) (executor.Artifact, error) {
	if spec == nil || spec.Artifact == "" {
		return executor.Artifact{}, nil
	}
	a := executor.Artifact{
		URL:  "file://" + filepath.ToSlash(spec.Artifact),
		Name: filepath.Base(spec.Artifact),
	}
	// The installer verifies the bytes it downloads. For a canonical package
	// archive the digest must cover the archive itself, not the binary inside it.
	if executor.IsArchive(spec.Artifact) {
		digest, err := artifact.DigestFile(spec.Artifact)
		if err != nil {
			return executor.Artifact{}, fmt.Errorf("digest local executor archive: %w", err)
		}
		a.SHA256 = digest
		return a, nil
	}
	// A raw platform artifact is downloaded directly, so its manifest digest
	// remains the correct checksum.
	if spec.Manifest != nil {
		if platform, ok := spec.Manifest.Platforms[executor.PlatformForRuntime(spec.Manifest.Runtime.Type)]; ok {
			a.SHA256 = platform.SHA256
		}
	}
	return a, nil
}

// archivePayload finds the canonical executor package archive in dir,
// preferring <type>-<version>-executorrt.xiron.tar.gz then any asset carrying
// the canonical package archive suffix.
func archivePayload(dir, typ, version string) (string, bool) {
	exact := filepath.Join(dir, executorrt.PackageArchiveName(typ, version))
	if info, err := os.Stat(exact); err == nil && !info.IsDir() {
		return exact, true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), executorrt.PackageArchiveSuffix) {
			return filepath.Join(dir, e.Name()), true
		}
	}
	return "", false
}

func typeDirFor(root, typ string) (string, error) {
	path, err := executorrt.TypePath(typ)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, path), nil
}

func versionDirFor(root, typ, version string) (string, error) {
	base, err := typeDirFor(root, typ)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, version), nil
}

// findManifests walks root and returns every runtime.json path with at least
// two parent segments (owner/.../version/runtime.json).
func (r *Registry) findManifests(root string) []string {
	var out []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if info.Name() != executorrt.ManifestFile {
			return nil
		}
		out = append(out, path)
		return nil
	})
	return out
}

// isNotFound reports whether err represents a missing executor path.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	if err == executor.ErrNotFound {
		return true
	}
	if os.IsNotExist(err) {
		return true
	}
	return strings.Contains(err.Error(), executor.ErrNotFound.Error())
}
