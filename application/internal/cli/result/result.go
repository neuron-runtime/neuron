// Package result implements the `neuron result` command. It retrieves the
// resolved Assembly result for a completed execution by execution ID.
package result

import (
	"encoding/json"
	"fmt"

	"github.com/neuron-runtime/neuron/application/config"
	"github.com/neuron-runtime/neuron/application/internal/cli/bootstrap"
	"github.com/neuron-runtime/neuron/application/internal/cli/command"
	"github.com/spf13/cobra"
)

// New returns the `neuron result` command, which retrieves the resolved Assembly
// result for a completed execution by execution ID.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   command.Result,
		Short: "Retrieve the Assembly result for a completed execution",
		Long: "Retrieve the resolved Assembly result for a completed execution by " +
			"execution ID. The execution must be in a terminal state (completed or " +
			"failed). A non-terminal execution returns an error (HTTP 409 Conflict). " +
			"An unknown execution ID returns 404 Not Found.",
		RunE: resultCmdHandler,
	}

	f := cmd.Flags()
	f.StringP("execution", "e", "", "Execution ID to retrieve result for")
	f.StringVarP(&format, "format", "o", "json", "Output format (json, text)")

	return cmd
}

var format string

func resultCmdHandler(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()

	// Get the execution ID flag
	executionID, err := cmd.Flags().GetString("execution")
	if err != nil {
		return fmt.Errorf("get execution flag: %w", err)
	}
	if executionID == "" {
		return fmt.Errorf("execution ID is required")
	}

	// Load config. The CLI config is injected as a value plus a presence bit.
	cfg, ok := config.FromContext(ctx)
	if !ok {
		return fmt.Errorf("configuration not loaded")
	}

	// Use the same project-runtime discovery and authentication path as the
	// other instance-domain commands. This also honors an explicitly configured
	// remote endpoint.
	c, cleanup, err := bootstrap.SetupInstanceClient(ctx, bootstrap.Options{Config: cfg})
	if err != nil {
		return fmt.Errorf("connect to runtime: %w", err)
	}
	defer cleanup()

	// Retrieve the result once; the endpoint reports 404 for unknown IDs and
	// 409 while an execution is non-terminal.
	result, err := c.Result(ctx, executionID)
	if err != nil {
		return err
	}

	if format != "json" && format != "text" {
		return fmt.Errorf("unknown format %q (expected json or text)", format)
	}

	if format == "json" {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal result: %w", err)
		}
		fmt.Fprintln(cmd.OutOrStdout(), string(data))
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "status: %s\n", result.Status)
		if values, ok := result.Result.(map[string]any); ok {
			for k, v := range values {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s: %v\n", k, v)
			}
		} else if result.Result != nil {
			fmt.Fprintf(cmd.OutOrStdout(), "result: %v\n", result.Result)
		}
		if result.Error != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "error: %s\n", result.Error.Message)
			return fmt.Errorf("execution failed: %s", result.Error.Message)
		}
	}

	if result.Error != nil {
		return fmt.Errorf("execution failed: %s", result.Error.Message)
	}
	return nil
}
