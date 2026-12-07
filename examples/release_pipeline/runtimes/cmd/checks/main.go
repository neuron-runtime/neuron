// Command checks validates a release descriptor using the shared domain rules.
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

	validation := release.ValidateDocument(doc)
	checks := make([]string, 0, len(validation.Checks))
	for _, check := range validation.Checks {
		status := "failed"
		if check.Passed {
			status = "passed"
		}
		checks = append(checks, fmt.Sprintf("%s:%s:%s", check.Name, status, check.Detail))
	}

	result := make(map[string]any, 6)
	result["release_id"] = validation.ReleaseID
	result["version"] = validation.Version
	result["passed"] = validation.Passed
	result["check_count"] = len(validation.Checks)
	result["checks"] = checks
	result["failures"] = validation.Failures
	return writeResult(result)
}

func writeResult(result map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result: result})
}

func writeError(message string) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error: message})
}
