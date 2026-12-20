//go:build windows

package process

import (
	"os"
	"context"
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

// The Job Object Close operation below performs the authoritative descendant
// wait on Windows; there is no portable process-group query equivalent here.
func waitWorkerDescendants(process *os.Process, timeout time.Duration) error { return nil }

// waitWorkerDescendantsContext is intentionally a no-op on Windows. Pooled
// workers are assigned to a kill-on-close Job Object before their primary
// thread is resumed; the Job Object's CloseContext path terminates and waits
// for every process in that containment boundary. A process-group probe would
// be both inapplicable and weaker than that authoritative accounting.
func waitWorkerDescendantsContext(ctx context.Context, process *os.Process, timeout time.Duration) error {
	return nil
}
