package capabilityruntime

import (
	"strings"
	"testing"
)

// TestValidatePathSegment pins the single authoritative path rule. These are
// untrusted values taken from runtime names, store paths, and manifest fields,
// so every rejection must happen before any filesystem operation.
func TestValidatePathSegment(t *testing.T) {
	for _, segment := range []string{"github", "read", "echo.wasm", "a-b_c", "1.0.0", "v1.0.0-beta.1"} {
		if err := ValidatePathSegment(segment); err != nil {
			t.Errorf("ValidatePathSegment(%q) rejected a safe segment: %v", segment, err)
		}
	}

	invalid := []struct {
		segment string
		want    string
	}{
		{"", "empty"},
		{"   ", "empty"},
		{".", "reserved"},
		{"..", "reserved"},
		{"a\x00b", "NUL"},
		{"/etc", "absolute"},
		{"C:", "drive"},
		{"C:/x", "drive"},
		{"a/b", "separator"},
		{`a\b`, "separator"},
		{`\\server`, "separator"},
		{"a:b", "reserved ':'"},
	}
	for _, tc := range invalid {
		err := ValidatePathSegment(tc.segment)
		if err == nil {
			t.Errorf("ValidatePathSegment(%q) accepted an unsafe segment", tc.segment)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidatePathSegment(%q) error %q does not mention %q", tc.segment, err, tc.want)
		}
	}
}

// TestValidateRelativePath proves joined manifest paths reuse the segment rule
// and reject traversal and absolute paths before they reach a store root.
func TestValidateRelativePath(t *testing.T) {
	for _, path := range []string{"echo.wasm", "bin/run.sh", "a/b/c"} {
		if err := validateRelativePath(path); err != nil {
			t.Errorf("validateRelativePath(%q) rejected a safe path: %v", path, err)
		}
	}

	invalid := []struct {
		path string
		want string
	}{
		{"", "empty"},
		{"/bin/echo", "absolute"},
		{".", "reserved"},
		{"..", "reserved"},
		{"bin/../echo", "reserved"},
		{"bin/./echo", "reserved"},
		{"a//b", "empty"},
		{"a/", "empty"},
		{`bin\echo`, "separator"},
		{"C:/echo", "drive"},
		{"a\x00b", "NUL"},
	}
	for _, tc := range invalid {
		err := validateRelativePath(tc.path)
		if err == nil {
			t.Errorf("validateRelativePath(%q) accepted an unsafe path", tc.path)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("validateRelativePath(%q) error %q does not mention %q", tc.path, err, tc.want)
		}
	}
}

// TestParseTypeUsesPathValidation verifies that the existing name API is the
// gate for unsafe names without changing the representation of valid ones.
func TestParseTypeUsesPathValidation(t *testing.T) {
	split, err := ParseType("neuron-runtime:github:read")
	if err != nil {
		t.Fatalf("ParseType on a valid nested name: %v", err)
	}
	if split.Owner != "neuron-runtime" || strings.Join(split.PathSegments, "/") != "github/read" {
		t.Errorf("ParseType changed valid name semantics: %+v", split)
	}

	invalid := []struct {
		name string
		want string
	}{
		{"../evil:read", "separator"},
		{"owner:../evil", "separator"},
		{"/owner:read", "absolute"},
		{"owner:/tool", "absolute"},
		{"owner:bin/tool", "separator"},
		{`owner:bin\tool`, "separator"},
		{"owner:a\x00b", "NUL"},
	}
	for _, tc := range invalid {
		got, err := ParseType(tc.name)
		if err == nil {
			t.Errorf("ParseType(%q) accepted an unsafe name: %+v", tc.name, got)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParseType(%q) error %q does not mention %q", tc.name, err, tc.want)
		}
	}
}

// TestTypePathUsesPathValidation proves store-relative paths cannot be built
// from a name whose segments would escape the store root.
func TestTypePathUsesPathValidation(t *testing.T) {
	got, err := TypePath("neuron-runtime:github:read")
	if err != nil {
		t.Fatalf("TypePath on a valid name: %v", err)
	}
	if got != "neuron-runtime/github/read" {
		t.Errorf("TypePath = %q, want neuron-runtime/github/read", got)
	}
	for _, name := range []string{"../evil:read", "owner:../evil", "owner:bin/tool", "/owner:read"} {
		if path, err := TypePath(name); err == nil {
			t.Errorf("TypePath(%q) = %q, want an error", name, path)
		}
	}
}
