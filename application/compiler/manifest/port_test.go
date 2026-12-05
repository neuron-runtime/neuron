package manifest

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCanonicalizePreservesNullablePorts protects the manifest boundary: a
// port's nullable contract must survive loading and canonicalization for the
// compiler to carry it into core.Port.
func TestCanonicalizePreservesNullablePorts(t *testing.T) {
	raw := `{
		"apiVersion": "neuron/v1",
		"kind": "Assembly",
		"metadata": {"name": "nullable", "version": "1.0.0"},
		"params": [
			{"name": "requiredFlag", "type": "boolean", "required": true, "nullable": true},
			{"name": "optionalFlag", "type": "boolean", "required": false, "nullable": false}
		]
	}`
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	m, err := Load(path)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	canonical, err := Canonicalize(m)
	if err != nil {
		t.Fatalf("canonicalize: %v", err)
	}

	want := []Port{
		{Name: "requiredFlag", Type: "boolean", Required: true, Nullable: true},
		{Name: "optionalFlag", Type: "boolean", Required: false, Nullable: false},
	}
	for i, port := range want {
		got := canonical.Params[i]
		if got.Name != port.Name || got.Type != port.Type || got.Required != port.Required || got.Nullable != port.Nullable {
			t.Errorf("param %d = %+v, want %+v", i, got, port)
		}
	}
}
