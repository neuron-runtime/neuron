//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package capabilityruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

func setGenerationPinIdentity(t *testing.T, typ, version, digest string) {
	t.Helper()
	t.Setenv(capabilityrt.EnvGenerationPinType, typ)
	t.Setenv(capabilityrt.EnvGenerationPinVersion, version)
	t.Setenv(capabilityrt.EnvGenerationPinDigest, digest)
	t.Setenv(capabilityrt.EnvType, typ)
	t.Setenv(capabilityrt.EnvVersion, version)
	t.Setenv(capabilityrt.EnvDigest, digest)
}

func duplicateGenerationPinDescriptor(t *testing.T) int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "generation.lock")
	source, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(capabilityrt.EnvGenerationPinPath, path)
	fd, err := syscall.Dup(int(source.Fd()))
	if err != nil {
		_ = source.Close()
		t.Fatalf("duplicate generation pin descriptor: %v", err)
	}
	if err := source.Close(); err != nil {
		_ = syscall.Close(fd)
		t.Fatalf("close source generation pin descriptor: %v", err)
	}
	return fd
}

func resetInheritedGenerationPinForTest(t *testing.T) {
	t.Helper()
	inheritedGenerationPinMu.Lock()
	pin := inheritedGenerationPin
	inheritedGenerationPin = nil
	inheritedGenerationPinFile = nil
	inheritedGenerationPinPath = ""
	inheritedGenerationPinMu.Unlock()
	if pin != nil {
		if err := pin.Close(); err != nil {
			t.Errorf("close retained generation pin: %v", err)
		}
	}
}

func TestStartCommandWithGenerationPinContextRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	marker := filepath.Join(t.TempDir(), "started")
	cmd := exec.Command("/bin/sh", "-c", "touch "+marker)
	if err := StartCommandWithGenerationPinContext(ctx, cmd); !errors.Is(err, context.Canceled) {
		t.Fatalf("StartCommandWithGenerationPinContext error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("command marker stat error = %v, want file not found", err)
	}
}

func TestRetainInheritedGenerationPinKeepsDescriptorAlive(t *testing.T) {
	fd := duplicateGenerationPinDescriptor(t)
	consumed := false
	defer func() {
		if !consumed {
			_ = syscall.Close(fd)
		}
	}()
	setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
	t.Setenv(capabilityrt.EnvGenerationPinFD, strconv.Itoa(fd))

	consumed = true
	if err := retainInheritedGenerationPin(); err != nil {
		t.Fatalf("retain generation pin: %v", err)
	}
	if inheritedGenerationPin == nil {
		t.Fatal("inherited generation pin was not retained")
	}
	if _, err := inheritedGenerationPinFile.Stat(); err != nil {
		t.Fatalf("retained generation pin is not open: %v", err)
	}
	resetInheritedGenerationPinForTest(t)
}

func TestRetainInheritedGenerationPinRejectsIdentityMismatch(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{name: "type", key: capabilityrt.EnvGenerationPinType, want: "example:other"},
		{name: "version", key: capabilityrt.EnvGenerationPinVersion, want: "9.9.9"},
		{name: "digest", key: capabilityrt.EnvGenerationPinDigest, want: "sha256:other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fd := duplicateGenerationPinDescriptor(t)
			consumed := false
			defer func() {
				if !consumed {
					_ = syscall.Close(fd)
				}
				resetInheritedGenerationPinForTest(t)
			}()
			setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
			t.Setenv(tt.key, tt.want)
			t.Setenv(capabilityrt.EnvGenerationPinFD, strconv.Itoa(fd))

			consumed = true
			if err := retainInheritedGenerationPin(); err == nil {
				t.Fatal("retainInheritedGenerationPin succeeded with mismatched identity")
			}
			if inheritedGenerationPin != nil {
				t.Fatal("mismatched generation pin was retained")
			}
		})
	}
}

func TestRetainInheritedGenerationPinRejectsInvalidDescriptor(t *testing.T) {
	t.Setenv(capabilityrt.EnvGenerationPinFD, "not-a-descriptor")
	setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
	if err := retainInheritedGenerationPin(); err == nil {
		t.Fatal("retainInheritedGenerationPin succeeded with invalid descriptor")
	}
	if inheritedGenerationPin != nil {
		t.Fatal("invalid generation pin was retained")
	}
}

func TestRetainInheritedGenerationPinRejectsIdentityWithoutDescriptor(t *testing.T) {
	t.Setenv(capabilityrt.EnvGenerationPinType, "example:runtime")
	t.Setenv(capabilityrt.EnvGenerationPinFD, "")
	if err := retainInheritedGenerationPin(); err == nil {
		t.Fatal("retainInheritedGenerationPin succeeded with identity metadata but no descriptor")
	}
}

func TestRetainInheritedGenerationPinRejectsDifferentRegularFile(t *testing.T) {
	fd := duplicateGenerationPinDescriptor(t)
	consumed := false
	defer func() {
		if !consumed {
			_ = syscall.Close(fd)
		}
		resetInheritedGenerationPinForTest(t)
	}()
	wrongPath := filepath.Join(t.TempDir(), "wrong.lock")
	if err := os.WriteFile(wrongPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
	t.Setenv(capabilityrt.EnvGenerationPinPath, wrongPath)
	t.Setenv(capabilityrt.EnvGenerationPinFD, strconv.Itoa(fd))
	consumed = true
	if err := retainInheritedGenerationPin(); err == nil {
		t.Fatal("retained a regular descriptor that does not identify the expected generation lock")
	}
	if inheritedGenerationPin != nil {
		t.Fatal("mismatched lock-file descriptor was retained")
	}
}

func TestRetainInheritedGenerationPinRequiresExpectedPath(t *testing.T) {
	fd := duplicateGenerationPinDescriptor(t)
	consumed := false
	defer func() {
		if !consumed {
			_ = syscall.Close(fd)
		}
		resetInheritedGenerationPinForTest(t)
	}()
	setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
	t.Setenv(capabilityrt.EnvGenerationPinPath, "")
	t.Setenv(capabilityrt.EnvGenerationPinFD, strconv.Itoa(fd))
	consumed = true
	if err := retainInheritedGenerationPin(); err == nil {
		t.Fatal("retained inherited descriptor without its expected lock-file path")
	}
}

const (
	unixPinWorkerHelperEnv = "NEURON_TEST_UNIX_GENERATION_PIN_HELPER"
	unixPinWorkerReadyEnv  = "NEURON_TEST_UNIX_GENERATION_PIN_READY"
	unixPinHostHelperEnv   = "NEURON_TEST_UNIX_GENERATION_PIN_HOST_HELPER"
	unixPinHostReadyEnv    = "NEURON_TEST_UNIX_GENERATION_PIN_HOST_READY"
	unixPinHostWorkerReady = "NEURON_TEST_UNIX_GENERATION_PIN_HOST_WORKER_READY"
	unixPinHostLockPathEnv = "NEURON_TEST_UNIX_GENERATION_PIN_HOST_LOCK_PATH"
)

// TestSDKUnixGenerationPinWorkerHelper is executed in a separate process to
// verify that the descriptor survives a real exec boundary.
func TestSDKUnixGenerationPinWorkerHelper(t *testing.T) {
	if os.Getenv(unixPinWorkerHelperEnv) != "1" {
		return
	}
	if err := retainInheritedGenerationPin(); err != nil {
		t.Fatalf("retain inherited worker generation pin: %v", err)
	}
	if err := os.WriteFile(os.Getenv(unixPinWorkerReadyEnv), []byte("ready"), 0o600); err != nil {
		t.Fatalf("publish worker pin readiness: %v", err)
	}
	for {
		time.Sleep(time.Hour)
	}
}

// TestGenerationPinSurvivesHostLeaseCloseAcrossExec exercises the production
// ExtraFiles handoff: after the parent closes both its original lease and its
// transfer copy, the child must continue to exclude an exclusive collector.
// Once the child exits, the collector must be able to acquire the lock.
func TestGenerationPinSurvivesHostLeaseCloseAcrossExec(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := runtimepin.Acquire(context.Background(), lockPath, runtimepin.Shared)
	if err != nil {
		t.Fatalf("acquire host generation pin: %v", err)
	}
	transferred, err := hostPin.ForkForTransfer(context.Background())
	if err != nil {
		_ = hostPin.Close()
		t.Fatalf("fork generation pin for worker: %v", err)
	}

	readyPath := filepath.Join(t.TempDir(), "worker.ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKUnixGenerationPinWorkerHelper$")
	cmd.ExtraFiles = []*os.File{transferred}
	cmd.Env = append(os.Environ(),
		unixPinWorkerHelperEnv+"=1",
		unixPinWorkerReadyEnv+"="+readyPath,
		capabilityrt.EnvGenerationPinFD+"=3",
		capabilityrt.EnvGenerationPinPath+"="+lockPath,
		capabilityrt.EnvGenerationPinType+"=example:exec-worker",
		capabilityrt.EnvGenerationPinVersion+"=1.2.3",
		capabilityrt.EnvGenerationPinDigest+"=sha256:abc123",
		capabilityrt.EnvType+"=example:exec-worker",
		capabilityrt.EnvVersion+"=1.2.3",
		capabilityrt.EnvDigest+"=sha256:abc123",
	)
	if err := cmd.Start(); err != nil {
		_ = transferred.Close()
		_ = hostPin.Close()
		t.Fatalf("start worker helper process: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	childExited := false
	defer func() {
		if !childExited {
			_ = cmd.Process.Kill()
			<-waitDone
		}
	}()
	if err := transferred.Close(); err != nil {
		_ = hostPin.Close()
		t.Fatalf("close parent transfer descriptor: %v", err)
	}
	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host generation pin: %v", err)
	}

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		select {
		case err := <-waitDone:
			childExited = true
			t.Fatalf("worker exited before retaining generation pin: %v", err)
		case <-deadline.C:
			t.Fatal("timed out waiting for worker generation pin readiness")
		case <-ticker.C:
		}
	}

	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 180*time.Millisecond)
	probe, probeErr := runtimepin.Acquire(probeCtx, lockPath, runtimepin.Exclusive)
	cancelProbe()
	if probeErr == nil {
		_ = probe.Close()
		t.Fatal("exclusive collector acquired generation while exec'd worker retained its pin")
	}
	if !errors.Is(probeErr, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector error = %v, want context deadline exceeded", probeErr)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("terminate worker helper: %v", err)
	}
	<-waitDone
	childExited = true

	collectCtx, cancelCollect := context.WithTimeout(context.Background(), time.Second)
	defer cancelCollect()
	exclusive, err := runtimepin.Acquire(collectCtx, lockPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive pin after worker exit: %v", err)
	}
	if err := exclusive.Close(); err != nil {
		t.Fatalf("release exclusive collector pin: %v", err)
	}
}

// TestSDKUnixGenerationPinHostCrashHelper starts a worker with an inherited
// generation pin, publishes its PID, and exits without closing the host lease.
// The outer test observes whether the worker's kernel lock survives host death.
func TestSDKUnixGenerationPinHostCrashHelper(t *testing.T) {
	if os.Getenv(unixPinHostHelperEnv) != "1" {
		return
	}
	fail := func(err error) {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	lockPath := os.Getenv(unixPinHostLockPathEnv)
	hostPin, err := runtimepin.Acquire(context.Background(), lockPath, runtimepin.Shared)
	if err != nil {
		fail(fmt.Errorf("host helper acquire generation pin: %w", err))
	}
	transfer, err := hostPin.ForkForTransfer(context.Background())
	if err != nil {
		fail(fmt.Errorf("host helper fork generation pin: %w", err))
	}
	workerReady := os.Getenv(unixPinHostWorkerReady)
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKUnixGenerationPinWorkerHelper$")
	cmd.ExtraFiles = []*os.File{transfer}
	cmd.Env = append(os.Environ(),
		unixPinWorkerHelperEnv+"=1",
		unixPinWorkerReadyEnv+"="+workerReady,
		capabilityrt.EnvGenerationPinFD+"=3",
		capabilityrt.EnvGenerationPinPath+"="+lockPath,
		capabilityrt.EnvGenerationPinType+"=example:crash-worker",
		capabilityrt.EnvGenerationPinVersion+"=1.2.3",
		capabilityrt.EnvGenerationPinDigest+"=sha256:abc123",
		capabilityrt.EnvType+"=example:crash-worker",
		capabilityrt.EnvVersion+"=1.2.3",
		capabilityrt.EnvDigest+"=sha256:abc123",
	)
	if err := cmd.Start(); err != nil {
		_ = transfer.Close()
		fail(fmt.Errorf("host helper start worker: %w", err))
	}
	if err := transfer.Close(); err != nil {
		_ = cmd.Process.Kill()
		fail(fmt.Errorf("host helper close transfer descriptor: %w", err))
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(workerReady); err == nil {
			break
		}
		select {
		case <-deadline.C:
			_ = cmd.Process.Kill()
			fail(errors.New("host helper timed out waiting for worker pin readiness"))
		case <-ticker.C:
		}
	}
	if err := os.WriteFile(os.Getenv(unixPinHostReadyEnv), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		_ = cmd.Process.Kill()
		fail(fmt.Errorf("host helper publish worker PID: %w", err))
	}
	// Deliberately bypass deferred cleanup and process-level Close calls.
	os.Exit(0)
}

// TestGenerationPinSurvivesHostCrash verifies the real crash boundary: the
// host process exits without releasing its lease, but the worker's transferred
// descriptor continues to exclude an exclusive collector until the worker dies.
func TestGenerationPinSurvivesHostCrash(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostReady := filepath.Join(t.TempDir(), "host.ready")
	workerReady := filepath.Join(t.TempDir(), "worker.ready")
	host := exec.Command(os.Args[0], "-test.run=^TestSDKUnixGenerationPinHostCrashHelper$")
	host.Env = append(os.Environ(),
		unixPinHostHelperEnv+"=1",
		unixPinHostReadyEnv+"="+hostReady,
		unixPinHostWorkerReady+"="+workerReady,
		unixPinHostLockPathEnv+"="+lockPath,
	)
	if err := host.Start(); err != nil {
		t.Fatalf("start host crash helper: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- host.Wait() }()
	select {
	case err := <-hostDone:
		if err != nil {
			t.Fatalf("host crash helper: %v", err)
		}
	case <-time.After(15 * time.Second):
		_ = host.Process.Kill()
		<-hostDone
		t.Fatal("timed out waiting for host helper to exit")
	}
	data, err := os.ReadFile(hostReady)
	if err != nil {
		t.Fatalf("read orphan worker PID: %v", err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid orphan worker PID %q", data)
	}
	worker, err := os.FindProcess(pid)
	if err != nil {
		t.Fatalf("find orphan worker process: %v", err)
	}
	workerExited := false
	defer func() {
		if !workerExited {
			_ = worker.Kill()
		}
	}()

	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 200*time.Millisecond)
	probe, probeErr := runtimepin.Acquire(probeCtx, lockPath, runtimepin.Exclusive)
	cancelProbe()
	if probeErr == nil {
		_ = probe.Close()
		t.Fatal("exclusive collector acquired generation after host crash while orphan worker retained its pin")
	}
	if !errors.Is(probeErr, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector error after host crash = %v, want deadline exceeded", probeErr)
	}

	if err := worker.Kill(); err != nil {
		t.Fatalf("terminate orphan worker: %v", err)
	}
	workerExited = true
	collectCtx, cancelCollect := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelCollect()
	exclusive, err := runtimepin.Acquire(collectCtx, lockPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("acquire generation after orphan worker exit: %v", err)
	}
	if err := exclusive.Close(); err != nil {
		t.Fatalf("release collector pin after orphan worker exit: %v", err)
	}
}

// TestGoSDKRetainsKernelGenerationLock proves the SDK keeps a real OS shared
// lock alive after the original host lease and transfer-file wrapper are closed.
func TestGoSDKRetainsKernelGenerationLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := runtimepin.Acquire(context.Background(), lockPath, runtimepin.Shared)
	if err != nil {
		t.Fatalf("acquire host generation pin: %v", err)
	}
	transferred, err := hostPin.ForkForTransfer(context.Background())
	if err != nil {
		_ = hostPin.Close()
		t.Fatalf("fork generation pin for worker: %v", err)
	}
	fd, err := syscall.Dup(int(transferred.Fd()))
	if err != nil {
		_ = transferred.Close()
		_ = hostPin.Close()
		t.Fatalf("duplicate transferred generation pin: %v", err)
	}
	if err := transferred.Close(); err != nil {
		_ = syscall.Close(fd)
		_ = hostPin.Close()
		t.Fatalf("close transfer wrapper: %v", err)
	}
	if err := hostPin.Close(); err != nil {
		_ = syscall.Close(fd)
		t.Fatalf("close original host generation pin: %v", err)
	}

	consumed := false
	defer func() {
		if !consumed {
			_ = syscall.Close(fd)
		}
		resetInheritedGenerationPinForTest(t)
	}()
	setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
	t.Setenv(capabilityrt.EnvGenerationPinPath, lockPath)
	t.Setenv(capabilityrt.EnvGenerationPinFD, strconv.Itoa(fd))

	consumed = true
	if err := retainInheritedGenerationPin(); err != nil {
		t.Fatalf("SDK retain inherited generation pin: %v", err)
	}

	blockCtx, cancelBlock := context.WithTimeout(context.Background(), 180*time.Millisecond)
	probe, probeErr := runtimepin.Acquire(blockCtx, lockPath, runtimepin.Exclusive)
	cancelBlock()
	if probeErr == nil {
		_ = probe.Close()
		t.Fatal("exclusive pin succeeded while SDK retained the shared descriptor")
	}
	if !errors.Is(probeErr, context.DeadlineExceeded) {
		t.Fatalf("exclusive pin while SDK retains descriptor = %v, want deadline exceeded", probeErr)
	}

	resetInheritedGenerationPinForTest(t)
	collectCtx, cancelCollect := context.WithTimeout(context.Background(), time.Second)
	defer cancelCollect()
	exclusive, err := runtimepin.Acquire(collectCtx, lockPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("exclusive pin after SDK releases descriptor: %v", err)
	}
	_ = exclusive.Close()
}

// TestStartCommandWithGenerationPinPropagatesOwnership verifies that a worker
// can explicitly pass its generation pin to a subprocess that continues using
// the same installed generation after the worker itself releases its pin.
func TestStartCommandWithGenerationPinPropagatesOwnership(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := runtimepin.Acquire(context.Background(), lockPath, runtimepin.Shared)
	if err != nil {
		t.Fatalf("acquire host pin: %v", err)
	}
	defer hostPin.Close()

	transfer, err := hostPin.ForkForTransfer(context.Background())
	if err != nil {
		t.Fatalf("fork worker pin: %v", err)
	}
	fd, err := syscall.Dup(int(transfer.Fd()))
	_ = transfer.Close()
	if err != nil {
		t.Fatalf("duplicate worker pin for SDK process: %v", err)
	}
	setGenerationPinIdentity(t, "example:runtime", "1.2.3", "sha256:abc123")
	t.Setenv(capabilityrt.EnvGenerationPinPath, lockPath)
	t.Setenv(capabilityrt.EnvGenerationPinFD, strconv.Itoa(fd))
	if err := RetainGenerationPin(); err != nil {
		t.Fatalf("retain worker pin: %v", err)
	}

	readyPath := filepath.Join(t.TempDir(), "descendant.ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKUnixGenerationPinWorkerHelper$")
	cmd.Env = append(os.Environ(), unixPinWorkerHelperEnv+"=1", unixPinWorkerReadyEnv+"="+readyPath)
	if err := StartCommandWithGenerationPin(cmd); err != nil {
		t.Fatalf("start pinned subprocess: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	childExited := false
	defer func() {
		if !childExited {
			_ = cmd.Process.Kill()
			<-waitDone
		}
	}()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		select {
		case err := <-waitDone:
			childExited = true
			t.Fatalf("subprocess exited before retaining pin: %v", err)
		case <-deadline.C:
			t.Fatal("timed out waiting for subprocess to retain pin")
		case <-ticker.C:
		}
	}

	resetInheritedGenerationPinForTest(t)
	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host generation pin: %v", err)
	}
	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 180*time.Millisecond)
	probe, probeErr := runtimepin.Acquire(probeCtx, lockPath, runtimepin.Exclusive)
	cancelProbe()
	if probeErr == nil {
		_ = probe.Close()
		t.Fatal("collector acquired generation while subprocess retained its pin")
	}
	if !errors.Is(probeErr, context.DeadlineExceeded) {
		t.Fatalf("collector error = %v, want deadline exceeded", probeErr)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill pinned subprocess: %v", err)
	}
	<-waitDone
	childExited = true
	collectCtx, cancelCollect := context.WithTimeout(context.Background(), time.Second)
	defer cancelCollect()
	collector, err := runtimepin.Acquire(collectCtx, lockPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("acquire collector pin after subprocess exit: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("release collector pin: %v", err)
	}
}
