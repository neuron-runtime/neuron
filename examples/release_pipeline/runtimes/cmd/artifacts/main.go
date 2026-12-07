// Command artifacts validates artifact declarations and calculates a canonical
// aggregate digest. Release policy (including SemVer) remains the validator's job.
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

	releaseID, _ := doc["release_id"].(string)
	version, _ := doc["version"].(string)
	raw, ok := doc["artifacts"].([]any)
	if !ok || len(raw) == 0 {
		return writeError("release descriptor artifacts are required")
	}

	artifacts := make([]release.Artifact, 0, len(raw))
	refs := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for index, value := range raw {
		item, ok := value.(map[string]any)
		if !ok {
			return writeError(fmt.Sprintf("artifact %d must be an object", index+1))
		}

		name, _ := item["name"].(string)
		platform, _ := item["platform"].(string)
		digest, _ := item["digest"].(string)
		if name == "" || platform == "" || !release.ValidDigest(digest) {
			return writeError(fmt.Sprintf(
				"artifact %d requires name, platform, and a valid SHA-256 digest",
				index+1,
			))
		}

		identity := name + "/" + platform
		if _, exists := seen[identity]; exists {
			return writeError("duplicate artifact identity: " + identity)
		}
		seen[identity] = struct{}{}
		artifacts = append(artifacts, release.Artifact{
			Name: name, Platform: platform, Digest: digest,
		})
		refs = append(refs, fmt.Sprintf("%s@%s#%s", name, platform, digest))
	}

	return writeResult(map[string]any{
		"release_id":      releaseID,
		"version":         version,
		"manifest_digest": release.ManifestDigest(artifacts),
		"artifacts":       refs,
	})
}

func writeResult(result map[string]any) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result: result})
}

func writeError(message string) error {
	return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error: message})
}
