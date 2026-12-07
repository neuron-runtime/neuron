// Package release provides pure helper functions for the release pipeline
// capability runtimes. These functions are deterministic, have no I/O, and
// can be tested without a running Neuron runtime.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// ComputeDigest returns the sha256 hex digest of the given string.
func ComputeDigest(s string) string {
	hash := sha256.Sum256([]byte(s))
	return hex.EncodeToString(hash[:])
}

// DeploymentID returns the sha256 hex of "<release_id>/<target>/<artifact_digest>".
// This is the deterministic deployment ID used for at-least-once redelivery safety.
func DeploymentID(releaseID, target, artifactDigest string) string {
	input := fmt.Sprintf("%s/%s/%s", releaseID, target, artifactDigest)
	return ComputeDigest(input)
}

// ManifestDigest returns the sha256 hex over the newline-joined sorted
// "name/platform/digest" lines from the artifacts list.
func ManifestDigest(artifacts []Artifact) string {
	lines := make([]string, len(artifacts))
	for i, a := range artifacts {
		lines[i] = fmt.Sprintf("%s/%s/%s", a.Name, a.Platform, a.Digest)
	}
	sort.Strings(lines)
	joined := strings.Join(lines, "\n")
	return ComputeDigest(joined)
}

// Artifact represents a release artifact with its name, platform, and digest.
type Artifact struct {
	Name    string
	Platform string
	Digest  string
}

// ValidateDocument checks a release document and returns validation results.
// It validates: document parses as JSON, release_id and version are non-empty,
// version matches ^\d+\.\d+\.\d+, artifacts are non-empty, artifact names are
// unique, and each artifact has non-empty name and platform.
func ValidateDocument(doc map[string]interface{}) *ValidationResult {
	result := &ValidationResult{}

	// release_id
	rid, ok := doc["release_id"].(string)
	if !ok || rid == "" {
		result.Failures = append(result.Failures, "release_id is required and must be non-empty")
		result.Passed = false
	} else {
		result.ReleaseID = rid
		result.Checks = append(result.Checks, CheckResult{Name: "release_id", Passed: true, Detail: "valid"})
	}

	// version
	ver, ok := doc["version"].(string)
	if !ok || ver == "" {
		result.Failures = append(result.Failures, "version is required and must match ^\\d+\\.\\d+\\.\\d+")
		result.Passed = false
	} else {
		// simple semver check: exactly three dot-separated numeric parts
		parts := strings.Split(ver, ".")
		if len(parts) == 3 && isNumeric(parts[0]) && isNumeric(parts[1]) && isNumeric(parts[2]) {
			result.Version = ver
			result.Checks = append(result.Checks, CheckResult{Name: "version", Passed: true, Detail: fmt.Sprintf("semver %s valid", ver)})
		} else {
			result.Failures = append(result.Failures, fmt.Sprintf("version %s must match ^\\\\d+\\\\.\\\\d+\\\\.\\\\d+", ver))
			result.Passed = false
		}
	}

	// artifacts
	artVals, ok := doc["artifacts"].([]interface{})
	if !ok || len(artVals) == 0 {
		result.Failures = append(result.Failures, "artifacts is required and must not be empty")
		result.Passed = false
	} else {
		seen := make(map[string]bool)
		allValid := true
		for i, av := range artVals {
			am, ok := av.(map[string]interface{})
			if !ok {
				result.Failures = append(result.Failures, fmt.Sprintf("artifact %d is not an object", i+1))
				allValid = false
				continue
			}
			name, nok := am["name"].(string)
			platform, pok := am["platform"].(string)
			if !nok || name == "" {
				result.Failures = append(result.Failures, fmt.Sprintf("artifact %d has empty or missing name", i+1))
				allValid = false
			}
			if !pok || platform == "" {
				result.Failures = append(result.Failures, fmt.Sprintf("artifact %d has empty or missing platform", i+1))
				allValid = false
			}
			if nok && name != "" {
				if seen[name] {
					result.Failures = append(result.Failures, fmt.Sprintf("artifact %d has duplicate name: %s", i+1, name))
					allValid = false
				}
				seen[name] = true
			}
		}
		if allValid && len(seen) > 0 {
			result.Checks = append(result.Checks, CheckResult{Name: "artifacts", Passed: true, Detail: fmt.Sprintf("%d unique artifacts valid", len(seen))})
		} else if len(result.Checks) == 0 || result.Checks[len(result.Checks)-1].Name != "artifacts" {
			result.Checks = append(result.Checks, CheckResult{Name: "artifacts", Passed: false, Detail: "artifact validation failed"})
		}

		result.Passed = len(result.Failures) == 0
	}

	return result
}

// isNumeric reports whether s consists entirely of Unicode digits.
func isNumeric(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// ValidationResult holds the result of validating a release document.
type ValidationResult struct {
	Passed  bool
	Checks  []CheckResult
	Failures []string
	ReleaseID string
	Version string
}

// CheckResult holds a single check result.
type CheckResult struct {
	Name      string
	Passed    bool
	Detail    string
}