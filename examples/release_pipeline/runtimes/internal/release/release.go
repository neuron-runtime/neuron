// Package release contains deterministic domain logic for the release-pipeline
// capability runtimes. It performs no filesystem or network I/O.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	semverPattern = regexp.MustCompile("^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(-((0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*))?(\\+[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?$")
	digestPattern = regexp.MustCompile("^(sha256:)?[a-fA-F0-9]{64}$")
)

func ComputeDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
func ValidDigest(value string) bool { return digestPattern.MatchString(value) }
func DeploymentID(releaseID, target, artifactDigest string) string {
	return ComputeDigest(fmt.Sprintf("%s/%s/%s", releaseID, target, strings.TrimPrefix(artifactDigest, "sha256:")))
}
func ManifestDigest(artifacts []Artifact) string {
	lines := make([]string, len(artifacts))
	for i, artifact := range artifacts {
		lines[i] = fmt.Sprintf("%s/%s/%s", artifact.Name, artifact.Platform, strings.TrimPrefix(artifact.Digest, "sha256:"))
	}
	sort.Strings(lines)
	return ComputeDigest(strings.Join(lines, "\n"))
}

type Artifact struct {
	Name string
	Platform string
	Digest string
}

func ValidateDocument(doc map[string]interface{}) *ValidationResult {
	result := &ValidationResult{Passed: true, Checks: []CheckResult{}, Failures: []string{}}
	fail := func(message string) {
		result.Failures = append(result.Failures, message)
		result.Passed = false
	}
	if id, ok := doc["release_id"].(string); !ok || strings.TrimSpace(id) == "" {
		fail("release_id is required and must be non-empty")
	} else {
		result.ReleaseID = id
		result.Checks = append(result.Checks, CheckResult{Name: "release_id", Passed: true, Detail: "present"})
	}
	if version, ok := doc["version"].(string); !ok || !semverPattern.MatchString(version) {
		fail("version must be a valid SemVer 2.0.0 version")
	} else {
		result.Version = version
		result.Checks = append(result.Checks, CheckResult{Name: "version", Passed: true, Detail: "valid SemVer 2.0.0"})
	}
	values, ok := doc["artifacts"].([]interface{})
	if !ok || len(values) == 0 {
		fail("artifacts is required and must not be empty")
		return result
	}
	seen := make(map[string]struct{}, len(values))
	valid := true
	for index, value := range values {
		item, ok := value.(map[string]interface{})
		if !ok {
			fail(fmt.Sprintf("artifact %d must be an object", index+1))
			valid = false
			continue
		}
		name, nameOK := item["name"].(string)
		platform, platformOK := item["platform"].(string)
		digest, digestOK := item["digest"].(string)
		if !nameOK || strings.TrimSpace(name) == "" {
			fail(fmt.Sprintf("artifact %d requires a non-empty name", index+1))
			valid = false
		}
		if !platformOK || strings.TrimSpace(platform) == "" {
			fail(fmt.Sprintf("artifact %d requires a non-empty platform", index+1))
			valid = false
		}
		if !digestOK || !ValidDigest(digest) {
			fail(fmt.Sprintf("artifact %d requires a 64-character SHA-256 digest (optionally prefixed sha256:)", index+1))
			valid = false
		}
		if nameOK && platformOK && name != "" && platform != "" {
			identity := name + "/" + platform
			if _, exists := seen[identity]; exists {
				fail(fmt.Sprintf("artifact %d duplicates identity %s", index+1, identity))
				valid = false
			}
			seen[identity] = struct{}{}
		}
	}
	if valid {
		result.Checks = append(result.Checks, CheckResult{Name: "artifacts", Passed: true, Detail: fmt.Sprintf("%d unique artifacts with SHA-256 digests", len(values))})
	} else {
		result.Checks = append(result.Checks, CheckResult{Name: "artifacts", Passed: false, Detail: "artifact validation failed"})
	}
	return result
}

type ValidationResult struct {
	Passed bool
	Checks []CheckResult
	Failures []string
	ReleaseID string
	Version string
}
type CheckResult struct {
	Name string
	Passed bool
	Detail string
}
