package capabilityruntime

import (
	"fmt"
	"os"
	"strconv"
	"sync"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// inheritedGenerationPin keeps the worker's descriptor-backed generation pin
// alive until this process exits. It is intentionally process-scoped: a
// handler must not close it while the worker may still access installed files.
var (
	inheritedGenerationPinMu sync.Mutex
	inheritedGenerationPin   *os.File
)

func retainInheritedGenerationPin() error {
	inheritedGenerationPinMu.Lock()
	defer inheritedGenerationPinMu.Unlock()

	if inheritedGenerationPin != nil {
		return nil
	}

	rawFD := os.Getenv(capabilityrt.EnvGenerationPinFD)
	if rawFD == "" {
		for _, key := range []string{
			capabilityrt.EnvGenerationPinType,
			capabilityrt.EnvGenerationPinVersion,
			capabilityrt.EnvGenerationPinDigest,
		} {
			if os.Getenv(key) != "" {
				return fmt.Errorf("generation pin identity %s is present without a descriptor", key)
			}
		}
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
