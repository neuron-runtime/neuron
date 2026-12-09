//go:build !windows

package runtimepin

import "os"

func isSymlinkOrReparse(path string, info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}
