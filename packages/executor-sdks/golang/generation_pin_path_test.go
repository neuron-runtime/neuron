package capabilityruntime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// TestSDKAcquiresGenerationPinFromStoreRoot exercises the path-based handoff
// used on platforms where a byte-range or file lock cannot be transferred by
// inheriting the manager's descriptor.
func TestSDKAcquiresGenerationPinFromStoreRoot(t *testing.T) {
	storeRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(storeRoot, ".pins"), 0o700); err != nil {
		t.Fatal(err)
	}
	const typ, version, digest = "example:path-pin", "1.2.3", "sha256:path-pin"
	lockPath, err := runtimepin.LockPath(storeRoot, typ, version, digest)
	if err != nil {
		t.Fatalf("resolve canonical pin path: %v", err)
	}
	hostPin, err := runtimepin.Acquire(t.Context(), lockPath, runtimepin.Shared)
	if err != nil {
		t.Fatalf("acquire host shared pin: %v", err)
	}
	defer hostPin.Close()

	t.Setenv(capabilityrt.EnvGenerationPinFD, "")
	t.Setenv(capabilityrt.EnvGenerationPinStoreRoot, storeRoot)
	t.Setenv(capabilityrt.EnvGenerationPinType, typ)
	t.Setenv(capabilityrt.EnvGenerationPinVersion, version)
	t.Setenv(capabilityrt.EnvGenerationPinDigest, digest)
	t.Setenv(capabilityrt.EnvType, typ)
	t.Setenv(capabilityrt.EnvVersion, version)
	t.Setenv(capabilityrt.EnvDigest, digest)

	if err := retainInheritedGenerationPin(); err != nil {
		t.Fatalf("retain path-based generation pin: %v", err)
	}
	if inheritedGenerationPin == nil {
		t.Fatal("path-based generation pin was not retained")
	}

	inheritedGenerationPinMu.Lock()
	pin := inheritedGenerationPin
	inheritedGenerationPin = nil
	inheritedGenerationPinFile = nil
	inheritedGenerationPinMu.Unlock()
	if err := pin.Close(); err != nil {
		t.Fatalf("release path-based generation pin: %v", err)
	}
}
