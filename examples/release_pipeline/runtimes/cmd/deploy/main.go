// +build ignore

// Command deploy schedules a release deployment. It is a capability runtime
// that computes a deterministic deployment_id from release_id, target, and
// artifact_digest, and returns a scheduled status. This is pure and idempotent:
// the same inputs always produce the same deployment_id, making at-least-once
// redelivery safe.
//
// +nexgen
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

// Request mirrors the protocol request for the deploy capability.
type Request struct {
	ReleaseID    string `json:"release_id"`
	ArtifactDigest string `json:"artifact_digest"`
	Target       string `json:"target"`
}

// Response mirrors the protocol response for the deploy capability.
type Response struct {
	DeploymentID string `json:"deployment_id"`
	ReleaseID    string `json:"release_id"`
	Target       string `json:"target"`
	Status       string `json:"status"`
	Steps        []string `json:"steps"`
}

func main() {
	req, err := readRequest()
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid request: %v\n", err)
		os.Exit(1)
	}

	resp := deployRelease(req)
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

func deployRelease(req Request) Response {
	deploymentID := DeploymentID(req.ReleaseID, req.Target, req.ArtifactDigest)
	steps := []string{"validating", "processing", "notifying"}
	return Response{
		DeploymentID: deploymentID,
		ReleaseID:    req.ReleaseID,
		Target:       req.Target,
		Status:       "scheduled",
		Steps:        steps,
	}
}

// DeploymentID returns the sha256 hex of "<release_id>/<target>/<artifact_digest>".
func DeploymentID(releaseID, target, artifactDigest string) string {
	input := fmt.Sprintf("%s/%s/%s", releaseID, target, artifactDigest)
	return computeSHA256(input)
}

func computeSHA256(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}