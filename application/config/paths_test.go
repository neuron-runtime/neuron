package config

import (
	"os"
	"path/filepath"
	"testing"
)

func setPathTestHome(t *testing.T, home, configRoot string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", configRoot)
	t.Setenv("APPDATA", configRoot)
}

func TestGlobalConfigPathReusesLegacyConfigUntilXironConfigExists(t *testing.T) {
	home := t.TempDir()
	configRoot := filepath.Join(home, "config")
	setPathTestHome(t, home, configRoot)

	legacy := filepath.Join(configRoot, "neuron", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatalf("create legacy config directory: %v", err)
	}
	if err := os.WriteFile(legacy, []byte("legacy: true\n"), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	got, err := GlobalConfigPath()
	if err != nil {
		t.Fatalf("GlobalConfigPath: %v", err)
	}
	if got != legacy {
		t.Fatalf("GlobalConfigPath = %q, want existing legacy path %q", got, legacy)
	}

	current := filepath.Join(configRoot, "xiron", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(current), 0o700); err != nil {
		t.Fatalf("create Xiron config directory: %v", err)
	}
	if err := os.WriteFile(current, []byte("xiron: true\n"), 0o600); err != nil {
		t.Fatalf("write Xiron config: %v", err)
	}
	got, err = GlobalConfigPath()
	if err != nil {
		t.Fatalf("GlobalConfigPath after migration: %v", err)
	}
	if got != current {
		t.Fatalf("GlobalConfigPath after migration = %q, want %q", got, current)
	}
}

func TestDefaultLocalSocketUsesXironNameAndLegacyFallback(t *testing.T) {
	t.Setenv("XIRON_SOCKET", "/run/xiron/engine.sock")
	t.Setenv("NEURON_SOCKET", "/run/neuron/nore.sock")
	if got := DefaultLocalSocket(); got != "/run/xiron/engine.sock" {
		t.Fatalf("DefaultLocalSocket = %q, want Xiron override", got)
	}

	t.Setenv("XIRON_SOCKET", "")
	if got := DefaultLocalSocket(); got != "/run/neuron/nore.sock" {
		t.Fatalf("DefaultLocalSocket legacy fallback = %q", got)
	}
}

func TestDefaultDataDirReusesLegacyStateUntilXironDirectoryExists(t *testing.T) {
	home := t.TempDir()
	setPathTestHome(t, home, filepath.Join(home, "config"))
	t.Setenv("XIRON_DATA_DIR", "")
	t.Setenv("NEURON_DATA_DIR", "")

	legacy := filepath.Join(home, ".neuron", "nore")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatalf("create legacy data directory: %v", err)
	}
	if got := DefaultDataDir(); got != legacy {
		t.Fatalf("DefaultDataDir = %q, want existing legacy directory %q", got, legacy)
	}

	current := filepath.Join(home, ".local", "share", "xiron")
	if err := os.MkdirAll(current, 0o700); err != nil {
		t.Fatalf("create Xiron data directory: %v", err)
	}
	if got := DefaultDataDir(); got != current {
		t.Fatalf("DefaultDataDir after Xiron initialization = %q, want %q", got, current)
	}
}

func TestDefaultDataDirEnvironmentPrecedence(t *testing.T) {
	t.Setenv("XIRON_DATA_DIR", "/var/lib/xiron")
	t.Setenv("NEURON_DATA_DIR", "/var/lib/neuron")
	if got := DefaultDataDir(); got != "/var/lib/xiron" {
		t.Fatalf("DefaultDataDir = %q, want Xiron override", got)
	}

	t.Setenv("XIRON_DATA_DIR", "")
	if got := DefaultDataDir(); got != "/var/lib/neuron" {
		t.Fatalf("DefaultDataDir legacy fallback = %q", got)
	}
}

func TestDefaultStoreDirReusesLegacyExecutorStoreUntilXironStoreExists(t *testing.T) {
	home := t.TempDir()
	setPathTestHome(t, home, filepath.Join(home, "config"))
	t.Setenv("XIRON_EXECUTOR_STORE", "")
	t.Setenv("NEURON_CAPABILITY_RUNTIME_STORE", "")

	legacy := filepath.Join(home, ".neuron", "capabilityRuntimes")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatalf("create legacy executor store: %v", err)
	}
	if got := DefaultStoreDir(); got != legacy {
		t.Fatalf("DefaultStoreDir = %q, want existing legacy store %q", got, legacy)
	}

	current := filepath.Join(home, ".xiron", "executors")
	if err := os.MkdirAll(current, 0o700); err != nil {
		t.Fatalf("create Xiron executor store: %v", err)
	}
	if got := DefaultStoreDir(); got != current {
		t.Fatalf("DefaultStoreDir after Xiron initialization = %q, want %q", got, current)
	}
}

func TestDefaultStoreDirEnvironmentPrecedence(t *testing.T) {
	t.Setenv("XIRON_EXECUTOR_STORE", "/var/lib/xiron/executors")
	t.Setenv("NEURON_CAPABILITY_RUNTIME_STORE", "/var/lib/neuron/capabilityRuntimes")
	if got := DefaultStoreDir(); got != "/var/lib/xiron/executors" {
		t.Fatalf("DefaultStoreDir = %q, want Xiron override", got)
	}

	t.Setenv("XIRON_EXECUTOR_STORE", "")
	if got := DefaultStoreDir(); got != "/var/lib/neuron/capabilityRuntimes" {
		t.Fatalf("DefaultStoreDir legacy fallback = %q", got)
	}
}
