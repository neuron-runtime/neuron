//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package capabilityruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// startCommandWithGenerationPinContext starts cmd with an additional descriptor
// reference to this process's generation pin. The descriptor is present in the
// child before its entrypoint runs, so the ownership handoff is complete at exec.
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
	pinFile := inheritedGenerationPinFile
	pinOwner := inheritedGenerationPin
	path := inheritedGenerationPinPath
	inheritedGenerationPinMu.Unlock()

	var transfer *os.File
	if pinFile != nil {
		fd, err := syscall.Dup(int(pinFile.Fd()))
		if err != nil {
			return fmt.Errorf("duplicate generation pin descriptor: %w", err)
		}
		transfer = os.NewFile(uintptr(fd), "neuron-generation-pin-transfer")
		if transfer == nil {
			_ = syscall.Close(fd)
			return errors.New("capability runtime: duplicated generation pin descriptor is invalid")
		}
	} else if transferable, ok := pinOwner.(interface {
		ForkForTransfer(context.Context) (*os.File, error)
	}); ok {
		var err error
		transfer, err = transferable.ForkForTransfer(ctx)
		if err != nil {
			return fmt.Errorf("fork generation pin for subprocess: %w", err)
		}
	} else {
		return errors.New("capability runtime: no transferable Unix generation pin is retained")
	}
	if path == "" {
		if pathProvider, ok := pinOwner.(interface{ PinPath() string }); ok {
			path = pathProvider.PinPath()
		}
	}
	if path == "" {
		_ = transfer.Close()
		return errors.New("capability runtime: retained generation pin has no lock-file path")
	}

	if err := ctx.Err(); err != nil {
		_ = transfer.Close()
		return err
	}

	childFD := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, transfer)
	values := map[string]string{
		capabilityrt.EnvGenerationPinFD:   strconv.Itoa(childFD),
		capabilityrt.EnvGenerationPinPath: path,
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
	startErr := cmd.Start()
	closeErr := transfer.Close()
	if startErr != nil {
		return errors.Join(fmt.Errorf("start pinned subprocess: %w", startErr), closeErr)
	}
	if closeErr != nil {
		return errors.Join(fmt.Errorf("close parent generation-pin transfer descriptor: %w", closeErr), terminateAndReapPinnedCommand(cmd))
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, terminateAndReapPinnedCommand(cmd))
	}
	return nil
}

// notifyGenerationPinRetained is a no-op on Unix: the transferred lock
// descriptor is already held by the child before it executes.
func notifyGenerationPinRetained() error { return nil }
