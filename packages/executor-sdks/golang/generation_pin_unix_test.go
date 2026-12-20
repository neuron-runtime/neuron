//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package capabilityruntime

import (
	"context"
	"errors"
	"os"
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
	inheritedGenerationPinMu.Unlock()
	if pin != nil {
		if err := pin.Close(); err != nil {
			t.Errorf("close retained generation pin: %v", err)
		}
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
