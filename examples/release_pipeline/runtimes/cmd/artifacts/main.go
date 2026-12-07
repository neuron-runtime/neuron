// Command artifacts validates and deterministically digests a release's artifact list.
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
	Result map[string]any `json:"result"`
	Error  string         `json:"error,omitempty"`
}

type artifactResult struct {
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Digest   string `json:"digest"`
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
	if !validated.Passed {
		return writeError(fmt.Sprintf("release document validation failed: %v", validated.Failures))
	}
	rawArtifacts, ok := doc["artifacts"].([]any)
	if !ok || len(rawArtifacts) == 0 {
		return writeError("release document artifacts are required")
	}
	artifacts := make([]release.Artifact, 0, len(rawArtifacts))
	results := make([]artifactResult, 0, len(rawArtifacts))
	for _, raw := range rawArtifacts {
		item, ok := raw.(map[string]any)
		if !ok {
			return writeError("each artifact must be an object")
		}
		name, _ := item["name"].(string)
		platform, _ := item["platform"].(string)
		digest, _ := item["digest"].(string)
		if digest == "" {
			digest = release.ComputeDigest(name + "/" + platform + "/" + validated.Version)
		}
		artifacts = append(artifacts, release.Artifact{Name: name, Platform: platform, Digest: digest})
		results = append(results, artifactResult{Name: name, Platform: platform, Digest: digest})
	}
	return writeResult(map[string]any{
		"manifest_digest": release.ManifestDigest(artifacts),
		"artifacts": results,
	})
}

func writeResult(result map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result: result})
}

func writeError(message string) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error: message})
}
