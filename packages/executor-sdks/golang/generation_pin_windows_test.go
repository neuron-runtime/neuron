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
)

// TestSDKWindowsGenerationPinHelper is run as a child process by the test
// below. It acquires its own LockFileEx shared lock from the canonical store
// root and keeps the lease alive until terminated by the parent.
func TestSDKWindowsGenerationPinHelper(t *testing.T) {
	if os.Getenv(windowsPinHelperEnv) != "1" {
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

	readyPath := filepath.Join(t.TempDir(), "pin.ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestSDKWindowsGenerationPinHelper$")
	cmd.Env = append(os.Environ(),
		windowsPinHelperEnv+"=1",
		windowsPinReadyEnv+"="+readyPath,
		capabilityrt.EnvGenerationPinFD+"=",
		capabilityrt.EnvGenerationPinStoreRoot+"="+storeRoot,
		capabilityrt.EnvGenerationPinType+"="+typ,
		capabilityrt.EnvGenerationPinVersion+"="+version,
		capabilityrt.EnvGenerationPinDigest+"="+digest,
		capabilityrt.EnvType+"="+typ,
		capabilityrt.EnvVersion+"="+version,
		capabilityrt.EnvDigest+"="+digest,
	)
	if err := cmd.Start(); err != nil {
		_ = hostPin.Close()
		t.Fatalf("start child SDK process: %v", err)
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

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		select {
		case err := <-childDone:
			childExited = true
			_ = hostPin.Close()
			t.Fatalf("child SDK exited before pin readiness: %v", err)
		case <-deadline.C:
			_ = hostPin.Close()
			t.Fatal("timed out waiting for child SDK pin readiness")
		case <-ticker.C:
		}
	}
	if err := hostPin.Close(); err != nil {
		t.Fatalf("close host shared pin: %v", err)
	}

	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 200*time.Millisecond)
	probe, probeErr := runtimepin.Acquire(probeCtx, lockPath, runtimepin.Exclusive)
	cancelProbe()
	if probeErr == nil {
		_ = probe.Close()
		t.Fatal("exclusive lock succeeded while child SDK retained its LockFileEx pin")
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
	_ = exclusive.Close()
}
