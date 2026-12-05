// Package result implements the `neuron result` command. It retrieves the
// resolved Assembly result for an execution scoped to its owning instance.
package result

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/neuron-runtime/neuron/application/config"
	"github.com/neuron-runtime/neuron/application/internal/cli/bootstrap"
	"github.com/neuron-runtime/neuron/application/internal/cli/command"
	"github.com/neuron-runtime/neuron/shared/types/protocol"
	"github.com/spf13/cobra"
)

// New returns the `neuron result` command, which retrieves a result using both
// the owning instance ID and the execution ID.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   command.Result + " <instance-id> <execution-id>",
		Short: "Retrieve the Assembly result for a completed execution",
		Long: "Retrieve the resolved Assembly result for an execution within its owning " +
			"instance. Both IDs are required; an execution ID alone is not an access " +
			"capability. A non-terminal execution returns HTTP 409. Unknown executions " +
			"and cross-instance mismatches both return HTTP 404.",
		Args: cobra.ExactArgs(2),
		RunE: resultCmdHandler,
	}

	cmd.Flags().Bool("json", false, "Render the result as JSON")

	return cmd
}

func resultCmdHandler(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	instanceID := strings.TrimSpace(args[0])
	executionID := strings.TrimSpace(args[1])
	if instanceID == "" {
		return fmt.Errorf("instance ID is required")
	}
	if executionID == "" {
		return fmt.Errorf("execution ID is required")
	}

	jsonOutput, err := cmd.Flags().GetBool("json")
	if err != nil {
		return fmt.Errorf("get json flag: %w", err)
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
	result, err := c.Result(ctx, instanceID, executionID)
	if err != nil {
		return err
	}

	if jsonOutput {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal result: %w", err)
		}
		fmt.Fprintln(cmd.OutOrStdout(), string(data))
	} else {
		writeTextResult(cmd, result)
	}

	if result.Error != nil {
		return fmt.Errorf("execution failed: %s", result.Error.Message)
	}
	return nil
}

func writeTextResult(cmd *cobra.Command, result protocol.ExecutionResultResponse) {
	fmt.Fprintf(cmd.OutOrStdout(), "status: %s\n", result.Status)
	if values, ok := result.Result.(map[string]any); ok {
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			fmt.Fprintf(cmd.OutOrStdout(), "  %s: %v\n", key, values[key])
		}
	} else if result.Result != nil {
		fmt.Fprintf(cmd.OutOrStdout(), "result: %v\n", result.Result)
	}
	if result.Error != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "error: %s\n", result.Error.Message)
	}
}
