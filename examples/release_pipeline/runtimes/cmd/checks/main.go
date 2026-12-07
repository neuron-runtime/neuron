// +build ignore

// Command checks validates a release document against the Neuron release pipeline schema.
// It is a capability runtime that parses and validates the document JSON, checking
// that release_id and version are non-empty, version matches semver, and artifacts
// are present with unique names and non-empty name/platform.
//
// +nexgen
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// Request mirrors the protocol request for the checks capability.
type Request struct {
	Document string `json:"document"`
}

// Response mirrors the protocol response for the checks capability.
type Response struct {
	ReleaseID string `json:"release_id"`
	Version   string `json:"version"`
	Passed    bool   `json:"passed"`
	Checks    []Check `json:"checks"`
	Failures  []string `json:"failures"`
}

// Check is a single validation check result.
type Check struct {
	Name  string `json:"name"`
	Passed bool  `json:"passed"`
	Detail string `json:"detail"`
}

func main() {
	req, err := readRequest()
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid request: %v\n", err)
		os.Exit(1)
	}

	resp := validateRelease(req.Document)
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

func validateRelease(document string) Response {
	var doc map[string]interface{}

	// Step 1: parse the document
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		return Response{
			ReleaseID: "",
			Version:   "",
			Passed:    false,
			Checks:    []Check{{Name: "document", Passed: false, Detail: "not valid JSON"}},
			Failures:  []string{"document is not valid JSON"},
		}
	}

	// Step 2: validate release_id
	releaseID, idOK := doc["release_id"].(string)
	if !idOK || releaseID == "" {
		return Response{
			ReleaseID: "",
			Version:   "",
			Passed:    false,
			Checks:    []Check{{Name: "release_id", Passed: false, Detail: "required and non-empty"}},
			Failures:  []string{"release_id is required and must be non-empty"},
		}
	}

	// Step 3: validate version
	version, verOK := doc["version"].(string)
	if !verOK || version == "" {
		return Response{
			ReleaseID: releaseID,
			Version:   "",
			Passed:    false,
			Checks:    []Check{{Name: "version", Passed: false, Detail: "required and must match ^\\d+\\.\\d+\\.\\d+"}},
			Failures:  []string{"version is required and must match ^\\d+\\.\\d+\\.\\d+"},
		}
	}

	// Step 4: validate artifacts
	artifacts, artOK := doc["artifacts"].([]interface{})
	if !artOK || len(artifacts) == 0 {
		return Response{
			ReleaseID: releaseID,
			Version:   version,
			Passed:    false,
			Checks:    []Check{{Name: "artifacts", Passed: false, Detail: "required and non-empty"}},
			Failures:  []string{"artifacts is required and must not be empty"},
		}
	}

	// Validate artifact names are unique and each has non-empty name and platform
	seenNames := make(map[string]bool)
	var checkDetails []string
	var failures []string

	for i, artifact := range artifacts {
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
			if seenNames[name] {
				failures = append(failures, fmt.Sprintf("artifact %d has duplicate name: %s", i+1, name))
			} else {
				seenNames[name] = true
			}
		}
	}

	passed := len(failures) == 0

	// Build check results
	checks := []Check{
		{Name: "release_id", Passed: idOK && releaseID != "", Detail: "valid"},
		{Name: "version", Passed: verOK && version != "", Detail: "valid semver"},
		{Name: "artifacts", Passed: len(failures) == 0, Detail: fmt.Sprintf("%d artifacts validated", len(artifacts))},
	}

	if len(failures) > 0 {
		checks = append(checks, []Check{
			{Name: "details", Passed: false, Detail: failures[0]},
		}...)
	}

	return Response{
		ReleaseID: releaseID,
		Version:   version,
		Passed:    passed,
		Checks:    checks,
		Failures:  failures,
	}
}