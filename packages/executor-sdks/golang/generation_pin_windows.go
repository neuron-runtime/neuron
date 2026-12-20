//go:build windows

package capabilityruntime

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

const generationPinReadyEventEnv = "NEURON_GENERATION_PIN_READY_EVENT"
const generationPinReadyTimeout = 15 * time.Second

// notifyGenerationPinRetained completes the Windows parent/child ownership
// handshake only after the child has acquired its independent LockFileEx pin.
func notifyGenerationPinRetained() error {
	name := os.Getenv(generationPinReadyEventEnv)
	if name == "" {
		return nil
	}
	defer os.Unsetenv(generationPinReadyEventEnv)
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, namePtr)
	if err != nil {
		return fmt.Errorf("open generation-pin readiness event: %w", err)
	}
	defer windows.CloseHandle(event)
	if err := windows.SetEvent(event); err != nil {
		return fmt.Errorf("signal generation-pin readiness event: %w", err)
	}
	return nil
}

// StartCommandWithGenerationPin starts cmd with the canonical generation
// identity and store root in its environment. Windows lock handles cannot be
// inherited safely; a child calling RetainGenerationPin reacquires its own
// shared pin. Serve does this automatically. The call waits until that pin is
// acquired (up to 15 seconds), and kills/reaps the child if ownership cannot be
// confirmed. This propagates pin ownership, not process containment.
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
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("create generation-pin readiness token: %w", err)
	}
	eventName := "Local\\NeuronGenerationPin-" + hex.EncodeToString(nonce[:])
	eventNamePtr, err := syscall.UTF16PtrFromString(eventName)
	if err != nil {
		return fmt.Errorf("encode generation-pin readiness event name: %w", err)
	}
	readyEvent, err := windows.CreateEvent(nil, 1, 0, eventNamePtr)
	if err != nil {
		return fmt.Errorf("create generation-pin readiness event: %w", err)
	}
	defer windows.CloseHandle(readyEvent)

	values := map[string]string{
		capabilityrt.EnvGenerationPinFD:        "",
		capabilityrt.EnvGenerationPinPath:      "",
		capabilityrt.EnvGenerationPinStoreRoot: root,
		generationPinReadyEventEnv:             eventName,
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
	waitResult, waitErr := windows.WaitForSingleObject(readyEvent, uint32(generationPinReadyTimeout/time.Millisecond))
	if waitErr == nil && waitResult == windows.WAIT_OBJECT_0 {
		return nil
	}
	killErr := cmd.Process.Kill()
	waitErrProcess := cmd.Wait()
	if waitErr != nil {
		return errors.Join(fmt.Errorf("wait for child generation-pin readiness: %w", waitErr), killErr, waitErrProcess)
	}
	if waitResult == uint32(windows.WAIT_TIMEOUT) {
		return errors.Join(fmt.Errorf("child did not retain its generation pin within %s", generationPinReadyTimeout), killErr, waitErrProcess)
	}
	return errors.Join(fmt.Errorf("unexpected generation-pin readiness wait result %#x", waitResult), killErr, waitErrProcess)
}
