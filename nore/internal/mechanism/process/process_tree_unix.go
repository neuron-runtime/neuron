//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package process

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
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

// terminateWorkerDescendants kills the worker process group even when the
// group leader has already exited. Call before Wait reaps the leader so the
// process-group ID remains allocated while descendants are being terminated.
func terminateWorkerDescendants(process *os.Process) error {
	return killProcessTree(process)
}
