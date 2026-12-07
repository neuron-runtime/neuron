//go:build windows

package store

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// acquireVersionFileLock obtains an exclusive cross-process byte-range lock.
// LockFileEx's fail-immediately mode lets the retry loop observe cancellation.
func acquireVersionFileLock(ctx context.Context, file *os.File) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	handle := windows.Handle(file.Fd())
	var overlapped windows.Overlapped
	for {
		err := windows.LockFileEx(
			handle,
			windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
			0,
			1,
			0,
			&overlapped,
		)
		if err == nil {
			return func() {
				_ = windows.UnlockFileEx(handle, 0, 1, 0, &overlapped)
			}, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, err
		}

		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
