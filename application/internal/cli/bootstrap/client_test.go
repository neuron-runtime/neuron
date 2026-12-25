package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeExecutable creates a file that behaves like a runnable xiron-engine binary.
func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestResolveEngineBinaryCustomOverrideWins(t *testing.T) {
	explicit := "/usr/local/bin/custom-xiron-engine"
	got, err := resolveEngineBinary(explicit, "/opt/xiron/xiron")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != explicit {
		t.Fatalf("got %q, want %q", got, explicit)
	}
}

func TestResolveEngineBinaryPrefersBundledSibling(t *testing.T) {
	binDir := t.TempDir()
	sibling := filepath.Join(binDir, "xiron-engine")
	writeExecutable(t, sibling)

	got, err := resolveEngineBinary("", filepath.Join(binDir, "xiron"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != sibling {
		t.Fatalf("got %q, want the bundled sibling %q", got, sibling)
	}
}

func TestResolveEngineBinaryCheckoutFallback(t *testing.T) {
	t.Setenv("PATH", "")
	root := t.TempDir()
	// Simulate a checkout three levels deep under the current directory.
	cwd := filepath.Join(root, "one/two/three")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", cwd, err)
	}
	daemon := filepath.Join(root, "runtime/cmd/xiron-engine/xiron-engine")
	writeExecutable(t, daemon)

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	got, err := resolveEngineBinary("", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != daemon {
		t.Fatalf("got %q, want the checkout daemon %q", got, daemon)
	}
}

func TestResolveEngineBinaryNotFound(t *testing.T) {
	t.Setenv("PATH", "")
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	cwd := t.TempDir()
	if err := os.Chdir(cwd); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	_, err = resolveEngineBinary("", filepath.Join(t.TempDir(), "xiron"))
	if err == nil {
		t.Fatal("expected an error when no xiron-engine binary can be found")
	}
	if !strings.Contains(err.Error(), "--engine-path") {
		t.Fatalf("error should guide the user to set --engine-path, got: %v", err)
	}
}
