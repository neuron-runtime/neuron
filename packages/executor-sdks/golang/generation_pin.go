package capabilityruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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
	inheritedGenerationPinPath string
)

// RetainGenerationPin retains the installed generation pin passed by Neuron or
// propagated by StartCommandWithGenerationPin. Call it before a subprocess
// accesses files from the installed generation. Serve calls it automatically.
// It is safe to call more than once in a process.
func RetainGenerationPin() error { return retainInheritedGenerationPin() }

// StartCommandWithGenerationPinContext starts cmd with an independent
// generation-pin reference and observes ctx while establishing ownership.
// If startup fails after the process starts, the helper terminates and reaps
// that process before returning. On Unix the descriptor is already held by
// the child at the exec boundary; on Windows the child must signal after it
// acquires its independent LockFileEx lease.
func StartCommandWithGenerationPinContext(ctx context.Context, cmd *exec.Cmd) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return startCommandWithGenerationPinContext(ctx, cmd)
}

// StartCommandWithGenerationPin is the compatibility wrapper for callers that
// do not need to cancel the ownership handoff.
func StartCommandWithGenerationPin(cmd *exec.Cmd) error {
	return StartCommandWithGenerationPinContext(context.Background(), cmd)
}

// terminateAndReapPinnedCommand is used only after a helper has started cmd
// but cannot establish the child's pin ownership. It prefers the command's
// configured cancellation hook so process-provider commands retain their
// platform-specific termination behavior.
func terminateAndReapPinnedCommand(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	var cancelErr error
	if cmd.Cancel != nil {
		cancelErr = cmd.Cancel()
		if errors.Is(cancelErr, os.ErrProcessDone) {
			cancelErr = nil
		}
	}
	// A custom cancellation hook may be graceful or may fail. This path is
	// used only when ownership handoff has already failed, so force-stop the
	// direct child as a final guarantee before waiting to reap it.
	killErr := cmd.Process.Kill()
	if errors.Is(killErr, os.ErrProcessDone) {
		killErr = nil
	}
	return errors.Join(cancelErr, killErr, cmd.Wait())
}

func setCommandEnvironment(cmd *exec.Cmd, values map[string]string) {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		prefix := key + "="
		filtered := env[:0]
		for _, entry := range env {
			if !strings.HasPrefix(entry, prefix) {
				filtered = append(filtered, entry)
			}
		}
		env = append(filtered, prefix+values[key])
	}
	cmd.Env = env
}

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
		inheritedGenerationPinPath = pin.PinPath()
		if err := notifyGenerationPinRetained(); err != nil {
			_ = pin.Close()
			inheritedGenerationPin = nil
			inheritedGenerationPinPath = ""
			return fmt.Errorf("notify parent that generation pin is retained: %w", err)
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
	inheritedGenerationPinFile = pin
	inheritedGenerationPinPath = os.Getenv(capabilityrt.EnvGenerationPinPath)
	// Children launched with the default inherited environment must reacquire
	// a fresh pin by store root rather than seeing a stale descriptor number.
	if err := os.Unsetenv(capabilityrt.EnvGenerationPinFD); err != nil {
		_ = pin.Close()
		inheritedGenerationPin = nil
		inheritedGenerationPinFile = nil
		inheritedGenerationPinPath = ""
		return fmt.Errorf("clear inherited generation pin descriptor environment: %w", err)
	}
	if err := os.Unsetenv(capabilityrt.EnvGenerationPinPath); err != nil {
		_ = pin.Close()
		inheritedGenerationPin = nil
		inheritedGenerationPinFile = nil
		inheritedGenerationPinPath = ""
		return fmt.Errorf("clear inherited generation pin path environment: %w", err)
	}
	if err := notifyGenerationPinRetained(); err != nil {
		_ = pin.Close()
		inheritedGenerationPin = nil
		inheritedGenerationPinFile = nil
		inheritedGenerationPinPath = ""
		return fmt.Errorf("notify parent that generation pin is retained: %w", err)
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
