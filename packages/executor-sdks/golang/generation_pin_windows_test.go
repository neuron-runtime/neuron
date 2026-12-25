//go:build windows

package capabilityruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

const (
	windowsPinHelperEnv = "NEURON_TEST_SDK_GENERATION_PIN_HELPER"
	windowsPinReadyEnv  = "NEURON_TEST_SDK_GENERATION_PIN_READY"
	windowsPinRootEnv   = "NEURON_TEST_SDK_GENERATION_PIN_ROOT"
	windowsPinExitEnv   = "NEURON_TEST_SDK_GENERATION_PIN_EXIT_BEFORE_RETAIN"
)

// TestSDKWindowsGenerationPinHelper is run as a child process by the test
// below. It acquires its own LockFileEx shared lock from the canonical store
// root and keeps the lease alive until terminated by the parent.
func resetWindowsInheritedGenerationPinForTest(t *testing.T) {
	t.Helper()
	inheritedGenerationPinMu.Lock()
	pin := inheritedGenerationPin
	inheritedGenerationPin = nil
	inheritedGenerationPinFile = nil
	inheritedGenerationPinPath = ""
	inheritedGenerationPinMu.Unlock()
	if pin != nil {
		if err := pin.Close(); err != nil {
			t.Errorf("close retained Windows generation pin: %v", err)
		}
	}
}

func TestSDKWindowsGenerationPinHelper(t *testing.T) {
	if os.Getenv(windowsPinHelperEnv) != "1" {
		return
	}
	if os.Getenv(windowsPinExitEnv) == "1" {
		return
	}
	if err := retainInheritedGenerationPin(); err != nil {
		t.Fatalf("retain child generation pin: %v", err)
	}
	if err := os.WriteFile(os.Getenv(windowsPinReadyEnv), []byte("ready"), 0o600); err != nil {
		t.Fatalf("publish generation pin readiness: %v", err)
	}
	for {
		time.Sleep(time.Hour)
		runtime.KeepAlive(inheritedGenerationPin)
	}
}

func setupWindowsSDKGenerationPinTest(t *testing.T) (string, string) {
	t.Helper()
	storeRoot := t.TempDir()
	const typ, version = "example:windows-context-pin", "1.2.3"
	digest := "sha256:" + strings.Repeat("b", 64)
	typePath, err := capabilityrt.TypePath(typ)
	if err != nil {
		t.Fatalf("resolve capability type path: %v", err)
	}
	generationDir := filepath.Join(storeRoot, typePath, version, strings.TrimPrefix(digest, "sha256:"))
	if err := os.MkdirAll(generationDir, 0o700); err != nil {
		t.Fatalf("create installed generation fixture: %v", err)
	}
	installRecord, err := json.Marshal(map[string]string{"type": typ, "version": version, "digest": digest})
	if err != nil {
		t.Fatalf("encode install record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(generationDir, capabilityrt.InstallFile), installRecord, 0o600); err != nil {
		t.Fatalf("write install record: %v", err)
	}
	lockPath, err := runtimepin.LockPath(storeRoot, typ, version, digest)
	if err != nil {
		t.Fatalf("resolve canonical pin path: %v", err)
	}
	t.Setenv(capabilityrt.EnvGenerationPinFD, "")
	t.Setenv(capabilityrt.EnvGenerationPinPath, "")
	t.Setenv(capabilityrt.EnvGenerationPinStoreRoot, storeRoot)
	t.Setenv(capabilityrt.EnvGenerationPinType, typ)
	t.Setenv(capabilityrt.EnvGenerationPinVersion, version)
	t.Setenv(capabilityrt.EnvGenerationPinDigest, digest)
	t.Setenv(capabilityrt.EnvType, typ)
	t.Setenv(capabilityrt.EnvVersion, version)
	t.Setenv(capabilityrt.EnvDigest, digest)
	if err := RetainGenerationPin(); err != nil {
		t.Fatalf("retain parent generation pin: %v", err)
	}
	t.Cleanup(func() { resetWindowsInheritedGenerationPinForTest(t) })
	return storeRoot, lockPath
}

// TestStartCommandWithGenerationPinReturnsWhenChildExits proves a child that
// exits without retaining its pin is detected immediately, rather than
// consuming the full readiness timeout.
func TestStartCommandWithGenerationPinReturnsWhenChildExits(t *testing.T) {
	setupWindowsSDKGenerationPinTest(t)
	t.Setenv(windowsPinHelperEnv, "1")
	t.Setenv(windowsPinExitEnv, "1")
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKWindowsGenerationPinHelper$")
	started := time.Now()
	err := StartCommandWithGenerationPinContext(context.Background(), cmd)
	if err == nil {
		t.Fatal("StartCommandWithGenerationPinContext succeeded although child exited without retaining its pin")
	}
	if elapsed := time.Since(started); elapsed >= 3*time.Second {
		t.Fatalf("child exit detection took %s, want prompt detection well below the 15-second timeout", elapsed)
	}
}

// TestStartCommandWithGenerationPinHonorsContext proves cancellation while
// waiting for the Windows child retention event terminates and reaps the child.
func TestStartCommandWithGenerationPinHonorsContext(t *testing.T) {
	setupWindowsSDKGenerationPinTest(t)
	t.Setenv(windowsPinHelperEnv, "1")
	t.Setenv(windowsPinExitEnv, "")
	t.Setenv(windowsPinReadyEnv, filepath.Join(t.TempDir(), "child.ready"))
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKWindowsGenerationPinHelper$")
	started := time.Now()
	err := StartCommandWithGenerationPinContext(ctx, cmd)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StartCommandWithGenerationPinContext error = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed >= 3*time.Second {
		t.Fatalf("canceled ownership handoff took %s, want prompt cancellation", elapsed)
	}
	if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
		t.Fatal("child process was not reaped after canceled ownership handoff")
	}
}

// TestSDKWindowsGenerationPinSurvivesHostLockClose proves the child acquires
// an independent LockFileEx lock rather than relying on an inherited handle.
func TestSDKWindowsGenerationPinSurvivesHostLockClose(t *testing.T) {
	storeRoot := t.TempDir()
	const typ, version = "example:windows-path-pin", "1.2.3"
	digest := "sha256:" + strings.Repeat("a", 64)
	typePath, err := capabilityrt.TypePath(typ)
	if err != nil {
		t.Fatalf("resolve capability type path: %v", err)
	}
	generationDir := filepath.Join(storeRoot, typePath, version, strings.TrimPrefix(digest, "sha256:"))
	if err := os.MkdirAll(generationDir, 0o700); err != nil {
		t.Fatalf("create installed generation fixture: %v", err)
	}
	installRecord, err := json.Marshal(map[string]string{"type": typ, "version": version, "digest": digest})
	if err != nil {
		t.Fatalf("encode install record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(generationDir, capabilityrt.InstallFile), installRecord, 0o600); err != nil {
		t.Fatalf("write install record: %v", err)
	}
	lockPath, err := runtimepin.LockPath(storeRoot, typ, version, digest)
	if err != nil {
		t.Fatalf("resolve canonical pin path: %v", err)
	}
	hostPin, err := runtimepin.AcquireGeneration(context.Background(), storeRoot, typ, version, digest)
	if err != nil {
		t.Fatalf("acquire host shared pin: %v", err)
	}
	defer hostPin.Close()

	// Exercise the public SDK path: the parent retains its own generation
	// lease, then StartCommandWithGenerationPin passes only canonical identity
	// so the Windows child must acquire an independent LockFileEx lease.
	t.Setenv(capabilityrt.EnvGenerationPinFD, "")
	t.Setenv(capabilityrt.EnvGenerationPinPath, "")
	t.Setenv(capabilityrt.EnvGenerationPinStoreRoot, storeRoot)
	t.Setenv(capabilityrt.EnvGenerationPinType, typ)
	t.Setenv(capabilityrt.EnvGenerationPinVersion, version)
	t.Setenv(capabilityrt.EnvGenerationPinDigest, digest)
	t.Setenv(capabilityrt.EnvType, typ)
	t.Setenv(capabilityrt.EnvVersion, version)
	t.Setenv(capabilityrt.EnvDigest, digest)
	if err := RetainGenerationPin(); err != nil {
		t.Fatalf("retain parent generation pin through SDK: %v", err)
	}
	defer resetWindowsInheritedGenerationPinForTest(t)

	readyPath := filepath.Join(t.TempDir(), "pin.ready")
	t.Setenv(windowsPinHelperEnv, "1")
	t.Setenv(windowsPinReadyEnv, readyPath)
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKWindowsGenerationPinHelper$")
	if err := StartCommandWithGenerationPin(cmd); err != nil {
		t.Fatalf("start child with generation pin: %v", err)
	}
	childDone := make(chan error, 1)
	go func() { childDone <- cmd.Wait() }()
	childExited := false
	defer func() {
		if !childExited {
			_ = cmd.Process.Kill()
			<-childDone
		}
	}()

	// StartCommandWithGenerationPin must not return until the child owns
	// an independent shared lock; otherwise closing the parent pin races GC.

	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host generation pin: %v", err)
	}
	resetWindowsInheritedGenerationPinForTest(t)
	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 200*time.Millisecond)
	probe, probeErr := runtimepin.Acquire(probeCtx, lockPath, runtimepin.Exclusive)
	cancelProbe()
	if probeErr == nil {
		_ = probe.Close()
		t.Fatal("exclusive lock succeeded while child SDK retained its independently acquired LockFileEx pin")
	}
	if !errors.Is(probeErr, context.DeadlineExceeded) {
		t.Fatalf("exclusive lock error = %v, want context deadline exceeded", probeErr)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("terminate child SDK process: %v", err)
	}
	<-childDone
	childExited = true

	collectCtx, cancelCollect := context.WithTimeout(context.Background(), time.Second)
	defer cancelCollect()
	exclusive, err := runtimepin.Acquire(collectCtx, lockPath, runtimepin.Exclusive)
	if err != nil {
		t.Fatalf("acquire exclusive lock after child exit: %v", err)
	}
	if err := exclusive.Close(); err != nil {
		t.Fatalf("release exclusive collector lock: %v", err)
	}
}
