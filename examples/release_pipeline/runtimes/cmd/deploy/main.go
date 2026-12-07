// Command deploy returns a deterministic deployment simulation receipt. It
// does not contact or mutate an external deployment provider.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/neuron-runtime/neuron/examples/release_pipeline/runtimes/internal/release"
)

type requestEnvelope struct {
	Params struct {
		ReleaseID      string `json:"release_id"`
		ArtifactDigest string `json:"artifact_digest"`
		Target         string `json:"target"`
	} `json:"params"`
}

type responseEnvelope struct {
	Result map[string]any `json:"result,omitempty"`
	Error  string         `json:"error,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("read request: %w", err)
	}

	var req requestEnvelope
	if err := json.Unmarshal(data, &req); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}

	params := req.Params
	if params.ReleaseID == "" || params.Target == "" || !release.ValidDigest(params.ArtifactDigest) {
		return writeError("params.release_id, params.target, and a valid params.artifact_digest are required")
	}

	return writeResult(map[string]any{
		"deployment_id": release.DeploymentID(params.ReleaseID, params.Target, params.ArtifactDigest),
		"release_id":    params.ReleaseID,
		"target":        params.Target,
		"status":        "simulated",
		"steps":         []string{"validated", "deployment_recorded", "notification_queued"},
		"simulation":    true,
	})
}

func writeResult(result map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result: result})
}

func writeError(message string) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error: message})
}
