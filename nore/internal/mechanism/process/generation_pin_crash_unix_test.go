//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package process

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
	"github.com/neuron-runtime/neuron/shared/types/provider"
)

const (
	generationPinManagerHelperEnv = "NEURON_TEST_GENERATION_PIN_MANAGER"
	generationPinManagerReadyEnv  = "NEURON_TEST_GENERATION_PIN_MANAGER_READY"
	generationPinManagerPIDEnv    = "NEURON_TEST_GENERATION_PIN_MANAGER_PID"
	generationPinManagerLockEnv   = "NEURON_TEST_GENERATION_PIN_MANAGER_LOCK"
)

// TestGenerationPinWorkerManagerHelper starts a real process-provider worker
// and keeps its manager alive until the parent test forcibly terminates it.
func TestGenerationPinWorkerManagerHelper(t *testing.T) {
	if os.Getenv(generationPinManagerHelperEnv) != "1" {
		return
	}

	lockPath := os.Getenv(generationPinManagerLockEnv)
	if lockPath == "" {
		t.Fatal("generation pin lock path is required")
	}
	hostPin, err := runtimepin.Acquire(context.Background(), lockPath, runtimepin.Shared)
	if err != nil {
		t.Fatalf("acquire manager generation pin: %v", err)
	}

	spec := provider.Spec{
		Type:       "example:manager-crash-pin",
		Version:    "1.0.0",
		Digest:     "sha256:manager-crash-pin",
		Protocol:   capabilityrt.ProtocolV1,
		Entrypoint: fixtures.grpcEcho,
		RootDir:    filepath.Dir(fixtures.grpcEcho),
		AcquireGenerationPin: func(ctx context.Context) (io.Closer, error) {
			return hostPin.ForkShared(ctx)
		},
	}
	r := New(slog.New(slog.DiscardHandler))
	instance, err := r.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("start manager process-provider instance: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if _, err := instance.Execute(ctx, &capabilityrt.Request{Params: map[string]any{"probe": true}}); err != nil {
		cancel()
		t.Fatalf("start inherited-pin worker: %v", err)
	}
	cancel()

	pool := poolForTest(t, instance)
	pool.mu.Lock()
	if len(pool.workers) == 0 || pool.workers[0].process == nil {
		pool.mu.Unlock()
		t.Fatal("worker pool has no live worker process")
	}
	workerPID := pool.workers[0].process.Pid
	pool.mu.Unlock()

	pidPath := os.Getenv(generationPinManagerPIDEnv)
	readyPath := os.Getenv(generationPinManagerReadyEnv)
	if pidPath == "" || readyPath == "" {
		t.Fatal("manager PID and readiness file paths are required")
	}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(workerPID)), 0o600); err != nil {
		t.Fatalf("publish worker PID: %v", err)
	}
	if err := os.WriteFile(readyPath, []byte("ready"), 0o600); err != nil {
		t.Fatalf("publish manager readiness: %v", err)
	}

	// Keep the manager-side references alive until the test process kills us.
	for {
		time.Sleep(time.Hour)
		runtime.KeepAlive(hostPin)
		runtime.KeepAlive(r)
		runtime.KeepAlive(instance)
	}
}

// TestWorkerGenerationPinSurvivesAbruptManagerExit proves that the inherited
// worker descriptor, rather than manager-side locks, keeps the generation
// pinned after SIGKILL terminates the process provider manager.
func TestWorkerGenerationPinSurvivesAbruptManagerExit(t *testing.T) {
	if !workerPinTransferSupported() {
		t.Skip("worker generation-pin descriptor transfer is Unix-only")
	}

	dir := t.TempDir()
	lockPath := filepath.Join(dir, "generation.lock")
	readyPath := filepath.Join(dir, "manager.ready")
	pidPath := filepath.Join(dir, "worker.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestGenerationPinWorkerManagerHelper$")
	cmd.Env = append(os.Environ(),
		generationPinManagerHelperEnv+"=1",
		generationPinManagerLockEnv+"="+lockPath,
		generationPinManagerReadyEnv+"="+readyPath,
		generationPinManagerPIDEnv+"="+pidPath,
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start manager helper: %v", err)
	}
	managerDone := make(chan error, 1)
	go func() { managerDone <- cmd.Wait() }()

	var workerPID int
	managerExited := false
	defer func() {
		if !managerExited {
			_ = cmd.Process.Kill()
			<-managerDone
		}
		if workerPID > 0 {
			if worker, err := os.FindProcess(workerPID); err == nil {
				_ = worker.Kill()
			}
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
		case err := <-managerDone:
			managerExited = true
			t.Fatalf("manager exited before publishing worker readiness: %v", err)
		case <-deadline.C:
			t.Fatal("timed out waiting for manager worker readiness")
		case <-ticker.C:
		}
	}

	pidBytes, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("read worker PID: %v", err)
	}
	workerPID, err = strconv.Atoi(string(pidBytes))
	if err != nil || workerPID <= 0 {
		t.Fatalf("invalid worker PID %q", pidBytes)
	}

	// Kill only the manager. The worker was deliberately placed in its own
	// process group and must remain live with its independently inherited pin.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill manager process: %v", err)
	}
	<-managerDone
	managerExited = true
	if err := syscall.Kill(workerPID, 0); err != nil {
		t.Fatalf("worker did not survive manager termination: %v", err)
	}

	blockCtx, cancelBlock := context.WithTimeout(context.Background(), 180*time.Millisecond)
	_, err = runtimepin.Acquire(blockCtx, lockPath, runtimepin.Exclusive)
	cancelBlock()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive pin after manager exit = %v, want deadline exceeded", err)
	}

	worker, err := os.FindProcess(workerPID)
	if err != nil {
		t.Fatalf("find orphaned worker: %v", err)
	}
	if err := worker.Kill(); err != nil {
		t.Fatalf("kill orphaned worker: %v", err)
	}

	collectCtx, cancelCollect := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelCollect()
	exclusive, err := runtimepin.Acquire(collectCtx, lockPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("exclusive pin after worker exit: %v", err)
	}
	_ = exclusive.Close()
}
