//go:build unix

package store

import (
	"fmt"
	"os"
	"path/filepath"
)

// publishActivePointer atomically replaces the active pointer on POSIX
// systems. The temporary file is created in the same directory, so rename
// stays on the same filesystem. Syncing the directory makes the name update
// durable.
func publishActivePointer(tempPath, activePath string) error {
	if err := os.Rename(tempPath, activePath); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(activePath))
	if err != nil {
		return fmt.Errorf("open active pointer directory for sync: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync active pointer directory: %w", err)
	}
	return nil
}
