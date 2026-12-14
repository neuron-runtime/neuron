package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

const activeInstallFile = "active.json"

type activeInstallRecord struct {
	SchemaVersion int    `json:"schemaVersion"`
	Digest        string `json:"digest"`
}

func readActiveInstall(versionDir, typ, version string) (*capabilityruntime.Installed, bool, error) {
	pointerPath := filepath.Join(versionDir, activeInstallFile)
	pointerInfo, err := os.Lstat(pointerPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("inspect active capability runtime pointer: %w", err)
	}
	if isPathSymlinkOrReparse(pointerPath, pointerInfo) || !pointerInfo.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%w: active pointer for %s@%s is not a regular file", capabilityruntime.ErrManifestInvalid, typ, version)
	}
	data, err := os.ReadFile(pointerPath)
	if err != nil {
		return nil, false, fmt.Errorf("read active capability runtime pointer: %w", err)
	}

	var pointer activeInstallRecord
	if err := json.Unmarshal(data, &pointer); err != nil {
		return nil, true, fmt.Errorf("%w: decode active pointer for %s@%s: %v", capabilityruntime.ErrManifestInvalid, typ, version, err)
	}
	if pointer.SchemaVersion != 1 || !validActiveDigest(pointer.Digest) {
		return nil, true, fmt.Errorf("%w: active pointer for %s@%s has unsupported schema or invalid digest", capabilityruntime.ErrManifestInvalid, typ, version)
	}

	digestName, err := digestDirectoryName(pointer.Digest)
	if err != nil {
		return nil, true, err
	}
	digestDir := filepath.Join(versionDir, digestName)
	digestInfo, err := os.Lstat(digestDir)
	if err == nil && filepath.Separator != '\\' {
		// Two directory encodings for one digest are ambiguous and must not
		// be silently resolved by preferring either generation.
		legacyDir := filepath.Join(versionDir, pointer.Digest)
		if legacyDir != digestDir {
			if _, legacyErr := os.Lstat(legacyDir); legacyErr == nil {
				return nil, true, fmt.Errorf("%w: digest %s has both portable and legacy directory names", capabilityruntime.ErrManifestInvalid, pointer.Digest)
			} else if !errors.Is(legacyErr, os.ErrNotExist) {
				return nil, true, fmt.Errorf("inspect legacy capability runtime digest directory: %w", legacyErr)
			}
		}
	} else if errors.Is(err, os.ErrNotExist) && filepath.Separator != '\\' {
		// Unix stores created before portable digest-directory encoding used
		// the literal sha256: prefix. Continue reading that legacy layout.
		legacyDir := filepath.Join(versionDir, pointer.Digest)
		digestInfo, err = os.Lstat(legacyDir)
		if err == nil {
			digestDir = legacyDir
		}
	}
	if err != nil || !digestInfo.IsDir() || isPathSymlinkOrReparse(digestDir, digestInfo) {
		return nil, true, fmt.Errorf("%w: active pointer for %s@%s references a missing or unsafe digest directory", capabilityruntime.ErrManifestInvalid, typ, version)
	}
	recordPath := filepath.Join(digestDir, capabilityrt.InstallFile)
	recordInfo, err := os.Lstat(recordPath)
	if err != nil || isPathSymlinkOrReparse(recordPath, recordInfo) || !recordInfo.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%w: active pointer for %s@%s references an unsafe install record", capabilityruntime.ErrManifestInvalid, typ, version)
	}
	record, err := capabilityruntime.ReadInstallRecord(recordPath)
	if err != nil {
		return nil, true, fmt.Errorf("%w: active pointer for %s@%s references an unreadable install: %v", capabilityruntime.ErrManifestInvalid, typ, version, err)
	}
	installed := record.Installed()
	if installed.Type != typ || installed.Version != version || installed.Digest != pointer.Digest {
		return nil, true, fmt.Errorf("%w: active pointer for %s@%s references mismatched install identity", capabilityruntime.ErrManifestInvalid, typ, version)
	}
	installed.RootDir = digestDir
	installed.ManifestPath = filepath.Join(digestDir, capabilityrt.ManifestFile)
	installed.ArtifactPath = digestDir
	return installed, true, nil
}

func writeActiveInstall(versionDir, digest string) error {
	if !validActiveDigest(digest) {
		return fmt.Errorf("%w: cannot activate malformed digest %q", capabilityruntime.ErrManifestInvalid, digest)
	}
	data, err := json.MarshalIndent(activeInstallRecord{SchemaVersion: 1, Digest: digest}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode active capability runtime pointer: %w", err)
	}

	tmp, err := os.CreateTemp(versionDir, ".active-*.tmp")
	if err != nil {
		return fmt.Errorf("create active pointer temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("secure active pointer temporary file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write active pointer temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync active pointer temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close active pointer temporary file: %w", err)
	}
	if err := publishActivePointer(tmpPath, filepath.Join(versionDir, activeInstallFile)); err != nil {
		return fmt.Errorf("activate capability runtime digest %s: %w", digest, err)
	}
	return nil
}

func validActiveDigest(digest string) bool {
	value, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

// digestDirectoryName returns the platform-safe on-disk segment for a digest.
// The exact sha256: digest remains in install.json and active.json; the colon
// is omitted from the directory name so Windows does not interpret it as an
// alternate data stream separator.
func digestDirectoryName(digest string) (string, error) {
	if !validActiveDigest(digest) {
		return "", fmt.Errorf("%w: invalid capability runtime digest %q", capabilityruntime.ErrManifestInvalid, digest)
	}
	return strings.TrimPrefix(digest, "sha256:"), nil
}

// digestFromDirectoryName accepts both the portable hex-only directory name
// and the legacy Unix sha256:-prefixed directory name.
func digestFromDirectoryName(name string) (string, bool) {
	if validActiveDigest(name) {
		return name, true
	}
	if len(name) != sha256.Size*2 {
		return "", false
	}
	decoded, err := hex.DecodeString(name)
	if err != nil || len(decoded) != sha256.Size {
		return "", false
	}
	return "sha256:" + name, true
}
