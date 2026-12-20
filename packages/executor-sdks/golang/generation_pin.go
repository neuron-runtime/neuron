package capabilityruntime

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/neuron-runtime/neuron/shared/runtimepin"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// inheritedGenerationPin keeps the worker's descriptor-backed generation pin
// alive until this process exits. It is intentionally process-scoped: a
// handler must not close it while the worker may still access installed files.
var (
	inheritedGenerationPinMu   sync.Mutex
	inheritedGenerationPin     io.Closer
	inheritedGenerationPinFile *os.File
)

func retainInheritedGenerationPin() error {
	inheritedGenerationPinMu.Lock()
	defer inheritedGenerationPinMu.Unlock()

	if inheritedGenerationPin != nil {
		return nil
	}

	rawFD := os.Getenv(capabilityrt.EnvGenerationPinFD)
	if rawFD == "" {
		storeRoot := os.Getenv(capabilityrt.EnvGenerationPinStoreRoot)
		typ := os.Getenv(capabilityrt.EnvGenerationPinType)
		version := os.Getenv(capabilityrt.EnvGenerationPinVersion)
		digest := os.Getenv(capabilityrt.EnvGenerationPinDigest)
		if storeRoot == "" && typ == "" && version == "" && digest == "" {
			return nil
		}
		if storeRoot == "" || typ == "" || version == "" || digest == "" {
			return fmt.Errorf("generation pin store root and complete type/version/digest identity are required")
		}
		for key, want := range map[string]string{
			capabilityrt.EnvType:    typ,
			capabilityrt.EnvVersion: version,
			capabilityrt.EnvDigest:  digest,
		} {
			if got := os.Getenv(key); got == "" || got != want {
				return fmt.Errorf("generation pin identity mismatch for %s", key)
			}
		}
		pin, err := runtimepin.AcquireGeneration(context.Background(), storeRoot, typ, version, digest)
		if err != nil {
			return fmt.Errorf("acquire validated generation pin in worker process: %w", err)
		}
		inheritedGenerationPin = pin
		return nil
	}

	fd, err := strconv.Atoi(rawFD)
	if err != nil || fd < 3 {
		return fmt.Errorf("invalid generation pin descriptor %q", rawFD)
	}
	pin := os.NewFile(uintptr(fd), "neuron-generation-pin")
	if pin == nil {
		return fmt.Errorf("generation pin descriptor %d is unavailable", fd)
	}
	if err := validateInheritedGenerationPin(pin); err != nil {
		_ = pin.Close()
		return err
	}

	inheritedGenerationPin = pin
	inheritedGenerationPinFile = pin
	// Children launched with the default inherited environment must reacquire
	// a fresh pin by store root rather than seeing a stale descriptor number.
	if err := os.Unsetenv(capabilityrt.EnvGenerationPinFD); err != nil {
		_ = pin.Close()
		inheritedGenerationPin = nil
		inheritedGenerationPinFile = nil
		return fmt.Errorf("clear inherited generation pin descriptor environment: %w", err)
	}
	if err := os.Unsetenv(capabilityrt.EnvGenerationPinPath); err != nil {
		_ = pin.Close()
		inheritedGenerationPin = nil
		inheritedGenerationPinFile = nil
		return fmt.Errorf("clear inherited generation pin path environment: %w", err)
	}
	return nil
}

func validateInheritedGenerationPin(pin *os.File) error {
	if pin == nil {
		return fmt.Errorf("generation pin descriptor is nil")
	}
	info, err := pin.Stat()
	if err != nil {
		return fmt.Errorf("inspect generation pin descriptor: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("generation pin descriptor is not a regular lock file")
	}

	path := os.Getenv(capabilityrt.EnvGenerationPinPath)
	if path == "" || !filepath.IsAbs(path) {
		return fmt.Errorf("generation pin lock-file path is required and must be absolute")
	}
	pathInfo, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect expected generation pin lock file: %w", err)
	}
	if !pathInfo.Mode().IsRegular() || pathInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("expected generation pin path is not a regular lock file")
	}
	if !os.SameFile(info, pathInfo) {
		return fmt.Errorf("generation pin descriptor does not match expected lock file")
	}

	identity := []struct {
		pinKey     string
		runtimeKey string
	}{
		{capabilityrt.EnvGenerationPinType, capabilityrt.EnvType},
		{capabilityrt.EnvGenerationPinVersion, capabilityrt.EnvVersion},
		{capabilityrt.EnvGenerationPinDigest, capabilityrt.EnvDigest},
	}
	for _, item := range identity {
		pinned, runtime := os.Getenv(item.pinKey), os.Getenv(item.runtimeKey)
		if pinned == "" || runtime == "" || pinned != runtime {
			return fmt.Errorf("generation pin identity mismatch for %s", item.pinKey)
		}
	}
	return nil
}
