package release

import (
	"encoding/json"
	"testing"
)

func TestComputeDigest(t *testing.T) {
	const expected = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got := ComputeDigest("hello"); got != expected {
		t.Fatalf("ComputeDigest(hello) = %s, want %s", got, expected)
	}
}

func TestValidDigest(t *testing.T) {
	valid := "sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if !ValidDigest(valid) || !ValidDigest(valid[len("sha256:"):]) {
		t.Fatal("expected prefixed and unprefixed SHA-256 digests to validate")
	}
	for _, value := range []string{"", "abc", "sha256:xyz", "sha256:" + string(make([]byte, 64))} {
		if ValidDigest(value) {
			t.Errorf("ValidDigest(%q) unexpectedly succeeded", value)
		}
	}
}

func decodeDocument(t *testing.T, input string) map[string]interface{} {
	t.Helper()
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(input), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

const digestA = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

func TestValidateDocument(t *testing.T) {
	valid := decodeDocument(t, `{"release_id":"rel-42","version":"1.2.3-rc.1+build.7","artifacts":[{"name":"api","platform":"linux-amd64","digest":"`+digestA+`"}]}`)
	result := ValidateDocument(valid)
	if !result.Passed || result.ReleaseID != "rel-42" || result.Version != "1.2.3-rc.1+build.7" {
		t.Fatalf("valid descriptor rejected: %#v", result)
	}
}

func TestValidateDocumentRejectsInvalidSemverAndMissingDigest(t *testing.T) {
	doc := decodeDocument(t, `{"release_id":"rel-1","version":"01.2.3","artifacts":[{"name":"api","platform":"linux-amd64"}]}`)
	result := ValidateDocument(doc)
	if result.Passed || len(result.Failures) < 2 {
		t.Fatalf("expected semver and digest failures, got %#v", result)
	}
}

func TestValidateDocumentRejectsDuplicateArtifactIdentity(t *testing.T) {
	doc := decodeDocument(t, `{"release_id":"rel-1","version":"1.2.3","artifacts":[{"name":"api","platform":"linux-amd64","digest":"`+digestA+`"},{"name":"api","platform":"linux-amd64","digest":"`+digestA+`"}]}`)
	if ValidateDocument(doc).Passed {
		t.Fatal("duplicate artifact identity unexpectedly passed")
	}
}

func TestManifestDigestIsOrderIndependent(t *testing.T) {
	a := Artifact{Name: "api", Platform: "linux-amd64", Digest: digestA}
	b := Artifact{Name: "worker", Platform: "linux-arm64", Digest: digestA}
	if ManifestDigest([]Artifact{a, b}) != ManifestDigest([]Artifact{b, a}) {
		t.Fatal("canonical manifest digest depends on input ordering")
	}
}

func TestDeploymentIDIsDeterministicAndInputSensitive(t *testing.T) {
	first := DeploymentID("rel-1", "staging", digestA)
	if first != DeploymentID("rel-1", "staging", digestA) {
		t.Fatal("deployment id is not deterministic")
	}
	if first == DeploymentID("rel-1", "production", digestA) {
		t.Fatal("deployment id did not vary with target")
	}
}
