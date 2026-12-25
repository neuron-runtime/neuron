package client

import (
	"os"
	"path/filepath"
)

func DefaultSocketPath() string {
	if value := os.Getenv("XIRON_SOCKET"); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "/tmp/xiron/xiron-engine.sock"
	}
	return filepath.Join(home, ".xiron", "xiron-engine.sock")
}

func NewDefaultLocal() *Client {
	return NewLocal(DefaultSocketPath())
}
