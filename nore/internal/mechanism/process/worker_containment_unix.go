//go:build aix || darwin || dragonfly || freebsd || netbsd || openbsd || solaris

package process

import (
	"io"
	"os/exec"
)

func prepareWorkerCommand(cmd *exec.Cmd) error { return nil }

func fallbackWorkerCommandStart(cmd *exec.Cmd, startErr error) bool { return false }

func containWorkerProcess(cmd *exec.Cmd) (io.Closer, error) { return nil, nil }
