//go:build windows

package capabilityruntime

import (
	"context"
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

// startCommandWithGenerationPinContext starts cmd with the canonical generation
// identity and store root in its environment. Windows lock handles cannot be
// inherited safely; a child calling RetainGenerationPin reacquires its own
// shared pin. Serve does this automatically. The call waits until that pin is
// acquired (up to 15 seconds), and kills/reaps the child if ownership cannot be
// confirmed. This propagates pin ownership, not process containment.
func startCommandWithGenerationPinContext(ctx context.Context, cmd *exec.Cmd) error {
	if cmd == nil {
		return errors.New("capability runtime: command is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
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
	if err := ctx.Err(); err != nil {
		return err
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
	waitErr := waitForGenerationPinReady(ctx, cmd, readyEvent)
	if waitErr != nil {
		return errors.Join(fmt.Errorf("wait for child generation-pin readiness: %w", waitErr), terminateAndReapPinnedCommand(cmd))
	}
	return nil
}

// waitForGenerationPinReady waits for either the child's retention event or
// the child process itself to exit. The process handle is borrowed through
// Process.WithHandle so it remains valid while the Win32 wait is in progress.
func waitForGenerationPinReady(ctx context.Context, cmd *exec.Cmd, readyEvent windows.Handle) error {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(generationPinReadyTimeout)
	var waitErr error
	handleErr := cmd.Process.WithHandle(func(processHandle uintptr) {
		handles := []windows.Handle{readyEvent, windows.Handle(processHandle)}
		for {
			if err := ctx.Err(); err != nil {
				waitErr = err
				return
			}
			remaining := time.Until(deadline)
			if remaining <= 0 {
				waitErr = fmt.Errorf("child did not retain its generation pin within %s", generationPinReadyTimeout)
				return
			}
			waitMilliseconds := uint32(remaining / time.Millisecond)
			if waitMilliseconds == 0 || waitMilliseconds > 50 {
				waitMilliseconds = 50
			}
			result, err := windows.WaitForMultipleObjects(handles, false, waitMilliseconds)
			if err != nil {
				waitErr = fmt.Errorf("wait for generation-pin readiness handles: %w", err)
				return
			}
			switch result {
			case windows.WAIT_OBJECT_0:
				return
			case windows.WAIT_OBJECT_0 + 1:
				waitErr = errors.New("child exited before retaining its generation pin")
				return
			case uint32(windows.WAIT_TIMEOUT):
				continue
			default:
				waitErr = fmt.Errorf("unexpected generation-pin wait result %#x", result)
				return
			}
		}
	})
	if handleErr != nil {
		return errors.Join(waitErr, fmt.Errorf("access child process handle: %w", handleErr))
	}
	return waitErr
}
