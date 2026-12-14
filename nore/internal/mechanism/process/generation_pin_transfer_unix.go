//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package process

import (
	"errors"
	"os"
	"os/exec"
)

func workerPinTransferSupported() bool { return true }

func attachWorkerGenerationPin(cmd *exec.Cmd, pin *os.File) error {
	if cmd == nil || pin == nil {
		return errors.New("process provider: command and generation pin are required")
	}
	if len(cmd.ExtraFiles) != 0 {
		return errors.New("process provider: generation pin descriptor slot is already occupied")
	}
	cmd.ExtraFiles = []*os.File{pin}
	return nil
}
