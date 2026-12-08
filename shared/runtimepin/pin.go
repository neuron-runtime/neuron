// Package runtimepin provides cross-process generation pins for capability
// runtime artifacts.
//
// A shared pin protects a generation while it is in use. An exclusive pin is
// intended for a collector that wants to inspect or remove that generation.
// Lock files are persistent coordination objects: callers must never unlink or
// replace them, including after Close. The parent directory must be trusted and
// protected from untrusted writers.
package runtimepin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Mode controls compatibility between locks on the same persistent lock file.
type Mode uint8

const (
	// Shared permits other shared pins but excludes an exclusive collector.
	Shared Mode = iota + 1
	// Exclusive excludes all other shared and exclusive pins.
	Exclusive
)

var (
	// ErrInvalidMode is returned when Acquire receives an unknown lock mode.
	ErrInvalidMode = errors.New("runtime pin: invalid lock mode")
	// ErrInvalidPath is returned when the lock path is empty or not absolute.
	ErrInvalidPath = errors.New("runtime pin: lock path must be absolute")
)

const retryInterval = 20 * time.Millisecond

// Lock is a held cross-process pin. Close is idempotent and releases the
// operating-system lock before closing the underlying handle.
type Lock struct {
	file *os.File
	mode Mode
	once sync.Once
	err  error
}

// Acquire opens (or creates) a persistent lock file and obtains the requested
// lock. Acquisition observes ctx cancellation while waiting. The final path
// component must not be a symlink or reparse point. The parent directory must
// be stable, trusted, and not writable by untrusted principals.
func Acquire(ctx context.Context, path string, mode Mode) (*Lock, error) {
	if ctx == nil {
		return nil, errors.New("runtime pin: context is nil")
	}
	if mode != Shared && mode != Exclusive {
		return nil, ErrInvalidMode
	}
	if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) {
		return nil, ErrInvalidPath
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	file, err := openLockFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("runtime pin: open lock file: %w", err)
	}
	if err := acquireFileLock(ctx, file, mode); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("runtime pin: acquire %s lock: %w", mode, err)
	}
	return &Lock{file: file, mode: mode}, nil
}

// Close releases the pin. Calling Close more than once is safe.
func (l *Lock) Close() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() {
		l.err = releaseFileLock(l.file)
		if err := l.file.Close(); l.err == nil {
			l.err = err
		}
	})
	return l.err
}

// Mode returns the mode held by this lock.
func (l *Lock) Mode() Mode {
	if l == nil {
		return 0
	}
	return l.mode
}

func (m Mode) String() string {
	switch m {
	case Shared:
		return "shared"
	case Exclusive:
		return "exclusive"
	default:
		return "unknown"
	}
}

// LockPath returns the stable lock-file path for one exact runtime generation.
// All cooperating store/runtime processes must pass the same absolute store
// root and exact (type, version, digest) tuple. The lock file lives under
// <storeRoot>/.pins, outside version directories so deleting an inactive
// version cannot unlink the coordination object.
func LockPath(storeRoot, typ, version, digest string) (string, error) {
	if strings.TrimSpace(storeRoot) == "" || !filepath.IsAbs(storeRoot) {
		return "", ErrInvalidPath
	}
	typ = strings.TrimSpace(typ)
	version = strings.TrimSpace(version)
	digest = strings.TrimSpace(digest)
	for name, value := range map[string]string{"type": typ, "version": version, "digest": digest} {
		if value == "" || strings.ContainsRune(value, '\x00') {
			return "", fmt.Errorf("runtime pin: %s is required", name)
		}
	}
	key := sha256.Sum256([]byte(typ + "\x00" + version + "\x00" + digest))
	return filepath.Join(filepath.Clean(storeRoot), ".pins", hex.EncodeToString(key[:])+".lock"), nil
}

// waitRetry sleeps between non-blocking lock attempts and remains cancellable.
func waitRetry(ctx context.Context) error {
	timer := time.NewTimer(retryInterval)
	select {
	case <-ctx.Done():
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
