//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package process

import (
	"io"
	"os/exec"
)

func prepareWorkerCommand(cmd *exec.Cmd) error { return nil }

func containWorkerProcess(cmd *exec.Cmd) (io.Closer, error) { return nil, nil }
