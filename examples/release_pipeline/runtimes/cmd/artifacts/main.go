// Command artifacts validates artifact digest inputs and calculates a canonical
// aggregate manifest digest. It does not claim to hash artifact file contents.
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
	if err != nil { return fmt.Errorf("read request: %w", err) }
	var req requestEnvelope
	if err := json.Unmarshal(data, &req); err != nil { return fmt.Errorf("decode request: %w", err) }
	if req.Params.Document == "" { return writeError("params.document is required") }
	var doc map[string]any
	if err := json.Unmarshal([]byte(req.Params.Document), &doc); err != nil { return writeError(fmt.Sprintf("decode release document: %v", err)) }
	validated := release.ValidateDocument(doc)
	if !validated.Passed { return writeError(fmt.Sprintf("release descriptor failed validation: %v", validated.Failures)) }
	raw, ok := doc["artifacts"].([]any)
	if !ok || len(raw) == 0 { return writeError("release descriptor artifacts are required") }
	artifacts := make([]release.Artifact, 0, len(raw))
	refs := make([]string, 0, len(raw))
	for _, value := range raw {
		item, ok := value.(map[string]any)
		if !ok { return writeError("each artifact must be an object") }
		name, _ := item["name"].(string)
		platform, _ := item["platform"].(string)
		digest, _ := item["digest"].(string)
		if !release.ValidDigest(digest) { return writeError("each artifact must provide a valid SHA-256 digest; synthetic digests are not generated") }
		artifacts = append(artifacts, release.Artifact{Name:name, Platform:platform, Digest:digest})
		refs = append(refs, fmt.Sprintf("%s@%s#%s", name, platform, digest))
	}
	return writeResult(map[string]any{
		"release_id": validated.ReleaseID,
		"version": validated.Version,
		"manifest_digest": release.ManifestDigest(artifacts),
		"artifacts": refs,
	})
}
func writeResult(result map[string]any) error { return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Result:result}) }
func writeError(message string) error { return json.NewEncoder(os.Stdout).Encode(responseEnvelope{Error:message}) }
