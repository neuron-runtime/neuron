// Table tests for the release pipeline pure helpers.
package release

import (
	"encoding/json"
	"testing"
)

func TestComputeDigest(t *testing.T) {
	expected := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	result := ComputeDigest("hello")
	if result != expected {
		t.Errorf("ComputeDigest('hello') = %s; expected %s", result, expected)
	}
}

func TestDeploymentID(t *testing.T) {
	id := DeploymentID("release-1", "staging", "abc123")
	if len(id) != 64 {
		t.Errorf("DeploymentID length = %d; expected 64", len(id))
	}
}

func TestManifestDigest(t *testing.T) {
	arts := []Artifact{
		{Name: "artifact-a", Platform: "linux-amd64", Digest: "digest-a"},
		{Name: "artifact-b", Platform: "darwin-arm64", Digest: "digest-b"},
	}
	result := ManifestDigest(arts)
	if len(result) != 64 {
		t.Errorf("ManifestDigest length = %d; expected 64", len(result))
	}
}

func TestValidateDocument(t *testing.T) {
	validJSON := `{"release_id": "1.0.0", "version": "1.0.0", "artifacts": [{"name": "art1", "platform": "linux"}]}`
	doc := make(map[string]interface{})
	if err := json.Unmarshal([]byte(validJSON), &doc); err != nil {
		t.Fatalf("failed to parse valid JSON: %v", err)
	}
	result := ValidateDocument(doc)
	if !result.Passed {
		t.Errorf("ValidateDocument(valid) passed=false; failures=%v", result.Failures)
	}
	if result.ReleaseID != "1.0.0" {
		t.Errorf("ValidateDocument ReleaseID = %s; expected 1.0.0", result.ReleaseID)
	}
	if result.Version != "1.0.0" {
		t.Errorf("ValidateDocument Version = %s; expected 1.0.0", result.Version)
	}

	// Invalid: bad semver
	invalidSemver := `{"release_id": "1", "version": "not-semver", "artifacts": [{"name": "art1", "platform": "linux"}]}`
	doc2 := make(map[string]interface{})
	if err := json.Unmarshal([]byte(invalidSemver), &doc2); err != nil {
		t.Fatalf("failed to parse JSON: %v", err)
	}
	result2 := ValidateDocument(doc2)
	if result2.Passed {
		t.Error("ValidateDocument(bad-semver) should have passed=false")
	}
	if len(result2.Failures) == 0 {
		t.Error("ValidateDocument(bad-semver) should have failures")
	}

	// Invalid: duplicate artifact names
	dupArt := `{"release_id": "1.0.0", "version": "1.0.0", "artifacts": [{"name": "art1", "platform": "linux"}, {"name": "art1", "platform": "darwin"}]}`
	doc3 := make(map[string]interface{})
	if err := json.Unmarshal([]byte(dupArt), &doc3); err != nil {
		t.Fatalf("failed to parse JSON: %v", err)
	}
	result3 := ValidateDocument(doc3)
	if result3.Passed {
		t.Error("ValidateDocument(dup-artifact) should have passed=false")
	}
	if len(result3.Failures) == 0 {
		t.Error("ValidateDocument(dup-artifact) should have failures")
	}

	// Invalid: empty document
	empty := `{}`
	doc4 := make(map[string]interface{})
	if err := json.Unmarshal([]byte(empty), &doc4); err != nil {
		t.Fatalf("failed to parse JSON: %v", err)
	}
	result4 := ValidateDocument(doc4)
	if result4.Passed {
		t.Error("ValidateDocument(empty) should have passed=false")
	}
}