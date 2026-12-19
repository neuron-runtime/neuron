//go:build windows

package process

import (
	"os"
	"os/exec"
	"time"
)

// configureProcessCommand installs the direct-child cancellation fallback.
// Pooled workers are additionally created suspended, assigned to a
// kill-on-close Job Object, and resumed by worker_containment_windows.go.
// Legacy one-shot commands remain direct-child-only.
func configureProcessCommand(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return cmd.Process.Kill()
	}
}

func killProcessTree(process *os.Process) error {
	if process == nil {
		return nil
	}
	return process.Kill()
}

// Windows Job Object ownership is the descendant-containment mechanism.
// Closing that job after the primary process is reaped terminates remaining
// descendants and waits for the active-process count to reach zero.
func terminateWorkerDescendants(process *os.Process) error { return nil }

// The Job Object Close operation below performs the authoritative descendant
// wait on Windows; there is no portable process-group query equivalent here.
func waitWorkerDescendants(process *os.Process, timeout time.Duration) error { return nil }
