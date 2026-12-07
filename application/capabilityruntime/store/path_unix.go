//go:build unix

package store

import "os"

func isPathSymlinkOrReparse(path string, info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}
