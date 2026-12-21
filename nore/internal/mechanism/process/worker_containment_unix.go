//go:build aix || darwin || dragonfly || freebsd || netbsd || openbsd || solaris

package process

import (
	"context"
	"io"
	"os/exec"
)

func prepareWorkerCommand(cmd *exec.Cmd) error { return nil }

func fallbackWorkerCommandStart(cmd *exec.Cmd, startErr error) bool { return false }

func containWorkerProcess(cmd *exec.Cmd) (io.Closer, error) { return nil, nil }

func containWorkerProcessContext(cmd *exec.Cmd, _ context.Context) (io.Closer, error) {
	return containWorkerProcess(cmd)
}

func workerCommandNeedsThreadLock(*exec.Cmd) bool { return false }

