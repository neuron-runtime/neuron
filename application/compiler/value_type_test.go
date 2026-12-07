package compiler

import (
	"errors"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/application/compiler/manifest"
	"github.com/neuron-runtime/neuron/shared/types/core"
)

// TestCompileCanonicalBooleanPortType reproduces the mismatch between the
// authoring spelling "boolean" and core.ValueBool. A boolean port must compile
// into the canonical runtime type so scheduler validation can accept a Go bool.
func TestCompileCanonicalBooleanPortType(t *testing.T) {
	m := testManifest()
	m.Capabilities[0].Params = []manifest.Port{{Name: "flag", Type: "boolean", Required: true}}

	sys, err := New().Compile(m)
	if err != nil {
		t.Fatalf("compile boolean port: %v", err)
	}
	got := sys.Specification.Capabilities[0].Params[0].Type
	if got != core.ValueBool {
		t.Errorf("compiled boolean port type = %q, want core.ValueBool %q", got, core.ValueBool)
	}
	if string(got) != "boolean" {
		t.Errorf("compiled boolean port type = %q, want canonical %q", got, "boolean")
	}
}

// TestCompileRejectsUnknownPortType reproduces the unchecked cast in
// convertPorts: a misspelled or legacy port type must fail the build, not
// compile into a runtime type that can never match a value.
func TestCompileRejectsUnknownPortType(t *testing.T) {
	cases := []struct {
		rawType string
		hint    string
	}{
		{"bool", `boolean ports must use "boolean"`},
		{"Boolean", "accepted value types are"},
		{"integer", "accepted value types are"},
		{"", "accepted value types are"},
	}
	for _, tc := range cases {
		t.Run(tc.rawType, func(t *testing.T) {
			m := testManifest()
			m.Capabilities[0].Params = []manifest.Port{{Name: "flag", Type: tc.rawType, Required: true}}

			_, err := New().Compile(m)
			if err == nil {
				t.Fatalf("compile port type %q succeeded, want rejection", tc.rawType)
			}
			if !errors.Is(err, core.ErrUnknownValueType) {
				t.Errorf("error = %v, want ErrUnknownValueType", err)
			}
			for _, want := range []string{`port "flag"`, tc.rawType, tc.hint} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

func TestCompileAllCanonicalPortTypes(t *testing.T) {
	for _, raw := range []string{"any", "string", "number", "boolean", "object", "array"} {
		t.Run(raw, func(t *testing.T) {
			m := testManifest()
			m.Params = []manifest.Port{{Name: "value", Type: raw, Required: true}}
			sys, err := New().Compile(m)
			if err != nil {
				t.Fatalf("compile canonical port type %q: %v", raw, err)
			}
			if got := sys.Params[0].Type; got != core.ValueType(raw) {
				t.Errorf("compiled type = %q, want %q", got, raw)
			}
		})
	}
}

// TestCompileCarriesNullableThroughAllPortLocations protects the port contract
// from being dropped between the canonical manifest and the runtime model.
func TestCompileCarriesNullableThroughAllPortLocations(t *testing.T) {
	m := testManifest()
	m.Params = []manifest.Port{{Name: "assemblyParam", Type: "boolean", Required: false, Nullable: true}}
	m.Capabilities[0].Params = []manifest.Port{{Name: "capParam", Type: "boolean", Required: true, Nullable: true}}
	m.Capabilities[0].Results = []manifest.Port{{Name: "capResult", Type: "boolean", Required: false, Nullable: true}}
	m.Result = &manifest.AssemblyResult{
		Schema: []manifest.Port{{Name: "resultField", Type: "boolean", Required: true, Nullable: true}},
	}

	sys, err := New().Compile(m)
	if err != nil {
		t.Fatalf("compile nullable ports: %v", err)
	}
	ports := []struct {
		name     string
		port     core.Port
		required bool
	}{
		{"assembly params", sys.Params[0], false},
		{"capability params", sys.Specification.Capabilities[0].Params[0], true},
		{"capability results", sys.Specification.Capabilities[0].Results[0], false},
		{"result schema", sys.Result.Schema[0], true},
	}
	for _, tc := range ports {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.port.Nullable {
				t.Errorf("port %+v: Nullable = false, want true", tc.port)
			}
			if tc.port.Required != tc.required {
				t.Errorf("port %+v: Required = %v, want %v", tc.port, tc.port.Required, tc.required)
			}
			if tc.port.Type != core.ValueBool {
				t.Errorf("port %+v: Type = %q, want %q", tc.port, tc.port.Type, core.ValueBool)
			}
		})
	}
}

func TestCompileKeepsNonNullablePortsNonNullable(t *testing.T) {
	m := testManifest()
	m.Capabilities[0].Params = []manifest.Port{{Name: "flag", Type: "boolean", Required: true}}
	sys, err := New().Compile(m)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if sys.Specification.Capabilities[0].Params[0].Nullable {
		t.Error("Nullable = true for a port that did not declare it")
	}
}
