//go:build windows

package store

import "golang.org/x/sys/windows"

// publishActivePointer uses a same-volume Windows rename with replacement and
// write-through semantics. The temporary file is created beside active.json, so
// the move cannot cross volumes. MOVEFILE_REPLACE_EXISTING avoids a remove/rename
// gap while MOVEFILE_WRITE_THROUGH requests durable completion before return.
func publishActivePointer(tempPath, activePath string) error {
	from, err := windows.UTF16PtrFromString(tempPath)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(activePath)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(
		from,
		to,
		windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH,
	)
}
