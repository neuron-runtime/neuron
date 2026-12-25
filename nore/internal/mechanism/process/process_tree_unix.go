//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// configureProcessCommand isolates a capability runtime in its own process
// group. CommandContext's default cancellation only kills the direct child;
// replacing it ensures ordinary cancellation also terminates descendants
// that remain in the worker's process group.
func configureProcessCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return killProcessTree(cmd.Process)
	}
}

// killProcessTree sends SIGKILL to the worker's process group. It is used for
// forced shutdown and as the cancellation hook for one-shot commands.
func killProcessTree(process *os.Process) error {
	if process == nil {
		return nil
	}
	err := syscall.Kill(-process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// waitWorkerDescendants confirms the process group is empty after the group
// leader has been reaped. A surviving or uninterruptible descendant keeps the
// generation pin quarantined instead of allowing artifact collection.
func waitWorkerDescendants(process *os.Process, timeout time.Duration) error {
	return waitWorkerDescendantsContext(context.Background(), process, timeout)
}

// waitWorkerDescendantsContext confirms process-group exit while respecting the
// provider shutdown context. A cancelled wait is not evidence of containment:
// callers must retain the generation pin when descendants cannot be confirmed.
func waitWorkerDescendantsContext(ctx context.Context, process *os.Process, timeout time.Duration) error {
	if process == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := syscall.Kill(-process.Pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect worker process group %d: %w", process.Pid, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for worker process group %d: %w", process.Pid, ctx.Err())
		case <-timer.C:
			return fmt.Errorf("timed out waiting for worker process group %d to exit", process.Pid)
		case <-ticker.C:
		}
	}
}
