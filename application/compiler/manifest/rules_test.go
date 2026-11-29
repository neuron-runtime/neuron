package manifest

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePortRulesSupportedSubset(t *testing.T) {
	rules := map[string]any{
		"type":             "object",
		"required":         true,
		"nullable":         true,
		"minLength":        1.0,
		"maxLength":        10.0,
		"pattern":          "^[a-z]+$",
		"format":           "email",
		"minimum":          0.0,
		"maximum":          100.0,
		"exclusiveMinimum": 0.0,
		"exclusiveMaximum": 100.0,
		"multipleOf":       1.0,
		"minItems":         1.0,
		"maxItems":         3.0,
		"uniqueItems":      true,
		"enum":             []any{"a", "b"},
		"properties": map[string]any{
			"address": map[string]any{
				"type":     "object",
				"nullable": true,
				"properties": map[string]any{
					"zip": map[string]any{"type": "string", "pattern": "^[0-9]{5}$"},
				},
			},
		},
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tags": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string", "enum": []any{"x", "y"}},
				},
			},
		},
	}

	if err := ValidatePortRules(Port{Name: "order", Rules: rules}); err != nil {
		t.Fatalf("supported rules rejected: %v", err)
	}
}

func TestValidatePortRulesNoRules(t *testing.T) {
	if err := ValidatePortRules(Port{Name: "plain", Type: "string"}); err != nil {
		t.Fatalf("port without rules rejected: %v", err)
	}
	if err := ValidatePortRules(Port{Name: "empty", Rules: map[string]any{}}); err != nil {
		t.Fatalf("port with empty rules rejected: %v", err)
	}
}

func TestValidatePortRulesRejectsUnsupported(t *testing.T) {
	cases := []struct {
		name     string
		rules    map[string]any
		wantText string
	}{
		{
			name:     "top level",
			rules:    map[string]any{"$ref": "#/definitions/order"},
			wantText: `unsupported schema rule "$ref" at rules`,
		},
		{
			name: "nested property",
			rules: map[string]any{"properties": map[string]any{
				"address": map[string]any{"maxProperties": 2.0},
			}},
			wantText: `unsupported schema rule "maxProperties" at rules.properties.address`,
		},
		{
			name:     "array item",
			rules:    map[string]any{"items": map[string]any{"contains": map[string]any{"type": "string"}}},
			wantText: `unsupported schema rule "contains" at rules.items`,
		},
		{
			name: "deeply nested array item property",
			rules: map[string]any{"items": map[string]any{"properties": map[string]any{
				"lines": map[string]any{"items": map[string]any{"const": "x"}},
			}}},
			wantText: `unsupported schema rule "const" at rules.items.properties.lines.items`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePortRules(Port{Name: "order", Rules: tc.rules})
			if !errors.Is(err, ErrUnsupportedRule) {
				t.Fatalf("error = %v, want ErrUnsupportedRule", err)
			}
			if err.Error() != tc.wantText {
				t.Errorf("error = %q, want %q", err.Error(), tc.wantText)
			}
		})
	}
}

func TestValidatePortRulesRejectsMalformedValues(t *testing.T) {
	cases := []struct {
		name  string
		rules map[string]any
	}{
		{"pattern", map[string]any{"pattern": 7.0}},
		{"required", map[string]any{"required": "true"}},
		{"minimum", map[string]any{"minimum": "0"}},
		{"enum", map[string]any{"enum": "a,b"}},
		{"properties", map[string]any{"properties": []any{"address"}}},
		{"property rule", map[string]any{"properties": map[string]any{"address": "string"}}},
		{"items", map[string]any{"items": []any{map[string]any{"type": "string"}}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePortRules(Port{Name: "order", Rules: tc.rules})
			if err == nil {
				t.Fatal("malformed rule value accepted")
			}
			if errors.Is(err, ErrUnsupportedRule) {
				t.Errorf("malformed value reported as unsupported rule: %v", err)
			}
		})
	}
}

func TestValidatePortRulesStableErrorMessage(t *testing.T) {
	rules := map[string]any{"zUnsupported": true, "aUnsupported": true}
	want := `unsupported schema rule "aUnsupported" at rules`
	for i := 0; i < 20; i++ {
		err := ValidatePortRules(Port{Name: "order", Rules: rules})
		if err == nil || err.Error() != want {
			t.Fatalf("iteration %d: error = %v, want %q", i, err, want)
		}
	}
}

func TestValidatePortRulesBoundsCyclicRules(t *testing.T) {
	rules := map[string]any{"type": "object"}
	rules["items"] = rules

	err := ValidatePortRules(Port{Name: "order", Rules: rules})
	if err == nil {
		t.Fatal("cyclic rule map accepted")
	}
	if !strings.Contains(err.Error(), "maximum nesting depth") {
		t.Errorf("error = %v, want depth bound failure", err)
	}
}
