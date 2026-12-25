package executor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/xiron-runtime/xiron/application/executor"
	execstore "github.com/xiron-runtime/xiron/application/executor/store"
)

func TestInstallerDoesNotReuseTamperedContentAddressedHit(t *testing.T) {
	root, manifest := writeInstallerReleaseSource(t, "example:integrity", "1.0.0")
	store, err := execstore.NewFileassemblyStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	installer := &executor.Installer{Store: store, Downloader: executor.NewHTTPDownloader()}
	pkg := &executor.Package{
		Type: "example:integrity", Version: "1.0.0", Registry: "local",
		Artifact: executor.Artifact{
			URL:    "file://" + filepath.Join(root, "runtime-bin"),
			Name:   "runtime-bin",
			SHA256: manifest.Platforms[executor.HostPlatform()].SHA256,
		},
		Manifest: installerManifestBytes(t, manifest),
	}
	if _, err := installer.Install(context.Background(), pkg); err != nil {
		t.Fatalf("initial install: %v", err)
	}
	installed, err := store.Get(context.Background(), pkg.Type, pkg.Version)
	if err != nil {
		t.Fatalf("get installed package: %v", err)
	}
	if err := executor.VerifyInstalled(context.Background(), store, installed); err != nil {
		t.Fatalf("verify intact installed package: %v", err)
	}
	if err := os.WriteFile(filepath.Join(installed.RootDir, "runtime-bin"), []byte("tampered payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := executor.VerifyInstalled(context.Background(), store, installed); !errors.Is(err, executor.ErrIntegrityConflict) {
		t.Fatalf("verify tampered cache entry: want ErrIntegrityConflict, got %v", err)
	}
	if _, err := installer.Install(context.Background(), pkg); !errors.Is(err, executor.ErrIntegrityConflict) {
		t.Fatalf("reinstall of tampered cache entry: want ErrIntegrityConflict, got %v", err)
	}
}
