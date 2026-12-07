// Command deploy schedules an idempotent release deployment request.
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
		ReleaseID     string `json:"release_id"`
		ArtifactDigest string `json:"artifact_digest"`
		Target        string `json:"target"`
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
	if req.Params.ReleaseID == "" || req.Params.ArtifactDigest == "" || req.Params.Target == "" {
		return writeError("params.release_id, params.artifact_digest, and params.target are required")
	}
	deploymentID := release.DeploymentID(req.Params.ReleaseID, req.Params.Target, req.Params.ArtifactDigest)
	return writeResult(map[string]any{
		"deployment_id": deploymentID,
		"release_id": req.Params.ReleaseID,
		"target": req.Params.Target,
		"status": "scheduled",
		"steps": []string{"validating", "processing", "notifying"},
	})
}

func writeResult(result map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result: result})
}

func writeError(message string) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error: message})
}
