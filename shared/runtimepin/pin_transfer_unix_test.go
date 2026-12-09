//go:build unix

package runtimepin

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestTransferredPinRemainsHeldByChildDescriptor(t *testing.T) {
	if os.Getenv("NEURON_RUNTIMEPIN_TRANSFER_HELPER") == "1" {
		t.Fatal("transfer helper must be entered through TestRuntimePinTransferHelper")
	}
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "generation.lock")
	readyPath := filepath.Join(dir, "ready")
	lock, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire host pin: %v", err)
	}
	lease := &GenerationLease{RootDir: dir, pin: lock}
	handoff, err := lease.DetachForTransfer()
	if err != nil {
		t.Fatalf("detach pin for transfer: %v", err)
	}
	if _, err := lease.DetachForTransfer(); !errors.Is(err, ErrLockTransferred) {
		t.Fatalf("second detach error = %v, want ErrLockTransferred", err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRuntimePinTransferHelper$")
	cmd.ExtraFiles = []*os.File{handoff}
	cmd.Env = append(os.Environ(),
		"NEURON_RUNTIMEPIN_TRANSFER_HELPER=1",
		"NEURON_RUNTIMEPIN_TRANSFER_READY="+readyPath,
	)
	if err := cmd.Start(); err != nil {
		_ = handoff.Close()
		t.Fatalf("start child with transferred pin: %v", err)
	}
	if err := handoff.Close(); err != nil {
		t.Fatalf("close parent transfer descriptor: %v", err)
	}
	if err := lease.Close(); err != nil {
		t.Fatalf("close detached host lease: %v", err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not publish transferred-pin readiness")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	_, err = Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector while child owns transferred descriptor = %v, want deadline exceeded", err)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill child pin owner: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("wait for child pin owner: %v", err)
		}
	}
	waited = true
	collectCtx, collectCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer collectCancel()
	collector, err := Acquire(collectCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after child exits: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}

func TestTransferDescriptorCloseReleasesPinWhenChildStartFails(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	lock, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire pin: %v", err)
	}
	handoff, err := lock.DetachForTransfer()
	if err != nil {
		t.Fatalf("detach pin: %v", err)
	}
	cmd := exec.Command(filepath.Join(t.TempDir(), "missing-executable"))
	cmd.ExtraFiles = []*os.File{handoff}
	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("start unexpectedly succeeded for missing executable")
	}
	if err := handoff.Close(); err != nil {
		t.Fatalf("close transfer descriptor after failed start: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("close detached lock: %v", err)
	}
	collectCtx, collectCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer collectCancel()
	collector, err := Acquire(collectCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after failed start cleanup: %v", err)
	}
	_ = collector.Close()
}

func TestRuntimePinTransferHelper(t *testing.T) {
	if os.Getenv("NEURON_RUNTIMEPIN_TRANSFER_HELPER") != "1" {
		return
	}
	file := os.NewFile(3, "inherited-generation-pin")
	if file == nil {
		t.Fatal("inherited pin descriptor 3 is unavailable")
	}
	readyPath := os.Getenv("NEURON_RUNTIMEPIN_TRANSFER_READY")
	if readyPath == "" {
		t.Fatal("transfer readiness path is required")
	}
	if err := os.WriteFile(readyPath, []byte("ready"), 0o600); err != nil {
		t.Fatalf("publish transfer readiness: %v", err)
	}
	for {
		runtime.KeepAlive(file)
		time.Sleep(time.Hour)
	}
}
