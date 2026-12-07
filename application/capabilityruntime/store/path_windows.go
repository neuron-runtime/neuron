//go:build windows

package store

import (
	"os"

	"golang.org/x/sys/windows"
)

// Windows junctions and other reparse points are not always reported as
// ModeSymlink by os.Lstat. Inspect the native attribute as well.
func isPathSymlinkOrReparse(path string, info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	attributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return true
	}
	return attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
