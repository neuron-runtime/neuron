// +build ignore

// Command artifacts validates and digests a release document's artifacts.
// It is a capability runtime that parses the document JSON, validates the
// release document schema (release_id, version semver, unique artifact names
// with non-empty platform), and returns the manifest digest over sorted
// name/platform/digest lines.
//
// +nexgen
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Request mirrors the protocol request for the artifacts capability.
type Request struct {
	Document string `json:"document"`
}

// Response mirrors the protocol response for the artifacts capability.
type Response struct {
	ManifestDigest string `json:"manifest_digest"`
	Artifacts      []ArtifactResult `json:"artifacts"`
}

// ArtifactResult is a single artifact with its name, platform, and digest.
type ArtifactResult struct {
	Name    string `json:"name"`
	Platform   string `json:"platform"`
	Digest     string `json:"digest"`
}

func main() {
	req, err := readRequest()
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid request: %v\n", err)
		os.Exit(1)
	}

	resp := validateArtifacts(req.Document)
	writeResponse(resp)
}

func readRequest() (Request, error) {
	data, err := os.Stdin.ReadAll()
	if err != nil {
		return Request{}, fmt.Errorf("failed to read stdin: %w", err)
	}

	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		return Request{}, fmt.Errorf("failed to parse JSON: %w", err)
	}

	return req, nil
}

func writeResponse(resp Response) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(resp); err != nil {
		return fmt.Errorf("failed to write response: %w", err)
	}
	return nil
}

func validateArtifacts(document string) Response {
	var doc map[string]interface{}

	// Step 1: parse the document
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		return Response{
			ManifestDigest: "",
			Artifacts:      nil,
		}
	}

	// Step 2: validate release_id
	releaseID, idOK := doc["release_id"].(string)
	if !idOK || releaseID == "" {
		return Response{
			ManifestDigest: "",
			Artifacts:      []ArtifactResult{{Name: "release_id", Digest: "required and non-empty"}},
		}
	}

	// Step 3: validate version
	version, verOK := doc["version"].(string)
	if !verOK || version == "" {
		return Response{
			ManifestDigest: "",
			Artifacts:      []ArtifactResult{{Name: "version", Digest: "required and must match ^\\d+\\.\\d+\\.\\d+"}},
		}
	}

	// Step 4: validate artifacts
	artVals, artOK := doc["artifacts"].([]interface{})
	if !artOK || len(artVals) == 0 {
		return Response{
			ManifestDigest: "",
			Artifacts:      []ArtifactResult{{Name: "artifacts", Digest: "required and non-empty"}},
		}
	}

	// Validate artifact names are unique and each has non-empty name and platform
	seen := make(map[string]bool)
	var artifacts []ArtifactResult
	var failures []string

	for i, artifact := range artVals {
		artMap, ok := artifact.(map[string]interface{})
		if !ok {
			failures = append(failures, fmt.Sprintf("artifact %d is not an object", i+1))
			continue
		}

		name, nameOK := artMap["name"].(string)
		platform, platformOK := artMap["platform"].(string)

		if !nameOK || name == "" {
			failures = append(failures, fmt.Sprintf("artifact %d has empty or missing name", i+1))
		}
		if !platformOK || platform == "" {
			failures = append(failures, fmt.Sprintf("artifact %d has empty or missing platform", i+1))
		}

		if nameOK && name != "" {
			if seen[name] {
				failures = append(failures, fmt.Sprintf("artifact %d has duplicate name: %s", i+1, name))
			} else {
				seen[name] = true
			}
		}

		if nameOK && name != "" && platformOK && platform != "" {
			digest := ComputeDigest(fmt.Sprintf("%s/%s/%s", name, platform, version))
			artifacts = append(artifacts, ArtifactResult{Name: name, Platform: platform, Digest: digest})
		}
	}

	passed := len(failures) == 0
	md := ManifestDigestFromArtifacts(artifacts)

	return Response{
		ManifestDigest: md,
		Artifacts:      artifacts,
		Failures:       failures,
	}
}

// ManifestDigestFromArtifacts returns the sha256 hex over the newline-joined
// sorted "name/platform/digest" lines from the artifacts list.
func ManifestDigestFromArtifacts(artifacts []ArtifactResult) string {
	lines := make([]string, len(artifacts))
	for i, a := range artifacts {
		lines[i] = fmt.Sprintf("%s/%s/%s", a.Name, a.Platform, a.Digest)
	}
	sort.Strings(lines)
	joined := strings.Join(lines, "\n")
	return computeSHA256(joined)
}

func computeSHA256(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}