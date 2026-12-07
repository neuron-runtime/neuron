// Command checks validates a release document for the release pipeline.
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
		Document string `json:"document"`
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
	if req.Params.Document == "" {
		return writeError("params.document is required")
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(req.Params.Document), &doc); err != nil {
		return writeError(fmt.Sprintf("decode release document: %v", err))
	}
	validated := release.ValidateDocument(doc)
	checks := make([]map[string]any, 0, len(validated.Checks))
	for _, check := range validated.Checks {
		checks = append(checks, map[string]any{
			"name": check.Name, "passed": check.Passed, "detail": check.Detail,
		})
	}
	return writeResult(map[string]any{
		"release_id": validated.ReleaseID,
		"version": validated.Version,
		"passed": validated.Passed,
		"check_count": len(validated.Checks),
		"checks": checks,
		"failures": validated.Failures,
	})
}

func writeResult(result map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result: result})
}

func writeError(message string) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error: message})
}
