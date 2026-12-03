// Package result implements the `neuron result` command. It retrieves the
// resolved Assembly result for a completed execution by execution ID.
package result

import (
	"encoding/json"
	"fmt"

	"github.com/neuron-runtime/neuron/application/client"
	"github.com/neuron-runtime/neuron/application/config"
	"github.com/neuron-runtime/neuron/application/internal/cli/command"
	"github.com/neuron-runtime/neuron/application/internal/cli/utils"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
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

	// Load config
	cfg, err := config.FromContext(ctx)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	// Create client
	endpoint, token, err := utils.ResolveEffectiveEndpoint(cfg)
	if err != nil {
		return fmt.Errorf("resolve endpoint: %w", err)
	}

	conn, err := utils.NewConnection(endpoint, token)
	if err != nil {
		return fmt.Errorf("create connection: %w", err)
	}
	defer conn.Close()

	c := client.New(conn)

	// Retrieve the result
	result, err := c.Result(ctx, executionID)
	if err != nil {
		return err
	}

	// Output the result
	if format == "json" {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal result: %w", err)
		}
		fmt.Fprintln(cmd.OutOrStdout(), string(data))
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "status: %s\n", result.Status)
		if result.Result != nil {
			for k, v := range result.Result {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s: %v\n", k, v)
			}
		}
		if result.Error != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "error: %s\n", result.Error)
		}
	}

	return nil
}
