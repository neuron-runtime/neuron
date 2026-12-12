package runtimepin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

func TestSharedPinsCoexistAndExcludeCollector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	first, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("acquire first shared pin: %v", err)
	}
	second, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("acquire second shared pin: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path, Exclusive); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector error = %v, want context deadline exceeded", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first pin: %v", err)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path, Exclusive); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("collector acquired while second pin remained: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close second pin: %v", err)
	}

	collector, err := Acquire(context.Background(), path, Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive collector after pins closed: %v", err)
	}
	if collector.Mode() != Exclusive {
		t.Fatalf("collector mode = %v, want exclusive", collector.Mode())
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}

func TestExclusivePinExcludesSharedAndExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	held, err := Acquire(context.Background(), path, Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive pin: %v", err)
	}
	defer held.Close()

	for _, mode := range []Mode{Shared, Exclusive} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		_, err := Acquire(ctx, path, mode)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Acquire(%s) error = %v, want deadline exceeded", mode, err)
		}
	}
}

func TestAcquireRejectsInvalidInputs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	if _, err := Acquire(context.Background(), path, 0); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidMode", err)
	}
	if _, err := Acquire(context.Background(), "relative.lock", Shared); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("relative path error = %v, want ErrInvalidPath", err)
	}
	if _, err := Acquire(context.Background(), path, Mode(99)); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("unknown mode error = %v, want ErrInvalidMode", err)
	}
	if _, err := Acquire(nil, path, Shared); err == nil {
		t.Fatal("Acquire with nil context unexpectedly succeeded")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Acquire(cancelled, path, Shared); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context error = %v, want context.Canceled", err)
	}
}

func TestCloseIsIdempotentAndLockFilePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "generation.lock")
	lock, err := Acquire(context.Background(), path, Shared)
	if err != nil {
		t.Fatalf("acquire pin: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("persistent lock file missing after Close: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("persistent lock file mode = %v, want regular file", info.Mode())
	}
}

func TestAcquireRejectsDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-a-lock-file")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(context.Background(), dir, Shared); err == nil {
		t.Fatal("Acquire on directory unexpectedly succeeded")
	}
}

func TestLockPathIsStableAndGenerationScoped(t *testing.T) {
	root := t.TempDir()
	first, err := LockPath(root, "example:echo", "1.0.0", "sha256:aaaa")
	if err != nil {
		t.Fatalf("LockPath: %v", err)
	}
	repeated, err := LockPath(root, " example:echo ", "1.0.0 ", " sha256:aaaa ")
	if err != nil {
		t.Fatalf("LockPath with surrounding whitespace: %v", err)
	}
	if first != repeated {
		t.Fatalf("equivalent generation paths differ: %q != %q", first, repeated)
	}
	otherDigest, err := LockPath(root, "example:echo", "1.0.0", "sha256:bbbb")
	if err != nil {
		t.Fatalf("LockPath for second digest: %v", err)
	}
	otherVersion, err := LockPath(root, "example:echo", "2.0.0", "sha256:aaaa")
	if err != nil {
		t.Fatalf("LockPath for second version: %v", err)
	}
	if first == otherDigest || first == otherVersion {
		t.Fatal("different generations share a lock path")
	}
	if filepath.Dir(first) != filepath.Join(root, ".pins") {
		t.Fatalf("lock path = %q, want path under %q", first, filepath.Join(root, ".pins"))
	}
}

func TestLockPathRejectsInvalidIdentity(t *testing.T) {
	root := t.TempDir()
	for _, identity := range [][3]string{
		{"", "1.0.0", "sha256:aaaa"},
		{"example:echo", "", "sha256:aaaa"},
		{"example:echo", "1.0.0", ""},
		{"example:echo\x00other", "1.0.0", "sha256:aaaa"},
	} {
		if _, err := LockPath(root, identity[0], identity[1], identity[2]); err == nil {
			t.Errorf("LockPath(%q, %q, %q) unexpectedly succeeded", identity[0], identity[1], identity[2])
		}
	}
	if _, err := LockPath("relative", "example:echo", "1.0.0", "sha256:aaaa"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("relative root error = %v, want ErrInvalidPath", err)
	}
}

func TestVersionLockPathMatchesApplicationStoreIdentityEncoding(t *testing.T) {
	root := t.TempDir()
	got, err := VersionLockPath(root, "example:echo", "1.0.0")
	if err != nil {
		t.Fatalf("VersionLockPath: %v", err)
	}
	key := sha256.Sum256([]byte("example:echo\x00" + "1.0.0"))
	want := filepath.Join(root, ".locks", hex.EncodeToString(key[:])+".lock")
	if got != want {
		t.Fatalf("VersionLockPath = %q, want %q", got, want)
	}

	spaced, err := VersionLockPath(root, " example:echo ", "1.0.0 ")
	if err != nil {
		t.Fatalf("VersionLockPath with padded identity: %v", err)
	}
	if spaced == got {
		t.Fatal("VersionLockPath normalized identity even though the application store hashes the original identity")
	}
}

func TestResolveEntrypointRequiresRegularFileWithinGeneration(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	entrypoint := filepath.Join(root, "bin", "worker")
	if err := os.WriteFile(entrypoint, []byte("worker"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveEntrypoint(root, "bin/worker")
	if err != nil {
		t.Fatalf("ResolveEntrypoint: %v", err)
	}
	if got != entrypoint {
		t.Fatalf("ResolveEntrypoint = %q, want %q", got, entrypoint)
	}

	for _, candidate := range []string{"../outside", "../../etc/passwd", filepath.Join(root, "bin", "worker")} {
		if _, err := ResolveEntrypoint(root, candidate); err == nil {
			t.Errorf("ResolveEntrypoint(%q) unexpectedly succeeded", candidate)
		}
	}
}

func TestResolveEntrypointRejectsSymlinkComponents(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "worker")
	if err := os.WriteFile(outsideFile, []byte("worker"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if _, err := ResolveEntrypoint(root, "linked/worker"); err == nil {
		t.Fatal("ResolveEntrypoint accepted a symlink directory component")
	}
}

// TestCrossProcessPinSurvivesUntilOwnerProcessExits verifies that the operating
// system, rather than an in-process Go reference, owns the lifetime of a pin.
// The helper is killed without calling Lock.Close; a collector must remain
// blocked while it is alive and become eligible after the kernel reaps it.
func TestCrossProcessPinSurvivesUntilOwnerProcessExits(t *testing.T) {
	if os.Getenv("NEURON_RUNTIMEPIN_HELPER") == "1" {
		t.Fatal("helper mode must be entered through TestRuntimePinSubprocessHelper")
	}

	dir := t.TempDir()
	lockPath := filepath.Join(dir, "generation.lock")
	readyPath := filepath.Join(dir, "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRuntimePinSubprocessHelper$")
	cmd.Env = append(os.Environ(),
		"NEURON_RUNTIMEPIN_HELPER=1",
		"NEURON_RUNTIMEPIN_LOCK="+lockPath,
		"NEURON_RUNTIMEPIN_READY="+readyPath,
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start pin-owning helper: %v", err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	readyDeadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(readyDeadline) {
			t.Fatal("pin-owning helper did not publish readiness")
		}
		time.Sleep(10 * time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	_, err := Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector while helper is alive = %v, want deadline exceeded", err)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill pin-owning helper: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("wait for killed helper: %v", err)
		}
	}
	waited = true

	collector, err := Acquire(context.Background(), lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after pin owner process exited: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}

// TestRuntimePinSubprocessHelper is a child-process entrypoint used by
// TestCrossProcessPinSurvivesUntilOwnerProcessExits. It intentionally never
// closes the pin; the parent terminates this process to exercise kernel cleanup.
func TestRuntimePinSubprocessHelper(t *testing.T) {
	if os.Getenv("NEURON_RUNTIMEPIN_HELPER") != "1" {
		return
	}
	lockPath := os.Getenv("NEURON_RUNTIMEPIN_LOCK")
	readyPath := os.Getenv("NEURON_RUNTIMEPIN_READY")
	if lockPath == "" || readyPath == "" {
		t.Fatal("helper lock and readiness paths are required")
	}
	lock, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire helper shared pin: %v", err)
	}
	if err := os.WriteFile(readyPath, []byte("ready"), 0o600); err != nil {
		t.Fatalf("publish helper readiness: %v", err)
	}
	for {
		runtime.KeepAlive(lock)
		time.Sleep(time.Hour)
	}
}

// TestGenerationLeaseForkSharedRetainsIndependentLease verifies that a forked
// GenerationLease is a separately acquired pin. Closing the original lease
// must not permit exclusive collection while the fork remains live.
func TestGenerationLeaseForkSharedRetainsIndependentLease(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire host generation pin: %v", err)
	}
	host := &GenerationLease{RootDir: filepath.Join(t.TempDir(), "generation"), pin: hostPin}
	fork, err := host.ForkShared(context.Background())
	if err != nil {
		_ = host.Close()
		t.Fatalf("fork shared generation lease: %v", err)
	}
	if fork.RootDir != host.RootDir {
		t.Fatalf("fork RootDir = %q, want %q", fork.RootDir, host.RootDir)
	}
	if err := host.Close(); err != nil {
		t.Fatalf("close host generation lease: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	_, err = Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		_ = fork.Close()
		t.Fatalf("exclusive acquire while forked generation lease is held = %v, want deadline exceeded", err)
	}

	if err := fork.Close(); err != nil {
		t.Fatalf("close forked generation lease: %v", err)
	}
	collectorCtx, collectorCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer collectorCancel()
	collector, err := Acquire(collectorCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive after forked lease closes: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close exclusive collector: %v", err)
	}
}

func TestGenerationLeaseForkSharedRejectsClosedLease(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatal(err)
	}
	lease := &GenerationLease{pin: hostPin}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := lease.ForkShared(context.Background()); !errors.Is(err, ErrLockClosed) {
		t.Fatalf("ForkShared on a closed generation lease = %v, want ErrLockClosed", err)
	}
}

func TestForkSharedRejectsInvalidState(t *testing.T) {
	t.Run("exclusive source", func(t *testing.T) {
		lock, err := Acquire(context.Background(), filepath.Join(t.TempDir(), "generation.lock"), Exclusive)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if _, err := lock.ForkShared(context.Background()); !errors.Is(err, ErrForkRequiresShared) {
			t.Fatalf("ForkShared on exclusive lock = %v, want ErrForkRequiresShared", err)
		}
	})

	t.Run("closed source", func(t *testing.T) {
		lock, err := Acquire(context.Background(), filepath.Join(t.TempDir(), "generation.lock"), Shared)
		if err != nil {
			t.Fatal(err)
		}
		if err := lock.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := lock.ForkShared(context.Background()); !errors.Is(err, ErrLockClosed) {
			t.Fatalf("ForkShared on closed lock = %v, want ErrLockClosed", err)
		}
	})

	t.Run("transferred source", func(t *testing.T) {
		lock, err := Acquire(context.Background(), filepath.Join(t.TempDir(), "generation.lock"), Shared)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		transferred, err := lock.DetachForTransfer()
		if errors.Is(err, ErrTransferUnsupported) {
			t.Skip("descriptor transfer is not supported on this platform")
		}
		if err != nil {
			t.Fatal(err)
		}
		defer transferred.Close()
		if _, err := lock.ForkShared(context.Background()); !errors.Is(err, ErrLockTransferred) {
			t.Fatalf("ForkShared on transferred lock = %v, want ErrLockTransferred", err)
		}
	})
}

func TestForkSharedRetainsIndependentSharedPin(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire host pin: %v", err)
	}
	fork, err := hostPin.ForkShared(context.Background())
	if err != nil {
		_ = hostPin.Close()
		t.Fatalf("fork shared pin: %v", err)
	}

	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host pin: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	_, err = Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		_ = fork.Close()
		t.Fatalf("exclusive acquire while fork remains held = %v, want deadline exceeded", err)
	}

	if err := fork.Close(); err != nil {
		t.Fatalf("close forked pin: %v", err)
	}
	collectorCtx, collectorCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer collectorCancel()
	collector, err := Acquire(collectorCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive after fork closes: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close exclusive collector: %v", err)
	}
}

func TestDetachForTransferRejectsClosedLock(t *testing.T) {
	lock, err := Acquire(context.Background(), filepath.Join(t.TempDir(), "generation.lock"), Shared)
	if err != nil {
		t.Fatalf("acquire pin: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("close pin: %v", err)
	}
	if _, err := lock.DetachForTransfer(); !errors.Is(err, ErrLockClosed) {
		t.Fatalf("DetachForTransfer on closed lock = %v, want ErrLockClosed", err)
	}
}


func writeGenerationPinFixture(t *testing.T, storeRoot, typ, version, digest string) string {
	t.Helper()
	typePath, err := capabilityrt.TypePath(typ)
	if err != nil {
		t.Fatalf("resolve capability type path: %v", err)
	}
	generationDir := filepath.Join(storeRoot, typePath, version, strings.TrimPrefix(digest, "sha256:"))
	if err := os.MkdirAll(generationDir, 0o700); err != nil {
		t.Fatalf("create generation fixture: %v", err)
	}
	record, err := json.Marshal(map[string]string{
		"type": typ, "version": version, "digest": digest,
	})
	if err != nil {
		t.Fatalf("encode generation install record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(generationDir, capabilityrt.InstallFile), record, 0o600); err != nil {
		t.Fatalf("write generation install record: %v", err)
	}
	return generationDir
}

func TestAcquireGenerationValidatesIdentityAndPinsExactGeneration(t *testing.T) {
	storeRoot := t.TempDir()
	const typ, version = "example:runtimepin", "2.4.1"
	digest := "sha256:" + strings.Repeat("b", sha256.Size*2)
	generationDir := writeGenerationPinFixture(t, storeRoot, typ, version, digest)

	lease, err := AcquireGeneration(context.Background(), storeRoot, typ, version, digest)
	if err != nil {
		t.Fatalf("AcquireGeneration: %v", err)
	}
	if lease.RootDir != generationDir {
		t.Fatalf("lease RootDir = %q, want %q", lease.RootDir, generationDir)
	}
	lockPath, err := LockPath(storeRoot, typ, version, digest)
	if err != nil {
		t.Fatalf("LockPath: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err = Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		_ = lease.Close()
		t.Fatalf("exclusive collector while generation lease is held = %v, want deadline exceeded", err)
	}

	if err := lease.Close(); err != nil {
		t.Fatalf("close generation lease: %v", err)
	}
	collectorCtx, collectorCancel := context.WithTimeout(context.Background(), time.Second)
	defer collectorCancel()
	collector, err := Acquire(collectorCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after generation lease closes: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close generation collector: %v", err)
	}
}

func TestAcquireGenerationRejectsMissingOrMismatchedInstallRecord(t *testing.T) {
	const typ, version = "example:runtimepin", "2.4.1"
	digest := "sha256:" + strings.Repeat("c", sha256.Size*2)

	t.Run("missing record", func(t *testing.T) {
		root := t.TempDir()
		typePath, err := capabilityrt.TypePath(typ)
		if err != nil {
			t.Fatal(err)
		}
		generationDir := filepath.Join(root, typePath, version, strings.TrimPrefix(digest, "sha256:"))
		if err := os.MkdirAll(generationDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := AcquireGeneration(context.Background(), root, typ, version, digest); err == nil {
			t.Fatal("AcquireGeneration accepted a generation without an install record")
		}
	})

	t.Run("mismatched digest", func(t *testing.T) {
		root := t.TempDir()
		writeGenerationPinFixture(t, root, typ, version, digest)
		otherDigest := "sha256:" + strings.Repeat("d", sha256.Size*2)
		if _, err := AcquireGeneration(context.Background(), root, typ, version, otherDigest); err == nil {
			t.Fatal("AcquireGeneration accepted a digest that does not identify the installed generation")
		}
	})

	t.Run("mismatched install identity", func(t *testing.T) {
		root := t.TempDir()
		generationDir := writeGenerationPinFixture(t, root, typ, version, digest)
		record, err := json.Marshal(map[string]string{
			"type": typ, "version": version, "digest": "sha256:" + strings.Repeat("e", sha256.Size*2),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(generationDir, capabilityrt.InstallFile), record, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := AcquireGeneration(context.Background(), root, typ, version, digest); err == nil {
			t.Fatal("AcquireGeneration accepted an install record with a different digest")
		}
	})
}
