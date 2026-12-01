package compiler

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/application/compiler/manifest"
	"github.com/neuron-runtime/neuron/shared/types/core"
)

// compileWithPortRules compiles a canonical manifest whose named port location
// carries rules. The compiler only sees manifest.Port, so this exercises the
// same gate for every authoring surface, including hand-written YAML manifests
// persisted as canonical JSON.
func compileWithPortRules(t *testing.T, location string, rules map[string]any) (*core.Assembly, error) {
	t.Helper()

	m := testManifest()
	switch location {
	case "assembly params":
		m.Params = []manifest.Port{{Name: "input", Type: "object", Required: true, Rules: rules}}
	case "assembly result schema":
		m.Result = &manifest.AssemblyResult{
			Schema: []manifest.Port{{Name: "value", Type: "string", Required: true, Rules: rules}},
		}
	case "capability params":
		m.Capabilities[0].Params[0].Rules = rules
	case "capability results":
		m.Capabilities[0].Results[0].Rules = rules
	default:
		t.Fatalf("unknown port location %q", location)
	}
	return New().Compile(m)
}

func supportedPortRules() map[string]any {
	return map[string]any{
		"type":        "object",
		"required":    true,
		"nullable":    true,
		"minLength":   1.0,
		"enum":        []any{"a", "b"},
		"uniqueItems": true,
		"properties": map[string]any{
			"address": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"zip": map[string]any{"type": "string", "pattern": "^[0-9]{5}$"},
				},
			},
		},
		"items": map[string]any{"type": "string", "maxLength": 10.0},
	}
}

func TestCompileSupportedPortRules(t *testing.T) {
	locations := []string{"assembly params", "assembly result schema", "capability params", "capability results"}
	for _, location := range locations {
		t.Run(location, func(t *testing.T) {
			sys, err := compileWithPortRules(t, location, supportedPortRules())
			if err != nil {
				t.Fatalf("compile with supported rules: %v", err)
			}
			if sys == nil {
				t.Fatal("compiled assembly is nil")
			}
		})
	}
}

func TestCompileRejectsUnsupportedPortRules(t *testing.T) {
	cases := []struct {
		location string
		context  string
	}{
		{"assembly params", `port "input"`},
		{"assembly result schema", `port "value"`},
		{"capability params", "capability validate params"},
		{"capability results", "capability validate results"},
	}
	for _, tc := range cases {
		t.Run(tc.location, func(t *testing.T) {
			_, err := compileWithPortRules(t, tc.location, map[string]any{"maxProperties": 2.0})
			if !errors.Is(err, manifest.ErrUnsupportedRule) {
				t.Fatalf("error = %v, want ErrUnsupportedRule", err)
			}
			if !strings.Contains(err.Error(), `unsupported schema rule "maxProperties" at rules`) {
				t.Errorf("error = %q, want unsupported rule name and path", err.Error())
			}
			if !strings.Contains(err.Error(), tc.context) {
				t.Errorf("error = %q, want %q context", err.Error(), tc.context)
			}
		})
	}
}

func TestCompileRejectsNestedUnsupportedPortRules(t *testing.T) {
	rules := map[string]any{
		"type": "array",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address": map[string]any{"$ref": "#/definitions/address"},
			},
		},
	}
	_, err := compileWithPortRules(t, "capability params", rules)
	if !errors.Is(err, manifest.ErrUnsupportedRule) {
		t.Fatalf("error = %v, want ErrUnsupportedRule", err)
	}
	want := `unsupported schema rule "$ref" at rules.items.properties.address`
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestCompileRejectsUnsupportedRulesInPersistedManifest(t *testing.T) {
	// A persisted canonical manifest is what any authoring surface (YAML,
	// TypeScript, or a future one) hands to the compiler. Validation must not
	// depend on which surface produced the file.
	raw := `{
		"apiVersion": "neuron/v1",
		"kind": "Assembly",
		"metadata": {"name": "order-processing", "version": "1.0.0"},
		"params": [{"name": "input", "type": "object", "required": true, "rules": {"format": "email", "minProperties": 1}}]
	}`
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	m, err := manifest.Load(path)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}

	_, err = New().Compile(m)
	if !errors.Is(err, manifest.ErrUnsupportedRule) {
		t.Fatalf("error = %v, want ErrUnsupportedRule", err)
	}
	if !strings.Contains(err.Error(), `unsupported schema rule "minProperties" at rules`) {
		t.Errorf("error = %q, want unsupported rule name and path", err.Error())
	}
}

func TestCompilePreservesPortContractsWithRules(t *testing.T) {
	sys, err := compileWithPortRules(t, "assembly params", supportedPortRules())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	port := sys.Params[0]
	if port.Name != "input" || port.Type != core.ValueType("object") || !port.Required {
		t.Errorf("port = %+v, want input/object/required", port)
	}
}
