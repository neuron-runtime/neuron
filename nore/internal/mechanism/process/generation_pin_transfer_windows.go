//go:build windows

package process

import (
	"errors"
	"os"
	"os/exec"
)

// Windows worker pin transfer stays disabled until suspended process creation
// and Job Object assignment can guarantee containment before user code runs.
func workerPinTransferSupported() bool { return false }

func attachWorkerGenerationPin(cmd *exec.Cmd, pin *os.File) error {
	return errors.New("process provider: generation pin transfer is unsupported on Windows")
}
