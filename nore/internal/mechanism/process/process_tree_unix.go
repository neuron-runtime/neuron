//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package process

import (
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
	if process == nil {
		return nil
	}
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Kill(-process.Pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect worker process group %d: %w", process.Pid, err)
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out waiting for worker process group %d to exit", process.Pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// terminateWorkerDescendants kills process-group members left behind after
// the worker leader exits. The group remains addressable while descendants
// exist, so this does not depend on the leader remaining unreaped.
func terminateWorkerDescendants(process *os.Process) error {
	return killProcessTree(process)
}
