//go:build windows

package process

import (
	"os"
	"os/exec"
)

// Windows process-tree containment requires a Job Object with kill-on-close.
// Until that handle is owned by the provider and tested across host crashes,
// retain the direct-child behavior and do not claim descendant containment.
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
