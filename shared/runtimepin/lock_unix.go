//go:build unix

package runtimepin

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func openLockFile(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	if file == nil {
		_ = unix.Close(fd)
		return nil, errors.New("runtime pin: failed to wrap lock file descriptor")
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errors.New("runtime pin: lock path is not a regular file")
	}
	return file, nil
}

func acquireFileLock(ctx context.Context, file *os.File, mode Mode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	operation := unix.LOCK_SH
	if mode == Exclusive {
		operation = unix.LOCK_EX
	}
	for {
		err := unix.Flock(int(file.Fd()), operation|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		if err := waitRetry(ctx); err != nil {
			return err
		}
	}
}

func releaseFileLock(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_UN)
}
