package capabilityruntime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/neuron-runtime/neuron/application/internal/artifact"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// PackOptions describes a local packaging operation. Pack never downloads,
// installs, or publishes anything: it reads a release-ready source tree and
// writes one canonical archive.
type PackOptions struct {
	// SourceDir contains runtime.json and every artifact declared by it.
	SourceDir string

	// OutputDir receives the canonical archive; it is created when absent.
	OutputDir string

	// Platforms optionally pins the release platform matrix. When set, every
	// declared platform must appear exactly once: a release archive carries all
	// platforms its manifest declares, so a partial matrix would produce an
	// archive that cannot pass Verify. When empty, all declared platforms are
	// packaged.
	Platforms []string
}

// PackResult describes the archive produced by Pack. Digest is the SHA-256 of
// the archive bytes; Manifest is the sanitized manifest embedded in it.
type PackResult struct {
	ArchivePath string
	Digest      string
	Type        string
	Version     string
	Platforms   []string
	Manifest    *capabilityrt.Manifest
}

// Pack creates the canonical release archive
// <name>-<version>-capability-runtime.neuron.tar.gz from a source tree.
//
// The source manifest must already be release-ready: ValidateRelease requires
// a declared platform matrix with a checksum for every artifact and forbids
// authoring-only build hints. Pack re-checks those rules, verifies that every
// declared artifact exists and matches its manifest checksum, and embeds the
// sanitized manifest as runtime.json at the archive root. Artifacts must be
// single-segment file names so extraction into a flat installed tree is
// unambiguous.
func Pack(opts PackOptions) (*PackResult, error) {
	if opts.SourceDir == "" {
		return nil, fmt.Errorf("pack source directory is empty")
	}
	if opts.OutputDir == "" {
		return nil, fmt.Errorf("pack output directory is empty")
	}

	m, err := ReadManifest(filepath.Join(opts.SourceDir, capabilityrt.ManifestFile))
	if err != nil {
		return nil, err
	}
	if err := m.ValidateRelease(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrManifestInvalid, err)
	}

	platforms := sortedManifestPlatforms(m)
	if err := validatePackPlatforms(platforms, opts.Platforms); err != nil {
		return nil, err
	}

	files := make([]artifact.ArchiveFile, 0, len(platforms)+1)
	seen := make(map[string]struct{}, len(platforms))
	for _, platform := range platforms {
		declared := m.Platforms[platform]
		name := declared.Artifact
		if err := validateArchiveArtifactName(name); err != nil {
			return nil, fmt.Errorf("%w: platforms[%q].artifact: %v", ErrManifestInvalid, platform, err)
		}
		source := filepath.Join(opts.SourceDir, filepath.FromSlash(name))
		info, err := os.Lstat(source)
		if err != nil {
			return nil, fmt.Errorf("platform %q artifact %q: %w", platform, name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: platform %q artifact %q is not a regular file", ErrManifestInvalid, platform, name)
		}
		if err := artifact.VerifySHA256(source, declared.SHA256); err != nil {
			return nil, fmt.Errorf("platform %q artifact %q: %w", platform, name, err)
		}
		if _, duplicate := seen[name]; !duplicate {
			seen[name] = struct{}{}
			files = append(files, artifact.ArchiveFile{Name: name, Path: source})
		}
	}
	if _, declared := seen[m.Runtime.Entrypoint]; !declared {
		return nil, fmt.Errorf("%w: runtime.entrypoint %q is not a declared platform artifact", ErrManifestInvalid, m.Runtime.Entrypoint)
	}

	// The embedded manifest is the sanitized copy. Release validation already
	// forbids authoring hints, but sanitizing again keeps the archive contract
	// independent of future additions to the authoring-only fields.
	sanitized := m.Sanitized()
	data, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp("", "neuron-pack-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	manifestPath := filepath.Join(stage, capabilityrt.ManifestFile)
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		return nil, err
	}
	files = append(files, artifact.ArchiveFile{Name: capabilityrt.ManifestFile, Path: manifestPath})

	archiveName := capabilityrt.PackageArchiveName(m.Metadata.Name, m.Metadata.Version)
	archivePath := filepath.Join(opts.OutputDir, archiveName)
	if err := artifact.WriteTarGz(archivePath, files); err != nil {
		return nil, fmt.Errorf("write package archive: %w", err)
	}
 digest, err := artifact.DigestFile(archivePath)
	if err != nil {
		return nil, err
	}

	if err := artifact.WriteSHA256SUMS(archivePath, digest); err != nil {
		return nil, fmt.Errorf("write sha256sums: %w", err)
	}

	return &PackResult{
		ArchivePath: archivePath,
		Digest:      digest,
		Type:        m.Metadata.Name,
		Version:     m.Metadata.Version,
		Platforms:   platforms,
		Manifest:    sanitized,
	}, nil
}

// sortedManifestPlatforms returns platform keys in a stable order so both the
// archive entry order and error messages are reproducible.
func sortedManifestPlatforms(m *capabilityrt.Manifest) []string {
	platforms := make([]string, 0, len(m.Platforms))
	for platform := range m.Platforms {
		platforms = append(platforms, platform)
	}
	sort.Strings(platforms)
	return platforms
}

// validatePackPlatforms requires an explicit platform matrix to match the
// manifest exactly, once per key. Empty input means "all declared platforms".
func validatePackPlatforms(declared, requested []string) error {
	if len(requested) == 0 {
		return nil
	}

	want := make(map[string]struct{}, len(declared))
	for _, platform := range declared {
		want[platform] = struct{}{}
	}
	got := make(map[string]struct{}, len(requested))
	for _, platform := range requested {
		if err := capabilityrt.ValidatePathSegment(platform); err != nil {
			return fmt.Errorf("%w: platform %q: %v", ErrManifestInvalid, platform, err)
		}
		if _, duplicate := got[platform]; duplicate {
			return fmt.Errorf("%w: duplicate platform %q in requested matrix", ErrManifestInvalid, platform)
		}
		got[platform] = struct{}{}
		if _, ok := want[platform]; !ok {
			return fmt.Errorf("%w: requested platform %q is not declared in the release manifest", ErrManifestInvalid, platform)
		}
	}
	for _, platform := range declared {
		if _, ok := got[platform]; !ok {
			return fmt.Errorf("%w: declared platform %q is missing from the requested matrix", ErrManifestInvalid, platform)
		}
	}
	return nil
}

// validateArchiveArtifactName keeps release archives flat. Nested artifact
// paths would be ambiguous when extraction strips a common top-level prefix,
// and entrypoint resolution depends on the declared name surviving unchanged.
func validateArchiveArtifactName(name string) error {
	return capabilityrt.ValidatePathSegment(name)
}
