package capabilityruntime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// TestSDKAcquiresGenerationPinFromStoreRoot exercises the path-based handoff
// used on platforms where a byte-range or file lock cannot be transferred by
// inheriting the manager's descriptor.
func TestSDKAcquiresGenerationPinFromStoreRoot(t *testing.T) {
	storeRoot := t.TempDir()
	const typ, version = "example:path-pin", "1.2.3"
	digest := "sha256:" + strings.Repeat("f", 64)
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
	hostPin, err := runtimepin.AcquireGeneration(t.Context(), storeRoot, typ, version, digest)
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
