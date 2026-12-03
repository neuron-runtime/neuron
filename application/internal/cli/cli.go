package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/neuron-runtime/neuron/application/config"
	"github.com/neuron-runtime/neuron/application/internal/cli/bootstrap"
	"github.com/neuron-runtime/neuron/application/internal/cli/build"
	"github.com/neuron-runtime/neuron/application/internal/cli/builtins"
	"github.com/neuron-runtime/neuron/application/internal/cli/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/internal/cli/command"
	"github.com/neuron-runtime/neuron/application/internal/cli/daemon"
	"github.com/neuron-runtime/neuron/application/internal/cli/initcmd"
	installcmd "github.com/neuron-runtime/neuron/application/internal/cli/installcmd"
	"github.com/neuron-runtime/neuron/application/internal/cli/instance"
	"github.com/neuron-runtime/neuron/application/internal/cli/newcmd"
	providercmd "github.com/neuron-runtime/neuron/application/internal/cli/provider"
	"github.com/neuron-runtime/neuron/application/internal/cli/register"
	resultcmd "github.com/neuron-runtime/neuron/application/internal/cli/result"
	"github.com/neuron-runtime/neuron/application/internal/cli/run"
	versioncmd "github.com/neuron-runtime/neuron/application/internal/cli/version"
	buildversion "github.com/neuron-runtime/neuron/shared/version"
	"github.com/spf13/cobra"
)

var cfgFile string

// buildProjectBeforeRun is the same pipeline used by `neuron build`.
// Keeping this seam makes the bare-command ordering testable without a runtime
// registry or a live N.O.R.E. process.
var buildProjectBeforeRun = build.ExecuteWith

var RootCmd = &cobra.Command{
	Use:     command.Neuron,
	Short:   "Build the project and start its foreground runtime.",
	Long:    "With no subcommand, Neuron builds and registers the project's Assemblies using the same pipeline as `neuron build`, then starts the foreground project runtime. Use `neuron build` to build and register without starting that runtime.",
	Version: buildversion.String(),
	RunE:    runProjectRuntime,
}

// Execute is called by main.go to start the CLI.
func Execute() error {
	return ExecuteContext(context.Background())
}

// ExecuteContext runs the CLI with a process-lifecycle context. The foreground
// project runtime receives an interrupt and is reaped before this method
// returns, so graceful shutdown can release its store lease.
func ExecuteContext(ctx context.Context) error {
	// Errors bubble up to main.go so there is exactly one, uniformly styled
	// error surface. SilenceUsage keeps spurious usage dumps out of error
	// output (each command owns its usage via cmd.Help()).
	RootCmd.SilenceErrors = true
	RootCmd.SilenceUsage = true
	return RootCmd.ExecuteContext(ctx)
}

func init() {
	RootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "project config file (defaults to neuron.config.json, then neuron.config.yaml/yml)")
	RootCmd.PersistentFlags().String("log-level", "info", "Set the assemblies logging level")
	RootCmd.PersistentFlags().BoolP("verbose", "v", false, "Enable verbose output (shows runtime logs)")
	RootCmd.PersistentFlags().String("remote", "", "Remote Neuron runtime endpoint (e.g., https://api.neuron.example.com)")
	RootCmd.PersistentFlags().String("nore-path", "", "Path to the Neuron runtime binary")
	RootCmd.PersistentFlags().Bool("force", false, "Force replacement (clear existing state before the command acts)")
	RootCmd.PersistentFlags().String("durability", "", "Execution durability mode: none, history, or durable (overrides runtime.execution.durability)")

	// --port applies to the project runtime that bare `neuron` starts. It is a
	// local flag so `neuron run --port` keeps its own endpoint-override
	// meaning, and the configuration loader owns the precedence and validation
	// exactly once.
	RootCmd.Flags().String("port", "", "Port for the project runtime (integer or \"auto\"; overrides runtime.port)")

	// Load the effective configuration once flags are parsed and inject it on
	// the command context so every subcommand can read it without touching
	// Viper itself. Direct Capability Runtime invocation is deliberately
	// project-independent and must not load neuron.config.*, so it opts out.
	RootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if run.DirectMode(cmd) {
			return nil
		}
		cfg, err := loadConfig(cmd)
		if err != nil {
			return err
		}
		cmd.SetContext(config.NewContext(cmd.Context(), cfg))
		return nil
	}

	RootCmd.AddCommand(
		run.New(),
		daemon.New(),
		initcmd.New(),
		build.New(),
		register.New(),
		instance.New(),
		resultcmd.New(),
		capabilityruntime.New(),
		capabilityruntime.NewDeprecatedAlias(),
		capabilityruntime.NewAddCmd(),
		capabilityruntime.NewRemoveCmd(),
		newcmd.New(),
		versioncmd.New(),
		installcmd.New(),
		providercmd.New(),
		builtins.New(),
	)
}

// loadConfig assembles the effective configuration from the resolved project
// directory and the parsed command-line overrides.
func loadConfig(cmd *cobra.Command) (config.Config, error) {
	projectDir, err := os.Getwd()
	if err != nil {
		return config.Config{}, fmt.Errorf("get current directory: %w", err)
	}

	// Subcommands may redirect the project root with --root. The config is
	// then resolved from that directory so it follows the project root.
	if root, err := cmd.Flags().GetString("root"); err == nil && root != "" {
		if filepath.IsAbs(root) {
			projectDir = root
		} else {
			projectDir = filepath.Join(projectDir, root)
		}
		projectDir = filepath.Clean(projectDir)
	}

	cli := map[string]any{}

	if remote, _ := cmd.Flags().GetString("remote"); remote != "" {
		cli["daemon.endpoint"] = remote
	}
	if path, _ := cmd.Flags().GetString("nore-path"); path != "" {
		cli["daemon.norePath"] = path
	}
	if durability, _ := cmd.Flags().GetString("durability"); durability != "" {
		cli["runtime.execution.durability"] = durability
	}
	// --port is defined only on the root command (bare `neuron`); subcommands
	// such as `run` define their own --port with endpoint-override semantics.
	// The root command is the only one without a parent; comparing against the
	// RootCmd value here would create an initialization cycle.
	if cmd.Parent() == nil {
		if port, _ := cmd.Flags().GetString("port"); port != "" {
			cli["runtime.port"] = port
		}
	}

	opts := config.Options{
		ProjectDir:  projectDir,
		Environment: true,
		CLI:         cli,
	}

	if cfgFile != "" {
		opts.ProjectPath = cfgFile
		opts.ProjectDir = filepath.Dir(cfgFile)
	}

	return config.Load(opts)
}


// runProjectRuntimeProcess starts the foreground N.O.R.E. child and gives it a
// bounded graceful-shutdown window when the CLI context is cancelled. The child
// is always waited/reaped before returning.
func runProjectRuntimeProcess(ctx context.Context, command *exec.Cmd) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return fmt.Errorf("start project runtime: %w", err)
	}

	waited := make(chan error, 1)
	go func() { waited <- command.Wait() }()

	select {
	case err := <-waited:
		return err
	case <-ctx.Done():
		if command.Process != nil {
			_ = command.Process.Signal(os.Interrupt)
		}
		timer := time.NewTimer(12 * time.Second)
		defer timer.Stop()
		select {
		case err := <-waited:
			return err
		case <-timer.C:
			if command.Process != nil {
				_ = command.Process.Kill()
			}
			return fmt.Errorf("project runtime did not stop after interrupt: %w", <-waited)
		}
	}
}

// runProjectRuntime is the entry point for bare `neuron` command.
// It starts the project runtime in the foreground (like `npm run dev`).
func runProjectRuntime(cmd *cobra.Command, args []string) error {
	// Load config to get project root
	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}

	// The bare `neuron` command starts a project runtime, so it must only run
	// inside a project. ProjectDir always resolves to a usable root (falling
	// back to the working directory for path resolution), so the real "is
	// this a project" signal is ConfigFile — the project configuration
	// (neuron.config.*) that was actually loaded, whether by discovery or
	// via --config.
	if cfg.ConfigFile == "" {
		return fmt.Errorf("no Neuron project found in current directory or ancestors; run `neuron init` first")
	}

	// Bare `neuron` is the development entry point: build and register the
	// project's declared Assemblies before starting N.O.R.E. This uses exactly
	// the same pipeline as `neuron build`, including manifest compilation,
	// capability-runtime resolution, and immutable build-record persistence.
	verbose, _ := cmd.Flags().GetBool("verbose")
	force, _ := cmd.Flags().GetBool("force")
	if err := buildProjectBeforeRun(cmd, build.Options{
		Root:    cfg.ProjectDir,
		Verbose: verbose,
		Force:   force,
	}); err != nil {
		return fmt.Errorf("build project before starting runtime: %w", err)
	}

	// Build the nore command
	noreBin, err := bootstrap.NoreBinaryPath(cfg)
	if err != nil {
		return fmt.Errorf("find nore binary: %w", err)
	}

	// Prepare arguments for nore --project
	noreArgs := []string{
		"--project",
		"--project-root", cfg.ProjectDir,
		"--host", cfg.Runtime.Host,
	}

	// Add port if configured
	if !cfg.Runtime.Port.IsAuto() {
		noreArgs = append(noreArgs, "--port", fmt.Sprintf("%d", cfg.Runtime.Port.Number))
	}

	// Add capability runtime store if configured
	if store := cfg.CapabilityRuntimes.StoreDir; store != "" {
		noreArgs = append(noreArgs, "--capability-runtime-store", store)
	}

	// Add detached drain timeout if configured
	if cfg.Runtime.DetachedDrainTimeout != "" {
		noreArgs = append(noreArgs, "--detached-drain-timeout", cfg.Runtime.DetachedDrainTimeout)
	}

	// Add workers
	noreArgs = append(noreArgs, "--workers", fmt.Sprintf("%d", cfg.Runtime.Workers.Max))

	// Add storage backend and data dir
	driver := cfg.Storage.Driver
	if driver == "" {
		driver = cfg.Storage.Provider
	}
	if driver != "" {
		noreArgs = append(noreArgs, "--storage-driver", driver)
	}

	dir := cfg.Storage.Directory
	if dir == "" {
		dir = cfg.Storage.Path
	}
	if dir != "" {
		noreArgs = append(noreArgs, "--data-dir", dir)
		noreArgs = append(noreArgs, "--storage-path", dir)
	}
	if cfg.Storage.DSN != "" {
		noreArgs = append(noreArgs, "--storage-dsn", cfg.Storage.DSN)
	}

	// Add durability mode (deployment-level; project config rejects it)
	durability := cfg.Runtime.Execution.Durability
	if durability != "" {
		noreArgs = append(noreArgs, "--durability", durability)
	}
	if cfg.Runtime.Execution.Retention.MaxAge != "" {
		noreArgs = append(noreArgs, "--retention-max-age", cfg.Runtime.Execution.Retention.MaxAge)
	}
	if cfg.Runtime.Execution.Retention.MaxArtifactsPerVersion > 0 {
		noreArgs = append(noreArgs, "--retention-max-artifacts-per-version", fmt.Sprintf("%d", cfg.Runtime.Execution.Retention.MaxArtifactsPerVersion))
	}

	// Operational wait/timer policy is deployment-level: the project file
	// rejects it, so the effective values come from global config, the
	// environment, or compiled defaults. Forward what Load validated so the
	// runtime enforces the same policy Neuron resolved.
	if policy := cfg.Runtime.Execution.WaitDeadlinePolicy; policy != "" {
		noreArgs = append(noreArgs, "--wait-deadline-policy", policy)
	}
	if lifetime := cfg.Runtime.Execution.MaxLifetime; lifetime != "" {
		noreArgs = append(noreArgs, "--execution-max-lifetime", lifetime)
	}
	if interval := cfg.Runtime.Execution.TimerPoll.Interval; interval != "" {
		noreArgs = append(noreArgs, "--timer-poll-interval", interval)
	}
	if batchSize := cfg.Runtime.Execution.TimerPoll.BatchSize; batchSize > 0 {
		noreArgs = append(noreArgs, "--timer-poll-batch-size", fmt.Sprintf("%d", batchSize))
	}

	// The built-in capability policy travels with the runtime: it states what
	// the built-in capability runtimes may reach, and the runtime enforces it.
	policy, err := cfg.BuiltinPolicy()
	if err != nil {
		return err
	}
	policyJSON, err := config.BuiltinPolicyJSON(policy)
	if err != nil {
		return err
	}
	noreArgs = append(noreArgs, "--builtin-policy", policyJSON)

	// Execute nore with the project's stdout/stderr so the user sees the logs
	noreCmd := exec.Command(noreBin, noreArgs...)
	noreCmd.Stdout = cmd.OutOrStdout()
	noreCmd.Stderr = cmd.ErrOrStderr()

	// Forward environment
	noreCmd.Env = os.Environ()

	// Add NEURON_API_TOKEN if set
	if token := os.Getenv("NEURON_API_TOKEN"); token != "" {
		noreCmd.Env = append(noreCmd.Env, "NEURON_API_TOKEN="+token)
	}

	// Run and wait. CommandContext is intentionally not used: its cancellation
	// kills the child before N.O.R.E. can drain instances and release its lease.
	if err := runProjectRuntimeProcess(cmd.Context(), noreCmd); err != nil {
		// Check if it was a signal interrupt
		if exitErr, ok := err.(*exec.ExitError); ok {
			if ws := exitErr.Sys(); ws != nil {
				if signum, ok := ws.(interface{ Signal() os.Signal }); ok {
					if signum.Signal() == os.Interrupt {
						return nil // Clean shutdown on Ctrl-C
					}
				}
			}
		}
		return fmt.Errorf("project runtime stopped: %w", err)
	}

	return nil
}
