package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// TestInstalledDirRejectsEscapingPathSegments proves store paths are joined
// only from validated single segments. The type path was already validated;
// version and digest paths must follow the same authoritative rule.
func TestInstalledDirRejectsEscapingPathSegments(t *testing.T) {
	s := newStore(t)

	cases := []struct {
		name    string
		typ     string
		version string
		digest  string
	}{
		{name: "type traversal", typ: "../escape", version: "1.0.0", digest: "sha256:abc"},
		{name: "version traversal", typ: "example:echo", version: "../escape", digest: "sha256:abc"},
		{name: "version absolute", typ: "example:echo", version: "/escape", digest: "sha256:abc"},
		{name: "digest traversal", typ: "example:echo", version: "1.0.0", digest: "sha256:../escape"},
		{name: "digest parent", typ: "example:echo", version: "1.0.0", digest: ".."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.InstalledDir(tc.typ, tc.version, tc.digest); err == nil {
				t.Fatal("InstalledDir accepted an unsafe store path segment")
			}
		})
	}
}

// TestGetAndRemoveRejectEscapingVersion proves read and removal paths apply
// the same containment check as installation paths, instead of reporting a
// misleading not-found after joining an unsafe version.
func TestGetAndRemoveRejectEscapingVersion(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	if _, err := s.Get(ctx, "example:echo", "../escape"); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get unsafe version error = %v, want a path validation error", err)
	}
	if err := s.Remove(ctx, "example:echo", "../escape"); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Remove unsafe version error = %v, want a path validation error", err)
	}
}

// TestInstalledDirUsesPortableDigestSegment keeps the exact sha256 digest
// in metadata while using a colon-free directory name on every platform.
func TestInstalledDirUsesPortableDigestSegment(t *testing.T) {
	s := newStore(t)
	digest := "sha256:" + strings.Repeat("a", 64)

	got, err := s.InstalledDir("example:echo", "1.0.0", digest)
	if err != nil {
		t.Fatalf("InstalledDir: %v", err)
	}
	want := filepath.Join(s.Root(), "example", "echo", "1.0.0", strings.TrimPrefix(digest, "sha256:"))
	if got != want {
		t.Errorf("InstalledDir = %q, want %q", got, want)
	}
}

func TestStoreRejectsSymlinkedVersionDirectory(t *testing.T) {
	s := newStore(t)
	typePath, err := capabilityrt.TypePath("example:echo")
	if err != nil {
		t.Fatal(err)
	}
	versionDir := filepath.Join(s.Root(), typePath, "1.0.0")
	if err := os.MkdirAll(filepath.Dir(versionDir), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, versionDir); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}

	if _, err := s.Get(context.Background(), "example:echo", "1.0.0"); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get through symlinked version directory = %v, want path integrity error", err)
	}
	if err := s.Remove(context.Background(), "example:echo", "1.0.0"); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Remove through symlinked version directory = %v, want path integrity error", err)
	}
	_, err = s.Commit(context.Background(), stageTransactionCandidate(t, s, transactionDigestA), "example:echo", "1.0.0", transactionDigestA)
	if err == nil {
		t.Fatal("Commit through symlinked version directory succeeded")
	}
}

func TestGetRejectsSymlinkedDigestDirectoryAndInstallRecord(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	installed, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	digestBackup := installed.RootDir + ".backup"
	if err := os.Rename(installed.RootDir, digestBackup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(digestBackup, installed.RootDir); err != nil {
		if renameErr := os.Rename(digestBackup, installed.RootDir); renameErr != nil {
			t.Fatalf("restore digest directory after unsupported symlink: %v", renameErr)
		}
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	if _, err := s.Get(ctx, transactionType, transactionVersion); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get through symlinked digest directory = %v, want integrity error", err)
	}
	if err := os.Remove(installed.RootDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(digestBackup, installed.RootDir); err != nil {
		t.Fatal(err)
	}

	recordPath := filepath.Join(installed.RootDir, capabilityrt.InstallFile)
	recordBackup := recordPath + ".backup"
	if err := os.Rename(recordPath, recordBackup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(recordBackup, recordPath); err != nil {
		if renameErr := os.Rename(recordBackup, recordPath); renameErr != nil {
			t.Fatalf("restore install record after unsupported symlink: %v", renameErr)
		}
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	if _, err := s.Get(ctx, transactionType, transactionVersion); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get through symlinked install record = %v, want integrity error", err)
	}
	if err := os.Remove(recordPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(recordBackup, recordPath); err != nil {
		t.Fatal(err)
	}
}

func TestGetRejectsSymlinkedActivePointer(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	installed, err := s.Commit(ctx, stageTransactionCandidate(t, s, transactionDigestA), transactionType, transactionVersion, transactionDigestA)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	activePath := filepath.Join(filepath.Dir(installed.RootDir), activeInstallFile)
	backupPath := activePath + ".backup"
	if err := os.Rename(activePath, backupPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(backupPath, activePath); err != nil {
		if renameErr := os.Rename(backupPath, activePath); renameErr != nil {
			t.Fatalf("restore active pointer after unsupported symlink: %v", renameErr)
		}
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	if _, err := s.Get(ctx, transactionType, transactionVersion); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get through symlinked active pointer = %v, want integrity error", err)
	}
}
