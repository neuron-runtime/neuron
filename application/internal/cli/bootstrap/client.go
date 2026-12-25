package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	goruntime "runtime"

	"github.com/xiron-runtime/xiron/application/client"
	"github.com/xiron-runtime/xiron/application/config"
	"github.com/xiron-runtime/xiron/application/connection"
	"github.com/xiron-runtime/xiron/application/daemon"
	"github.com/xiron-runtime/xiron/application/runtime"
)

// Options carries everything SetupClient needs. It is filled in by the CLI
// layer so bootstrap never has to read configuration or flags itself.
type Options struct {
	Config config.Config

	// Verbose controls whether a spawned local daemon attaches its output.
	Verbose bool
}

// SetupClient initializes the connection, ensures the daemon is running
// (if local), and returns the initialized client alongside a cleanup function.
func SetupClient(ctx context.Context, opts Options) (*client.Client, func(), error) {
	cfg := opts.Config

	var (
		conn  connection.Connection
		local *connection.Local
	)

	if cfg.Daemon.Endpoint != "" {
		// Use HTTP for remote execution (No daemon needed). The remote
		// constructor is the single place that resolves the API credential, so
		// it is used here rather than assembling a transport by hand.
		conn = connection.NewRemote(cfg.Daemon.Endpoint)
	} else {
		// Use Unix Socket for local execution
		local = connection.NewLocal(cfg.Daemon.Socket)
		conn = local
	}

	dCfg := daemon.ConfigFromEffective(cfg)

	// MAGIC: AttachOutput controls whether the daemon prints to the console!
	// If false, the daemon runs silently in the background.
	dCfg.AttachOutput = opts.Verbose

	// The daemon binary path is resolved lazily by the runtime manager: it is
	// needed only when a local daemon must be started. A daemon already running
	// (started by a previous command) is reused as-is, so a source-tree checkout
	// without --engine-path still works as long as the daemon is healthy.
	rtManager := runtime.NewManager(dCfg, conn, func() (string, error) { return EngineBinaryPath(cfg) })

	// Ensure N.O.R.E is running & accessible
	// If daemon.Endpoint is set, we simply ping the remote server and skip the daemon!
	if err := rtManager.Ensure(ctx, cfg.Daemon.Endpoint != ""); err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("failed to ensure Xiron runtime: %w", err)
	}

	// A daemon generates its API token when it starts, so a client that
	// connected before the daemon was running has no credential to present yet.
	// Resolving it after the daemon is up keeps the first command after a cold
	// start from being rejected as unauthenticated.
	if local != nil {
		local.LoadAPIToken()
	}

	// Create the Client SDK to return to the CLI command
	c := client.New(conn)

	cleanup := func() {
		_ = c.Close()
	}

	return c, cleanup, nil
}

// EngineBinaryPath resolves the xiron-engine binary, honoring an explicit config path
// first, then the bundled binary that ships next to the xiron executable, then
// the assembly PATH, and finally a local development fallback.
//
// Resolution order:
//
//  1. daemon.enginePath (config file, environment, or --engine-path). Explicit
//     override, always honored.
//  2. The bundled release binary: the product archive ships `xiron` and `xiron-engine`
//     side by side, so the CLI prefers a `xiron-engine` executable in its own directory
//     over anything on PATH.
//  3. `xiron-engine` on the assembly PATH (globally installed runtime).
//  4. Development fallback for a local repository checkout.
func EngineBinaryPath(cfg config.Config) (string, error) {
	return EngineBinaryPathFromPath(cfg.Daemon.EnginePath)
}

// EngineBinaryPathFromPath resolves the xiron-engine binary from an explicit override
// path and the standard fallbacks, without requiring a loaded project
// configuration. It is the entry point for commands that deliberately run
// outside a project, such as direct Executor invocation, where
// loading xiron.config.* is not permitted.
func EngineBinaryPathFromPath(custom string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		// Degrade gracefully: PATH and the checkout fallback remain usable.
		exe = ""
	}
	return resolveEngineBinary(custom, exe)
}

func resolveEngineBinary(custom, exe string) (string, error) {
	if custom != "" {
		return custom, nil
	}

	if exe != "" {
		sibling := filepath.Join(filepath.Dir(exe), binaryName("xiron-engine"))
		if isRunnable(sibling) {
			return sibling, nil
		}
	}

	if path, err := exec.LookPath("xiron-engine"); err == nil {
		return path, nil
	}

	if cwd, err := os.Getwd(); err == nil {
		for _, candidate := range []string{
			filepath.Join(cwd, "../../../runtime/cmd/xiron-engine/xiron-engine"),
			filepath.Join(cwd, "../../../runtime/cmd/xiron-engine/xiron-engine"),
			filepath.Join(cwd, "../../../runtime/cmd/xiron-engine/xiron-engine.exe"),
			filepath.Join(cwd, "runtime/cmd/xiron-engine/xiron-engine"),
			filepath.Join(cwd, "runtime/cmd/xiron-engine/xiron-engine"),
		} {
			if isRunnable(candidate) {
				return candidate, nil
			}
		}
	}

	return "", errors.New(
		"Xiron runtime binary not found: set --engine-path (or daemon.enginePath) to the runtime binary",
	)
}

// binaryName returns the platform-specific executable name.
func binaryName(name string) string {
	if goruntime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// isRunnable reports whether the path exists and is executable. On Windows the
// executable bit is unreliable, so existence is sufficient there.
func isRunnable(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return goruntime.GOOS == "windows" || info.Mode()&0o111 != 0
}
