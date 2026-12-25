package daemon

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/xiron-runtime/xiron/application/config"
	enginedaemon "github.com/xiron-runtime/xiron/application/daemon"
	"github.com/xiron-runtime/xiron/application/internal/cli/command"
	"github.com/xiron-runtime/xiron/application/internal/cli/ui"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   command.Daemon,
		Short: "Manage the local background runtime process",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(newStopCmd())

	return cmd
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the background runtime process",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
			defer cancel()

			cfg, ok := config.FromContext(cmd.Context())
			if !ok {
				return fmt.Errorf("configuration not loaded")
			}

			manager := enginedaemon.NewManager(enginedaemon.ConfigFromEffective(cfg), nil)

			// Daemon lifecycle is progress, not a machine-readable record:
			// render it on stderr through the step runner.
			rep := ui.New(cmd.ErrOrStderr())
			defer rep.Stop()

			rep.Info("Stopping background runtime process...")

			if err := manager.Stop(ctx); err != nil {
				if errors.Is(err, enginedaemon.ErrNotRunning) {
					rep.Info("Daemon is not currently running.")
					return nil
				}
				rep.Fail("Failed to stop the daemon")
				return fmt.Errorf("failed to stop daemon: %w", err)
			}

			rep.OK("Daemon stopped successfully.")
			return nil
		},
	}
}
