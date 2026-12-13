package capabilityruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/neuron-runtime/neuron/application/internal/artifact"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// VerifyOptions describes a verification operation. Path names either the
// canonical archive or an already extracted package directory. ExpectedDigest
// is optional: when provided, it must be the SHA-256 of the archive bytes (or
// of the directory tree for a directory input), bare or "sha256:"-prefixed.
type VerifyOptions struct {
	Path           string
	ExpectedDigest string
}

// VerifyResult describes a verified package. Digest is the digest of Path:
// archive bytes for an archive, the extracted tree for a directory.
type VerifyResult struct {
	Path      string
	Digest    string
	Type      string
	Version   string
	Platforms []string
	Manifest  *capabilityrt.Manifest
}

// Verify checks a capability runtime package before it is installed.
//
// Archive entries are validated and extracted through the hardened artifact
// extractor, so traversal, links, device entries, and writes through symlinks
// are rejected before any file content is trusted. The embedded manifest must
// pass ValidateRelease; every declared platform artifact must be present as a
// regular file and match its manifest SHA-256; and the entrypoint must be one
// of the declared artifacts so installation can materialize it. An archive
// must also carry the canonical file name.
//
// Unsafe entries and manifest/layout failures report ErrManifestInvalid;
// checksum failures report ErrChecksumMismatch. I/O failures are returned as-is.
func Verify(opts VerifyOptions) (*VerifyResult, error) {
	if opts.Path == "" {
		return nil, fmt.Errorf("verification path is empty")
	}
	info, err := os.Lstat(opts.Path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: verification path %q is a symbolic link", ErrManifestInvalid, opts.Path)
	}

	var root, digest string
	if info.IsDir() {
		root = opts.Path
		digest, err = artifact.DigestTree(root)
		if err != nil {
			if errors.Is(err, artifact.ErrManifestInvalid) {
				return nil, ErrManifestInvalid
			}
			return nil, err
		}
	} else if info.Mode().IsRegular() {
		digest, err = artifact.DigestFile(opts.Path)
		if err != nil {
			return nil, err
		}
		root, err = os.MkdirTemp("", "neuron-verify-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(root)
		if err := ExtractTarGz(opts.Path, root); err != nil {
			return nil, fmt.Errorf("verify archive: %w", err)
		}
	} else {
		return nil, fmt.Errorf("%w: verification path %q is not a regular file or directory", ErrManifestInvalid, opts.Path)
	}

	if err := checkExpectedDigest(digest, opts.ExpectedDigest); err != nil {
		return nil, err
	}

	m, err := ReadManifest(filepath.Join(root, capabilityrt.ManifestFile))
	if err != nil {
		return nil, err
	}
	if err := m.ValidateRelease(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrManifestInvalid, err)
	}
	if !info.IsDir() {
		canonical := capabilityrt.PackageArchiveName(m.Metadata.Name, m.Metadata.Version)
		if got := filepath.Base(opts.Path); got != canonical {
			return nil, fmt.Errorf("%w: archive name %q, want canonical name %q", ErrManifestInvalid, got, canonical)
		}
	}

	platforms := sortedManifestPlatforms(m)
	seen := make(map[string]struct{}, len(platforms))
	for _, platform := range platforms {
		declared := m.Platforms[platform]
		if err := validateArchiveArtifactName(declared.Artifact); err != nil {
			return nil, fmt.Errorf("%w: platforms[%q].artifact: %v", ErrManifestInvalid, platform, err)
		}
		path := filepath.Join(root, filepath.FromSlash(declared.Artifact))
		fileInfo, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: platform %q artifact %q not found in package", ErrManifestInvalid, platform, declared.Artifact)
		}
		if err != nil {
			return nil, err
		}
		if !fileInfo.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: platform %q artifact %q is not a regular file", ErrManifestInvalid, platform, declared.Artifact)
		}
		if err := artifact.VerifySHA256(path, declared.SHA256); err != nil {
			return nil, fmt.Errorf("platform %q artifact %q: %w", platform, declared.Artifact, err)
		}
		seen[declared.Artifact] = struct{}{}
	}
	if _, declared := seen[m.Runtime.Entrypoint]; !declared {
		return nil, fmt.Errorf("%w: runtime.entrypoint %q is not a declared platform artifact", ErrManifestInvalid, m.Runtime.Entrypoint)
	}

	return &VerifyResult{
		Path:      opts.Path,
		Digest:    digest,
		Type:      m.Metadata.Name,
		Version:   m.Metadata.Version,
		Platforms: platforms,
		Manifest:  m,
	}, nil
}

// checkExpectedDigest compares an already computed digest with an optional
// expectation. It accepts bare hex and the "sha256:" prefix used by install
// records, and never treats an empty expectation as a match.
func checkExpectedDigest(got, expected string) error {
	if strings.TrimSpace(expected) == "" {
		return nil
	}
	want := strings.TrimPrefix(strings.TrimSpace(expected), "sha256:")
	if len(want) != sha256.Size*2 {
		return fmt.Errorf("%w: malformed expected sha256 %q", ErrChecksumMismatch, expected)
	}
	if _, err := hex.DecodeString(want); err != nil {
		return fmt.Errorf("%w: malformed expected sha256 %q", ErrChecksumMismatch, expected)
	}
	if !strings.EqualFold(strings.TrimPrefix(got, "sha256:"), want) {
		return fmt.Errorf("%w: got %s want %s", ErrChecksumMismatch, got, expected)
	}
	return nil
}
