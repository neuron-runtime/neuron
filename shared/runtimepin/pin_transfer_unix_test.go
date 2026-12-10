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

func TestGenerationLeaseForkForTransferSurvivesHostLeaseClose(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "generation.lock")
	readyPath := filepath.Join(dir, "child-ready")

	hostPin, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire host generation pin: %v", err)
	}
	lease := &GenerationLease{pin: hostPin}
	transferred, err := lease.ForkForTransfer(context.Background())
	if err != nil {
		_ = hostPin.Close()
		t.Fatalf("fork generation pin for child: %v", err)
	}
	parentCopyOpen := true
	defer func() {
		if parentCopyOpen {
			_ = transferred.Close()
		}
	}()
	if hostPin.Mode() != Shared {
		t.Fatalf("host pin mode = %v, want shared", hostPin.Mode())
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRuntimePinTransferredDescriptorHelper$")
	cmd.Env = append(os.Environ(),
		"NEURON_RUNTIMEPIN_TRANSFER_HELPER=1",
		"NEURON_RUNTIMEPIN_TRANSFER_READY="+readyPath,
	)
	cmd.ExtraFiles = []*os.File{transferred}
	if err := cmd.Start(); err != nil {
		_ = hostPin.Close()
		t.Fatalf("start transferred-pin child: %v", err)
	}
	childStarted := true
	childWaited := false
	defer func() {
		if childStarted && !childWaited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	if err := transferred.Close(); err != nil {
		t.Fatalf("close parent transfer descriptor: %v", err)
	}
	parentCopyOpen = false

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("transferred-pin child did not confirm descriptor readiness")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// This explicitly unlocks and closes the host OFD. An independently
	// acquired child OFD must continue excluding an exclusive collector.
	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host generation lease: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	_, err = Acquire(ctx, lockPath, Exclusive)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exclusive collector while child owns forked pin = %v, want deadline exceeded", err)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill transferred-pin child: %v", err)
	}
	waitErr := cmd.Wait()
	childWaited = true
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			t.Fatalf("wait for transferred-pin child: %v", waitErr)
		}
	}

	collector, err := Acquire(context.Background(), lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after child exits: %v", err)
	}
	if err := collector.Close(); err != nil {
		t.Fatalf("close collector: %v", err)
	}
}



func TestGenerationLeaseForkForTransferCloseReleasesPinAfterFailedChildStart(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "generation.lock")
	hostPin, err := Acquire(context.Background(), lockPath, Shared)
	if err != nil {
		t.Fatalf("acquire host pin: %v", err)
	}
	defer hostPin.Close()
	lease := &GenerationLease{pin: hostPin}
	transferred, err := lease.ForkForTransfer(context.Background())
	if err != nil {
		t.Fatalf("fork generation pin for child: %v", err)
	}

	cmd := exec.Command(filepath.Join(t.TempDir(), "missing-executable"))
	cmd.ExtraFiles = []*os.File{transferred}
	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = transferred.Close()
		t.Fatal("start unexpectedly succeeded for missing executable")
	}
	if err := transferred.Close(); err != nil {
		t.Fatalf("close forked descriptor after failed start: %v", err)
	}
	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host generation pin: %v", err)
	}

	collectorCtx, collectorCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer collectorCancel()
	collector, err := Acquire(collectorCtx, lockPath, Exclusive)
	if err != nil {
		t.Fatalf("acquire collector after failed child start cleanup: %v", err)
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

func TestRuntimePinTransferredDescriptorHelper(t *testing.T) {
	if os.Getenv("NEURON_RUNTIMEPIN_TRANSFER_HELPER") != "1" {
		return
	}
	readyPath := os.Getenv("NEURON_RUNTIMEPIN_TRANSFER_READY")
	if readyPath == "" {
		t.Fatal("transferred-pin readiness path is required")
	}
	file := os.NewFile(3, "transferred-generation-pin")
	if file == nil {
		t.Fatal("transferred generation pin descriptor 3 is missing")
	}
	if _, err := file.Stat(); err != nil {
		t.Fatalf("stat transferred generation pin: %v", err)
	}
	if err := os.WriteFile(readyPath, []byte("ready"), 0o600); err != nil {
		t.Fatalf("publish transferred descriptor readiness: %v", err)
	}
	for {
		runtime.KeepAlive(file)
		time.Sleep(time.Hour)
	}
}
