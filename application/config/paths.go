package config

import (
	"os"
	"path/filepath"
	"strings"
)

// GlobalDir returns the machine/user-level Xiron configuration directory.
func GlobalDir() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "xiron"), nil
}

// GlobalConfigPath returns the path of the global configuration file.
func GlobalConfigPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	current := filepath.Join(configDir, "xiron", "config.yaml")
	legacy := filepath.Join(configDir, "neuron", "config.yaml")
	if fileExists(legacy) && !fileExists(current) {
		return legacy, nil
	}
	return current, nil
}

// ProjectStateDir returns the project-local Xiron state directory.
func ProjectStateDir(projectRoot string) string {
	return filepath.Join(projectRoot, ".xiron")
}

// DefaultLocalSocket returns the default Unix socket for local clients.
func DefaultLocalSocket() string {
	if value := os.Getenv("XIRON_SOCKET"); value != "" {
		return value
	}
	if value := os.Getenv("NEURON_SOCKET"); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "/tmp/xiron/xiron-engine.sock"
	}
	return filepath.Join(home, ".xiron", "xiron-engine.sock")
}

// DefaultDataDir returns the default persistent data directory.
func DefaultDataDir() string {
	if value := os.Getenv("XIRON_DATA_DIR"); value != "" {
		return value
	}
	if value := os.Getenv("NEURON_DATA_DIR"); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "/tmp/xiron/data"
	}
	current := filepath.Join(home, ".local", "share", "xiron")
	legacy := filepath.Join(home, ".neuron", "nore")
	return preferExistingDirectory(current, legacy)
}

// DefaultPIDFile returns the default daemon PID file location.
func DefaultPIDFile() string {
	return filepath.Join(os.TempDir(), "xiron-engine.pid")
}

// Expand resolves a possibly-user-relative path into an absolute path.
//
// A leading "~" is expanded to the user's home directory; an otherwise
// relative path is resolved against baseDir. It returns the input unchanged
// when it is already absolute.
func Expand(path, baseDir string) string {
	if path == "" {
		return path
	}

	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}

	if !filepath.IsAbs(path) {
		base := baseDir
		if base == "" {
			base = "."
		}
		path = filepath.Join(base, path)
	}

	return filepath.Clean(path)
}


// preferExistingDirectory keeps an existing legacy data store when the new
// Xiron location has not been initialized yet. Once the new location exists,
// it becomes authoritative. This prevents a product rename from silently
// abandoning durable executions or installed immutable artifacts.
func preferExistingDirectory(current, legacy string) string {
	if directoryExists(current) {
		return current
	}
	if directoryExists(legacy) {
		return legacy
	}
	return current
}

func directoryExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
