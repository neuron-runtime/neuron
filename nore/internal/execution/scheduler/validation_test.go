package scheduler

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	core "github.com/neuron-runtime/neuron/shared/types/core"
)

// TestValidateInputCanonicalBooleanType reproduces the runtime half of the
// boolean mismatch: a canonical "boolean" port must accept a native Go bool.
func TestValidateInputCanonicalBooleanType(t *testing.T) {
	err := validateInput(capabilityWithPort(core.Port{
		Name: "flag", Type: core.ValueType("boolean"), Required: true,
	}), map[string]any{"flag": true})
	if err != nil {
		t.Fatalf("validateInput(bool) = %v, want nil", err)
	}
}

// TestValidateInputBooleanTypeMismatchMessage checks that a wrong Go type is
// reported as a type mismatch against the canonical type name, without
// coercing the value.
func TestValidateInputBooleanTypeMismatchMessage(t *testing.T) {
	err := validateInput(capabilityWithPort(core.Port{
		Name: "flag", Type: core.ValueBool, Required: true,
	}), map[string]any{"flag": "true"})
	if err == nil {
		t.Fatal(`validateInput("true") = nil, want type mismatch`)
	}
	if !strings.Contains(err.Error(), "expected boolean but received string") {
		t.Errorf("error = %q, want canonical type name and Go type", err.Error())
	}
}

// TestValidateInputRequiredNullableMatrix protects the required/optional and
// nullable contract at runtime: absence is governed by Required, present null
// by Nullable, and present values by the exact value type.
func TestValidateInputRequiredNullableMatrix(t *testing.T) {
	cases := []struct {
		name     string
		required bool
		nullable bool
		input    map[string]any
		wantErr  string
	}{
		{"required non-nullable omitted", true, false, map[string]any{}, `required param "flag" is missing`},
		{"required non-nullable null", true, false, map[string]any{"flag": nil}, `param "flag" is null`},
		{"required non-nullable bool", true, false, map[string]any{"flag": true}, ""},
		{"required non-nullable string", true, false, map[string]any{"flag": "true"}, "expected boolean but received string"},
		{"required nullable omitted", true, true, map[string]any{}, `required param "flag" is missing`},
		{"required nullable null", true, true, map[string]any{"flag": nil}, ""},
		{"required nullable bool", true, true, map[string]any{"flag": false}, ""},
		{"required nullable number", true, true, map[string]any{"flag": 1}, "expected boolean but received int"},
		{"optional non-nullable omitted", false, false, map[string]any{}, ""},
		{"optional non-nullable null", false, false, map[string]any{"flag": nil}, `param "flag" is null`},
		{"optional non-nullable bool", false, false, map[string]any{"flag": true}, ""},
		{"optional non-nullable string", false, false, map[string]any{"flag": "true"}, "expected boolean but received string"},
		{"optional nullable omitted", false, true, map[string]any{}, ""},
		{"optional nullable null", false, true, map[string]any{"flag": nil}, ""},
		{"optional nullable bool", false, true, map[string]any{"flag": true}, ""},
		{"optional nullable array", false, true, map[string]any{"flag": []any{}}, "expected boolean but received"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capability := capabilityWithPort(core.Port{
				Name: "flag", Type: core.ValueBool, Required: tc.required, Nullable: tc.nullable,
			})
			err := validateInput(capability, tc.input)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateInput = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateInput = nil, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
			if strings.Contains(err.Error(), "rules.") {
				t.Errorf("error = %q, must not mention rule flags", err.Error())
			}
		})
	}
}

// TestValidateInputValueTypeMatrix checks that every canonical value type
// accepts its matching Go representation and rejects a different one without
// coercion. The errors use canonical names and the actual Go type.
func TestValidateInputValueTypeMatrix(t *testing.T) {
	cases := []struct {
		valueType core.ValueType
		valid     any
		invalid   any
	}{
		{core.ValueString, "value", 1},
		{core.ValueNumber, float64(2.5), "2.5"},
		{core.ValueNumber, int(2), true},
		{core.ValueNumber, json.Number("2"), []any{}},
		{core.ValueBool, true, 1},
		{core.ValueObject, map[string]any{"key": "value"}, []any{}},
		{core.ValueArray, []any{1}, map[string]any{}},
	}
	for _, tc := range cases {
		t.Run(string(tc.valueType)+"/valid", func(t *testing.T) {
			err := validateInput(capabilityWithPort(core.Port{
				Name: "value", Type: tc.valueType, Required: true,
			}), map[string]any{"value": tc.valid})
			if err != nil {
				t.Errorf("validateInput(%T) = %v, want nil", tc.valid, err)
			}
		})
		t.Run(string(tc.valueType)+"/mismatch", func(t *testing.T) {
			err := validateInput(capabilityWithPort(core.Port{
				Name: "value", Type: tc.valueType, Required: true,
			}), map[string]any{"value": tc.invalid})
			want := fmt.Sprintf("expected %s but received %T", tc.valueType, tc.invalid)
			if err == nil {
				t.Fatalf("validateInput(%T) = nil, want %q", tc.invalid, want)
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), want)
			}
		})
	}

	t.Run("any accepts a non-null value", func(t *testing.T) {
		err := validateInput(capabilityWithPort(core.Port{
			Name: "value", Type: core.ValueAny, Required: true,
		}), map[string]any{"value": true})
		if err != nil {
			t.Errorf("validateInput(bool) with any type = %v, want nil", err)
		}
	})
}

func capabilityWithPort(port core.Port) core.Capability {
	return core.Capability{
		Metadata: core.Metadata{ID: "check"},
		Params:   []core.Port{port},
	}
}


// TypeScript Assembly ports are authored in camelCase, but Instance.Execute
// canonicalizes incoming params to snake_case before scheduling. Validation
// must apply the same key normalization when looking up declared ports.
func TestValidateInputCamelCasePortUsesCanonicalSnakeCaseKey(t *testing.T) {
	capability := core.Capability{
		Metadata: core.Metadata{ID: "camel-case"},
		Params: []core.Port{
			{Name: "orderId", Type: core.ValueString, Required: true},
			{Name: "totalCents", Type: core.ValueNumber, Required: true},
		},
	}
	input := map[string]any{"order_id": "ord-1", "total_cents": float64(4250)}
	if err := validateInput(capability, input); err != nil {
		t.Fatalf("validateInput(camelCase ports, snake_case input) = %v, want nil", err)
	}
}
