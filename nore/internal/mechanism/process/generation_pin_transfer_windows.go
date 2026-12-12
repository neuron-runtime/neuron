//go:build windows

package process

import (
	"errors"
	"os"
	"os/exec"
)

// Windows LockFileEx byte-range locks are not inherited by child processes,
// even when the underlying file handle is inherited. The Go worker SDK instead
// reacquires an independent shared pin from the canonical store root and frozen
// generation identity during startup. Keep descriptor transfer disabled: passing
// the handle would not transfer ownership of the LockFileEx lock.
func workerPinTransferSupported() bool { return false }

func attachWorkerGenerationPin(cmd *exec.Cmd, pin *os.File) error {
	return errors.New("process provider: generation pin transfer is unsupported on Windows")
}
