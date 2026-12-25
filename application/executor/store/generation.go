package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/xiron-runtime/xiron/application/executor"
	"github.com/xiron-runtime/xiron/shared/runtimepin"
	executorrt "github.com/xiron-runtime/xiron/shared/types/executor"
)

// GenerationLease holds a shared cross-process pin for one immutable installed
// generation. The lease must remain open for as long as any consumer can access
// Installed().RootDir.
type GenerationLease struct {
	installed *executor.Installed
	pin       *runtimepin.Lock
}

// Installed returns the immutable generation protected by this lease.
func (l *GenerationLease) Installed() *executor.Installed {
	if l == nil {
		return nil
	}
	return l.installed
}

// Close releases the generation pin. It is safe to call Close more than once.
func (l *GenerationLease) Close() error {
	if l == nil || l.pin == nil {
		return nil
	}
	return l.pin.Close()
}

// Acquire resolves the active generation and pins it before releasing the
// per-version activation lock. Replace cannot switch the active pointer between
// resolution and pin acquisition. Callers must retain the lease until their
// final access to the generation has completed.
func (s *FileassemblyStore) Acquire(ctx context.Context, typ, version string) (*GenerationLease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var installed *executor.Installed
	var pin *runtimepin.Lock
	err := s.withVersionLock(ctx, typ, version, func() error {
		var err error
		installed, err = s.getActiveLocked(ctx, typ, version)
		if err != nil {
			return err
		}
		pin, err = s.AcquireGenerationPin(ctx, typ, version, installed.Digest, runtimepin.Shared)
		if err != nil {
			return fmt.Errorf("pin active executor generation %s: %w", installed.Digest, err)
		}
		return nil
	})
	if err != nil {
		if pin != nil {
			_ = pin.Close()
		}
		return nil, err
	}
	if installed == nil || pin == nil {
		return nil, errors.New("executor generation acquisition completed without an installed generation or pin")
	}
	return &GenerationLease{installed: installed, pin: pin}, nil
}

// AcquireGeneration leases an exact immutable generation selected by a frozen
// deployment. Unlike Acquire, it does not require that the digest is still the
// active pointer: an older generation remains executable while retained and
// pinned. The version lock serializes validation and pin acquisition against
// Remove and replacement.
func (s *FileassemblyStore) AcquireGeneration(ctx context.Context, typ, version, digest string) (*GenerationLease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !validActiveDigest(digest) {
		return nil, fmt.Errorf("%w: invalid executor digest %q", executor.ErrManifestInvalid, digest)
	}
	var installed *executor.Installed
	var pin *runtimepin.Lock
	err := s.withVersionLock(ctx, typ, version, func() error {
		generationDir, err := s.installedDir(typ, version, digest)
		if err != nil {
			return err
		}
		if err := s.ensureSafeDirectoryPath(generationDir); err != nil {
			return err
		}
		info, err := os.Lstat(generationDir)
		if err != nil {
			return fmt.Errorf("inspect executor generation %s: %w", digest, err)
		}
		if isPathSymlinkOrReparse(generationDir, info) || !info.IsDir() {
			return fmt.Errorf("%w: executor generation path is not a regular directory", executor.ErrManifestInvalid)
		}
		recordPath := filepath.Join(generationDir, executorrt.InstallFile)
		recordInfo, err := os.Lstat(recordPath)
		if err != nil {
			return fmt.Errorf("inspect executor install record: %w", err)
		}
		if isPathSymlinkOrReparse(recordPath, recordInfo) || !recordInfo.Mode().IsRegular() {
			return fmt.Errorf("%w: executor install record is not a regular file", executor.ErrManifestInvalid)
		}
		record, err := executor.ReadInstallRecord(recordPath)
		if err != nil {
			return fmt.Errorf("read executor install record: %w", err)
		}
		if record.Type != typ || record.Version != version || record.Digest != digest {
			return fmt.Errorf("%w: executor generation identity does not match requested %s@%s (%s)", executor.ErrManifestInvalid, typ, version, digest)
		}
		pin, err = s.AcquireGenerationPin(ctx, typ, version, digest, runtimepin.Shared)
		if err != nil {
			return fmt.Errorf("pin executor generation %s: %w", digest, err)
		}
		installed = record.Installed()
		installed.RootDir = generationDir
		installed.ManifestPath = filepath.Join(generationDir, executorrt.ManifestFile)
		installed.ArtifactPath = generationDir
		return nil
	})
	if err != nil {
		if pin != nil {
			_ = pin.Close()
		}
		return nil, err
	}
	if installed == nil || pin == nil {
		return nil, errors.New("executor generation acquisition completed without an installed generation or pin")
	}
	return &GenerationLease{installed: installed, pin: pin}, nil
}
