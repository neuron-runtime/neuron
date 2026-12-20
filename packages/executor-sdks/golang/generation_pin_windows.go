//go:build windows

package capabilityruntime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// StartCommandWithGenerationPin starts cmd with the canonical generation
// identity and store root in its environment. Windows lock handles cannot be
// inherited safely; a child calling RetainGenerationPin reacquires its own
// shared pin. Serve does this automatically. This propagates pin ownership,
// not process containment.
func StartCommandWithGenerationPin(cmd *exec.Cmd) error {
	if cmd == nil {
		return errors.New("capability runtime: command is nil")
	}
	if err := RetainGenerationPin(); err != nil {
		return fmt.Errorf("retain parent generation pin: %w", err)
	}
	inheritedGenerationPinMu.Lock()
	retained := inheritedGenerationPin != nil
	inheritedGenerationPinMu.Unlock()
	if !retained {
		return errors.New("capability runtime: no generation pin is retained")
	}
	root := os.Getenv(capabilityrt.EnvGenerationPinStoreRoot)
	if root == "" {
		return errors.New("capability runtime: generation pin store root is unavailable for Windows subprocess propagation")
	}
	values := map[string]string{
		capabilityrt.EnvGenerationPinFD:        "",
		capabilityrt.EnvGenerationPinPath:      "",
		capabilityrt.EnvGenerationPinStoreRoot: root,
	}
	for _, key := range []string{
		capabilityrt.EnvGenerationPinType, capabilityrt.EnvGenerationPinVersion, capabilityrt.EnvGenerationPinDigest,
		capabilityrt.EnvType, capabilityrt.EnvVersion, capabilityrt.EnvDigest,
	} {
		if value := os.Getenv(key); value != "" {
			values[key] = value
		}
	}
	setCommandEnvironment(cmd, values)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pinned subprocess: %w", err)
	}
	return nil
}
