//go:build unix

package runtimepin

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAcquireRejectsSymlinkLockPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.lock")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "generation.lock")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Acquire(context.Background(), link, Shared); err == nil {
		t.Fatal("Acquire on symlink unexpectedly succeeded")
	}
}
