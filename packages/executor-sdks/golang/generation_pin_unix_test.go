//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package capabilityruntime

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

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
	if _, err := inheritedGenerationPin.Stat(); err != nil {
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
