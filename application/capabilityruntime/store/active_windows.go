//go:build windows

package store

import (
	"golang.org/x/sys/windows"
)

// publishActivePointer uses a same-volume Windows rename with replacement and
// write-through semantics. The temp file is created beside active.json, so the
// move cannot cross volumes. MOVEFILE_REPLACE_EXISTING avoids a remove/rename
// gap while MOVEFILE_WRITE_THROUGH requests durable completion before return.
func publishActivePointer(tempPath, activePath string) error {
	return windows.MoveFileEx(
		mustUTF16Ptr(tempPath),
		mustUTF16Ptr(activePath),
		windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH,
	)
}

func mustUTF16Ptr(path string) *uint16 {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		panic(err)
	}
	return ptr
}
