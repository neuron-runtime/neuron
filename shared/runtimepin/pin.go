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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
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
	ErrInvalidPath         = errors.New("runtime pin: lock path must be absolute")
	ErrLockClosed          = errors.New("runtime pin: lock is closed")
	ErrLockTransferred     = errors.New("runtime pin: lock ownership was transferred")
	ErrTransferUnsupported = errors.New("runtime pin: handle transfer is unsupported on this platform")
	ErrForkRequiresShared  = errors.New("runtime pin: only shared locks can be forked")
)

const retryInterval = 20 * time.Millisecond

// Lock is a held cross-process pin. Close is idempotent and releases the
// operating-system lock before closing the underlying handle.
type Lock struct {
	mu          sync.Mutex
	file        *os.File
	path        string
	mode        Mode
	closed      bool
	transferred bool
	err         error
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
	// Cancellation can race with the final successful non-blocking OS lock
	// attempt. Do not hand a newly acquired pin to a caller whose context has
	// already ended; release both the kernel lock and its file handle first.
	if err := ctx.Err(); err != nil {
		releaseErr := releaseFileLock(file)
		closeErr := file.Close()
		return nil, fmt.Errorf("runtime pin: context ended after acquiring %s lock: %w", mode, errors.Join(err, releaseErr, closeErr))
	}
	return &Lock{file: file, path: filepath.Clean(path), mode: mode}, nil
}

// Close releases the pin. Calling Close more than once is safe.
func (l *Lock) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.transferred {
		return l.err
	}
	l.closed = true
	l.err = releaseFileLock(l.file)
	if err := l.file.Close(); l.err == nil {
		l.err = err
	}
	l.file = nil
	return l.err
}

// DetachForTransfer duplicates the held pin handle and relinquishes this
// Lock ownership without explicitly unlocking it. The returned file must be
// inherited by the intended child process, for example through exec.Cmd.ExtraFiles.
// Close the parent copy after a successful child start. If start fails, close
// the returned file to release the pin. Supported only on Unix; this does not
// establish descendant containment.
func (l *Lock) DetachForTransfer() (*os.File, error) {
	if l == nil {
		return nil, ErrLockClosed
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.transferred {
		return nil, ErrLockTransferred
	}
	if l.closed || l.file == nil {
		return nil, ErrLockClosed
	}
	transferred, err := duplicateLockFile(l.file)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: duplicate lock handle for transfer: %w", err)
	}
	l.transferred = true
	// Do not call releaseFileLock: the duplicate must keep the kernel lock held.
	_ = l.file.Close()
	l.file = nil
	return transferred, nil
}

// ForkShared acquires a new shared pin for the same persistent lock path. It
// uses a separate open file description, so releasing this fork cannot be
// undone by LOCK_UN on the original Lock. Only shared pins can be forked.
func (l *Lock) ForkShared(ctx context.Context) (*Lock, error) {
	if l == nil {
		return nil, ErrLockClosed
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.transferred {
		return nil, ErrLockTransferred
	}
	if l.closed || l.file == nil {
		return nil, ErrLockClosed
	}
	if l.mode != Shared {
		return nil, ErrForkRequiresShared
	}
	return Acquire(ctx, l.path, Shared)
}

// ForkForTransfer creates an independent shared pin and detaches that new
// pin's handle for inheritance by another process. The original Lock remains
// held by this process. Close the returned file in the parent after a
// successful child start; close it on start failure. Windows remains
// unsupported until process containment can be established at launch.
func (l *Lock) ForkForTransfer(ctx context.Context) (*os.File, error) {
	fork, err := l.ForkShared(ctx)
	if err != nil {
		return nil, err
	}
	file, err := fork.DetachForTransfer()
	if err != nil {
		_ = fork.Close()
		return nil, err
	}
	return file, nil
}

// PinPath returns the persistent lock-file path for this pin. The path is immutable
// for the lifetime of the Lock and remains available after descriptor transfer.
func (l *Lock) PinPath() string {
	if l == nil {
		return ""
	}
	return l.path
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

// GenerationLease pins an exact installed generation while its RootDir is in
// use. Close releases the shared pin; the lock file itself remains persistent.
type GenerationLease struct {
	RootDir string
	pin     *Lock
}

// PinPath returns the persistent lock-file path protecting this generation.
func (l *GenerationLease) PinPath() string {
	if l == nil || l.pin == nil {
		return ""
	}
	return l.pin.PinPath()
}

// Close releases the generation pin. It is safe to call more than once.
func (l *GenerationLease) Close() error {
	if l == nil || l.pin == nil {
		return nil
	}
	return l.pin.Close()
}

// DetachForTransfer transfers the generation pin handle to a child process.
// The lease no longer owns the pin after this call. See Lock.DetachForTransfer
// for the required parent/child descriptor lifecycle.
func (l *GenerationLease) DetachForTransfer() (*os.File, error) {
	if l == nil || l.pin == nil {
		return nil, ErrLockClosed
	}
	return l.pin.DetachForTransfer()
}

// ForkShared creates an independent shared lease for the same installed
// generation. Both leases remain held until their respective Close calls. On
// Unix the independent lock uses a separate open file description, so releasing
// the original lease cannot release the fork's flock.
func (l *GenerationLease) ForkShared(ctx context.Context) (*GenerationLease, error) {
	if l == nil || l.pin == nil {
		return nil, ErrLockClosed
	}
	fork, err := l.pin.ForkShared(ctx)
	if err != nil {
		return nil, err
	}
	return &GenerationLease{RootDir: l.RootDir, pin: fork}, nil
}

// ForkForTransfer creates an independent shared generation pin for inheritance
// by a worker process. Unlike DetachForTransfer, the original lease continues
// to protect the generation in this process. The returned file must be passed
// to the intended child and closed in the parent after Start; close it on
// Start failure. This does not establish descendant containment.
func (l *GenerationLease) ForkForTransfer(ctx context.Context) (*os.File, error) {
	fork, err := l.ForkShared(ctx)
	if err != nil {
		return nil, err
	}
	file, err := fork.DetachForTransfer()
	if err != nil {
		_ = fork.Close()
		return nil, err
	}
	return file, nil
}

// VersionLockPath returns the stable per-version coordination file shared by
// the application store's activation/removal lock and runtime-side generation
// acquisition. The tuple encoding intentionally matches FileassemblyStore.
func VersionLockPath(storeRoot, typ, version string) (string, error) {
	if strings.TrimSpace(storeRoot) == "" || !filepath.IsAbs(storeRoot) {
		return "", ErrInvalidPath
	}
	if strings.TrimSpace(typ) == "" || strings.TrimSpace(version) == "" || strings.ContainsRune(typ, '\x00') || strings.ContainsRune(version, '\x00') {
		return "", errors.New("runtime pin: type and version are required")
	}
	key := sha256.Sum256([]byte(typ + "\x00" + version))
	return filepath.Join(filepath.Clean(storeRoot), ".locks", hex.EncodeToString(key[:])+".lock"), nil
}

// AcquireGeneration validates the exact immutable generation and acquires its
// shared pin while holding the same per-version lock used by the application
// store's activation and removal operations. The returned lease is suitable
// for runtime modules that cannot import the application store module.
func AcquireGeneration(ctx context.Context, storeRoot, typ, version, digest string) (*GenerationLease, error) {
	if ctx == nil {
		return nil, errors.New("runtime pin: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(storeRoot) == "" {
		return nil, ErrInvalidPath
	}
	root, err := filepath.Abs(storeRoot)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: resolve store root: %w", err)
	}
	root = filepath.Clean(root)
	typePath, err := capabilityrt.TypePath(typ)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: invalid capability runtime type: %w", err)
	}
	versionForLock := version
	version = strings.TrimSpace(version)
	if err := capabilityrt.ValidatePathSegment(version); err != nil {
		return nil, fmt.Errorf("runtime pin: invalid version: %w", err)
	}
	value, ok := strings.CutPrefix(strings.TrimSpace(digest), "sha256:")
	if !ok || len(value) != sha256.Size*2 {
		return nil, fmt.Errorf("runtime pin: invalid generation digest %q", digest)
	}
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size {
		return nil, fmt.Errorf("runtime pin: invalid generation digest %q", digest)
	}

	rootInfo, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: inspect store root: %w", err)
	}
	if isSymlinkOrReparse(root, rootInfo) || !rootInfo.IsDir() {
		return nil, errors.New("runtime pin: store root is not a regular directory")
	}

	locksDir := filepath.Join(root, ".locks")
	if err := ensureDirectory(locksDir); err != nil {
		return nil, err
	}
	versionLockPath, err := VersionLockPath(root, typ, versionForLock)
	if err != nil {
		return nil, err
	}
	versionLock, err := Acquire(ctx, versionLockPath, Exclusive)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: acquire version lock: %w", err)
	}
	defer versionLock.Close()

	generationDir := filepath.Join(root, typePath, version, value)
	if _, err := os.Lstat(generationDir); errors.Is(err, os.ErrNotExist) && filepath.Separator != '\\' {
		legacyDir := filepath.Join(root, typePath, version, strings.TrimSpace(digest))
		if _, legacyErr := os.Lstat(legacyDir); legacyErr == nil {
			generationDir = legacyDir
		}
	}
	if err := ensureDirectoryPath(root, generationDir); err != nil {
		return nil, err
	}
	recordPath := filepath.Join(generationDir, capabilityrt.InstallFile)
	recordInfo, err := os.Lstat(recordPath)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: inspect install record: %w", err)
	}
	if isSymlinkOrReparse(recordPath, recordInfo) || !recordInfo.Mode().IsRegular() {
		return nil, errors.New("runtime pin: install record is not a regular file")
	}
	var identity struct {
		Type    string `json:"type"`
		Version string `json:"version"`
		Digest  string `json:"digest"`
	}
	data, err := os.ReadFile(recordPath)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: read install record: %w", err)
	}
	if err := json.Unmarshal(data, &identity); err != nil {
		return nil, fmt.Errorf("runtime pin: decode install record: %w", err)
	}
	if identity.Type != typ || identity.Version != version || identity.Digest != digest {
		return nil, errors.New("runtime pin: install record identity does not match requested generation")
	}

	pinsDir := filepath.Join(root, ".pins")
	if err := ensureDirectory(pinsDir); err != nil {
		return nil, err
	}
	pinPath, err := LockPath(root, typ, version, digest)
	if err != nil {
		return nil, err
	}
	pin, err := Acquire(ctx, pinPath, Shared)
	if err != nil {
		return nil, fmt.Errorf("runtime pin: acquire generation pin: %w", err)
	}
	return &GenerationLease{RootDir: generationDir, pin: pin}, nil
}

func ensureDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("runtime pin: create directory %s: %w", path, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("runtime pin: inspect directory %s: %w", path, err)
	}
	if isSymlinkOrReparse(path, info) || !info.IsDir() {
		return fmt.Errorf("runtime pin: path %s is not a regular directory", path)
	}
	return nil
}

func ensureDirectoryPath(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("runtime pin: generation path escapes store root")
	}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("runtime pin: inspect generation directory %s: %w", current, err)
		}
		if isSymlinkOrReparse(current, info) || !info.IsDir() {
			return fmt.Errorf("runtime pin: generation path %s is not a regular directory", current)
		}
	}
	return nil
}

// ResolveEntrypoint returns a regular file beneath a leased generation root.
// It rejects absolute paths, traversal outside the generation, and symlink or
// reparse-point components so a frozen entrypoint cannot escape the immutable
// artifact directory.
func ResolveEntrypoint(root, entrypoint string) (string, error) {
	if strings.TrimSpace(root) == "" || entrypoint == "" || strings.ContainsRune(entrypoint, '\x00') {
		return "", errors.New("runtime pin: generation root and entrypoint are required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("runtime pin: resolve generation root: %w", err)
	}
	root = filepath.Clean(root)
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return "", fmt.Errorf("runtime pin: inspect generation root: %w", err)
	}
	if isSymlinkOrReparse(root, rootInfo) || !rootInfo.IsDir() {
		return "", errors.New("runtime pin: generation root is not a regular directory")
	}

	relative := filepath.Clean(filepath.FromSlash(entrypoint))
	if filepath.IsAbs(relative) || filepath.VolumeName(relative) != "" || relative == "." {
		return "", errors.New("runtime pin: entrypoint must be a relative file path")
	}
	target := filepath.Join(root, relative)
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("runtime pin: entrypoint escapes generation root")
	}

	parent := filepath.Dir(target)
	if parent != root {
		if err := ensureDirectoryPath(root, parent); err != nil {
			return "", fmt.Errorf("runtime pin: validate entrypoint parent: %w", err)
		}
	}
	info, err := os.Lstat(target)
	if err != nil {
		return "", fmt.Errorf("runtime pin: inspect entrypoint: %w", err)
	}
	if isSymlinkOrReparse(target, info) || !info.Mode().IsRegular() {
		return "", errors.New("runtime pin: entrypoint is not a regular file")
	}
	return target, nil
}
