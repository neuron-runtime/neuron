package core

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func TestParseMappingSource(t *testing.T) {
	tests := []struct {
		name       string
		from       string
		expression string
		want       ValueRef
	}{
		{
			name:       "capability result",
			from:       "validate-order",
			expression: "source.result.order",
			want:       ValueRef{Kind: ValueRefCapabilityResult, Capability: "validate-order", Path: []string{"order"}},
		},
		{
			name:       "capability result nested",
			from:       "validate-order",
			expression: "source.result.order.customer.id",
			want:       ValueRef{Kind: ValueRefCapabilityResult, Capability: "validate-order", Path: []string{"order", "customer", "id"}},
		},
		{
			name:       "capability result whole",
			from:       "capture-payment",
			expression: "source.result",
			want:       ValueRef{Kind: ValueRefCapabilityResult, Capability: "capture-payment"},
		},
		{
			name:       "capability result casing normalized to snake",
			from:       "parse-order",
			expression: "source.result.shippingAddress",
			want:       ValueRef{Kind: ValueRefCapabilityResult, Capability: "parse-order", Path: []string{"shipping_address"}},
		},
		{
			name:       "capability params",
			from:       "authorize-payment",
			expression: "source.params.amountCents",
			want:       ValueRef{Kind: ValueRefCapabilityParams, Capability: "authorize-payment", Path: []string{"amount_cents"}},
		},
		{
			name:       "assembly params",
			from:       "create-shipment",
			expression: "execution.params.order.shipping_address",
			want:       ValueRef{Kind: ValueRefAssemblyParams, Path: []string{"order", "shipping_address"}},
		},
		{
			name:       "assembly params casing normalized",
			from:       "create-shipment",
			expression: "execution.params.order.shippingAddress",
			want:       ValueRef{Kind: ValueRefAssemblyParams, Path: []string{"order", "shipping_address"}},
		},
		{
			name:       "number literal",
			from:       "x",
			expression: "1000",
			want:       ValueRef{Kind: ValueRefLiteral, Value: float64(1000)},
		},
		{
			name:       "negative number literal",
			from:       "x",
			expression: "-3.5",
			want:       ValueRef{Kind: ValueRefLiteral, Value: float64(-3.5)},
		},
		{
			name:       "string literal single quoted",
			from:       "x",
			expression: "'active'",
			want:       ValueRef{Kind: ValueRefLiteral, Value: "active"},
		},
		{
			name:       "string literal double quoted",
			from:       "x",
			expression: `"active"`,
			want:       ValueRef{Kind: ValueRefLiteral, Value: "active"},
		},
		{
			name:       "boolean literal",
			from:       "x",
			expression: "true",
			want:       ValueRef{Kind: ValueRefLiteral, Value: true},
		},
		{
			name:       "null literal",
			from:       "x",
			expression: "null",
			want:       ValueRef{Kind: ValueRefLiteral, Value: nil},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseMappingSource(tt.from, tt.expression)
			if err != nil {
				t.Fatalf("ParseMappingSource(%q, %q): %v", tt.from, tt.expression, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseMappingSource(%q, %q) = %+v, want %+v", tt.from, tt.expression, got, tt.want)
			}
			if err := got.Validate(); err != nil {
				t.Errorf("ref failed validation: %v", err)
			}
		})
	}
}

func TestParseMappingSourceRejects(t *testing.T) {
	tests := []struct {
		name       string
		from       string
		expression string
	}{
		{"empty expression", "x", ""},
		{"whitespace only", "x", "   "},
		{"operator expression", "x", "source.result.amount_cents >= 1000"},
		{"computed expression", "x", "source.result.a + source.result.b"},
		{"bare identifier", "x", "order"},
		{"unknown root", "x", "system.params.order"},
		{"empty path segment", "x", "source.result.order..id"},
		{"trailing dot", "x", "source.result.order."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseMappingSource(tt.from, tt.expression); err == nil {
				t.Errorf("ParseMappingSource(%q) = nil error, want rejection", tt.expression)
			}
		})
	}
}

func TestParseMappingSourceRequiresIdentity(t *testing.T) {
	if _, err := ParseMappingSource("", "source.result.order"); err == nil {
		t.Error("source.* reference without a from capability must be rejected")
	}
}

func TestValueRefValidate(t *testing.T) {
	tests := []struct {
		name    string
		ref     ValueRef
		wantErr bool
	}{
		{"valid capability result", ValueRef{Kind: ValueRefCapabilityResult, Capability: "a", Path: []string{"b"}}, false},
		{"capability result missing identity", ValueRef{Kind: ValueRefCapabilityResult, Path: []string{"b"}}, true},
		{"assembly params with identity", ValueRef{Kind: ValueRefAssemblyParams, Capability: "a"}, true},
		{"unknown kind", ValueRef{Kind: "mystery"}, true},
		{"empty path segment", ValueRef{Kind: ValueRefAssemblyParams, Path: []string{"", "b"}}, true},
		{"operator in path", ValueRef{Kind: ValueRefAssemblyParams, Path: []string{"a >= b"}}, true},
		{"null literal", ValueRef{Kind: ValueRefLiteral, Value: nil}, false},
		{"non-null literal", ValueRef{Kind: ValueRefLiteral, Value: "x"}, false},
		{"variable with identity", ValueRef{Kind: ValueRefVariable, Capability: "a"}, true},
		{"valid variable", ValueRef{Kind: ValueRefVariable, Path: []string{"project"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.ref.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValueRefRoundTripJSON(t *testing.T) {
	ref := ValueRef{
		Kind:       ValueRefCapabilityResult,
		Capability: "validate-order",
		Path:       []string{"order", "customer_id"},
	}
	data, err := json.Marshal(ref)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var restored ValueRef
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(restored, ref) {
		t.Errorf("round trip = %+v, want %+v", restored, ref)
	}
}

func TestMappingRuleLoadsLegacyString(t *testing.T) {
	legacy := `{"TargetPath":"order","Expression":"source.result.order"}`
	var rule MappingRule
	if err := json.Unmarshal([]byte(legacy), &rule); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	ref, err := rule.SourceRef("validate-order")
	if err != nil {
		t.Fatalf("SourceRef: %v", err)
	}
	want := ValueRef{Kind: ValueRefCapabilityResult, Capability: "validate-order", Path: []string{"order"}}
	if !reflect.DeepEqual(ref, want) {
		t.Errorf("SourceRef = %+v, want %+v", ref, want)
	}
}

func TestMappingRuleLoadsStructured(t *testing.T) {
	structured := `{"targetPath":"order","source":{"kind":"assemblyParams","path":["order"]}}`
	var rule MappingRule
	if err := json.Unmarshal([]byte(structured), &rule); err != nil {
		t.Fatalf("unmarshal structured: %v", err)
	}
	ref, err := rule.SourceRef("validate-order")
	if err != nil {
		t.Fatalf("SourceRef: %v", err)
	}
	want := ValueRef{Kind: ValueRefAssemblyParams, Path: []string{"order"}}
	if !reflect.DeepEqual(ref, want) {
		t.Errorf("SourceRef = %+v, want %+v", ref, want)
	}
}

func TestMappingRuleMarshalDropsLegacyExpression(t *testing.T) {
	legacy := `{"TargetPath":"order","Expression":"source.result.order"}`
	var rule MappingRule
	if err := json.Unmarshal([]byte(legacy), &rule); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	data, err := json.Marshal(rule)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if contains := stringContains(string(data), "Expression") || stringContains(string(data), "expression"); contains {
		t.Errorf("marshal still serializes the legacy expression: %s", data)
	}
}

func stringContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestValueRefCompositeValidationAndBounds(t *testing.T) {
	validArray := ValueRef{Kind: ValueRefArray, Items: []ValueRef{{Kind: ValueRefLiteral, Value: "a"}}}
	if err := validArray.Validate(); err != nil {
		t.Fatalf("valid array: %v", err)
	}
	validObject := ValueRef{Kind: ValueRefObject, Fields: map[string]ValueRef{"k": {Kind: ValueRefLiteral, Value: 1}}}
	if err := validObject.Validate(); err != nil {
		t.Fatalf("valid object: %v", err)
	}

	// depth: root + 63 nested = 64 accepted
	deep := ValueRef{Kind: ValueRefLiteral, Value: "leaf"}
	for i := 0; i < 63; i++ {
		deep = ValueRef{Kind: ValueRefArray, Items: []ValueRef{deep}}
	}
	if err := deep.Validate(); err != nil {
		t.Fatalf("depth 64 should be accepted: %v", err)
	}
	tooDeep := ValueRef{Kind: ValueRefArray, Items: []ValueRef{deep}}
	if err := tooDeep.Validate(); err == nil {
		t.Fatal("depth 65 should be rejected")
	}

	// node count: 4096 accepted, 4097 rejected
	items := make([]ValueRef, 0, 4095)
	for i := 0; i < 4095; i++ {
		items = append(items, ValueRef{Kind: ValueRefLiteral, Value: i})
	}
	atLimit := ValueRef{Kind: ValueRefArray, Items: items} // 1 + 4095 = 4096
	if err := atLimit.Validate(); err != nil {
		t.Fatalf("4096 nodes should be accepted: %v", err)
	}
	over := ValueRef{Kind: ValueRefArray, Items: append(items, ValueRef{Kind: ValueRefLiteral, Value: "x"})}
	if err := over.Validate(); err == nil {
		t.Fatal("4097 nodes should be rejected")
	}

	// cycle
	cyclic := ValueRef{Kind: ValueRefArray, Items: make([]ValueRef, 2)}
	cyclic.Items[0] = ValueRef{Kind: ValueRefLiteral, Value: "ok"}
	cyclic.Items[1] = cyclic
	if err := cyclic.Validate(); err == nil {
		t.Fatal("cycle should be rejected")
	}

	// object key empty
	badObj := ValueRef{Kind: ValueRefObject, Fields: map[string]ValueRef{"": {Kind: ValueRefLiteral, Value: 1}}}
	if err := badObj.Validate(); err == nil {
		t.Fatal("empty object key should be rejected")
	}
}

func TestValueRefCompositeStringDeterministic(t *testing.T) {
	ref := ValueRef{Kind: ValueRefObject, Fields: map[string]ValueRef{
		"b": {Kind: ValueRefLiteral, Value: "two"},
		"a": {Kind: ValueRefCapabilityResult, Capability: "cap", Path: []string{"value"}},
	}}
	got1 := ref.String()
	got2 := ref.String()
	want := "{a: source.result.value, b: 'two'}"
	if got1 != want || got2 != want {
		t.Fatalf("deterministic string mismatch: got1=%q got2=%q want=%q", got1, got2, want)
	}
}

func TestValueRefReferencedCapabilitiesComposite(t *testing.T) {
	ref := ValueRef{Kind: ValueRefArray, Items: []ValueRef{
		{Kind: ValueRefCapabilityResult, Capability: "b", Path: []string{"x"}},
		{Kind: ValueRefObject, Fields: map[string]ValueRef{
			"n": {Kind: ValueRefCapabilityParams, Capability: "a", Path: []string{"p"}},
			"m": {Kind: ValueRefCapabilityResult, Capability: "b", Path: []string{"y"}},
		}},
	}}
	got := ref.ReferencedCapabilities()
	want := []string{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReferencedCapabilities=%v want %v", got, want)
	}
}

func TestValueRefToParamCompositeResolutionMatrix(t *testing.T) {
	results := map[string]any{"cap": map[string]any{"present": "v", "nullable": nil}}
	params := map[string]any{"p": "pv"}
	ref := ValueRef{Kind: ValueRefObject, Fields: map[string]ValueRef{
		"arr": {Kind: ValueRefArray, Items: []ValueRef{
			{Kind: ValueRefCapabilityResult, Capability: "cap", Path: []string{"present"}},
			{Kind: ValueRefAssemblyParams, Path: []string{"p"}},
			{Kind: ValueRefLiteral, Value: nil},
		}},
		"nested": {Kind: ValueRefObject, Fields: map[string]ValueRef{
			"x": {Kind: ValueRefCapabilityResult, Capability: "cap", Path: []string{"nullable"}},
		}},
	}}
	got, err := ValueRefToParam(ref, results, params)
	if err != nil {
		t.Fatalf("ValueRefToParam: %v", err)
	}
	want := map[string]any{
		"arr":    []any{"v", "pv", nil},
		"nested": map[string]any{"x": nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}

	_, err = ValueRefToParam(ValueRef{Kind: ValueRefCapabilityResult, Capability: "missing", Path: []string{"x"}}, results, params)
	if err != ErrNotTerminal {
		t.Fatalf("missing capability result should return ErrNotTerminal, got %v", err)
	}

	_, err = ValueRefToParam(ValueRef{Kind: ValueRefCapabilityResult, Capability: "cap", Path: []string{"nope"}}, results, params)
	if err == nil || err == ErrNotTerminal {
		t.Fatalf("missing field should be concrete error, got %v", err)
	}
}

func TestValueRefValidateRejectsMalformedPayloadCombinations(t *testing.T) {
	cases := []struct {
		name string
		ref  ValueRef
	}{
		{
			name: "capability result with literal value",
			ref:  ValueRef{Kind: ValueRefCapabilityResult, Capability: "cap", Value: "unexpected"},
		},
		{
			name: "assembly params with literal value",
			ref:  ValueRef{Kind: ValueRefAssemblyParams, Value: "unexpected"},
		},
		{
			name: "literal with path",
			ref:  ValueRef{Kind: ValueRefLiteral, Value: "value", Path: []string{"field"}},
		},
		{
			name: "literal object",
			ref:  ValueRef{Kind: ValueRefLiteral, Value: map[string]any{"key": "value"}},
		},
		{
			name: "literal non-finite float",
			ref:  ValueRef{Kind: ValueRefLiteral, Value: math.Inf(1)},
		},
		{
			name: "literal arbitrary struct",
			ref:  ValueRef{Kind: ValueRefLiteral, Value: struct{ Secret string }{Secret: "value"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.ref.Validate(); err == nil {
				t.Fatal("malformed reference was accepted")
			}
		})
	}
}

func TestValueRefCloneBoundsMalformedTrees(t *testing.T) {
	deep := ValueRef{Kind: ValueRefLiteral, Value: "leaf"}
	for i := 0; i < maxValueRefDepth*4; i++ {
		deep = ValueRef{Kind: ValueRefArray, Items: []ValueRef{deep}}
	}
	clone := deep.Clone()
	if clone == nil {
		t.Fatal("Clone returned nil")
	}
	if err := clone.Validate(); err == nil {
		t.Fatal("over-depth clone unexpectedly validated")
	}

	wide := ValueRef{
		Kind:  ValueRefArray,
		Items: make([]ValueRef, maxValueRefNodes*4),
	}
	for i := range wide.Items {
		wide.Items[i] = ValueRef{Kind: ValueRefLiteral, Value: i}
	}
	wideClone := wide.Clone()
	if err := wideClone.Validate(); err == nil {
		t.Fatal("over-wide clone unexpectedly validated")
	}
}

func TestValueRefToParamRejectsCyclesBeforeResolution(t *testing.T) {
	cyclic := ValueRef{Kind: ValueRefArray, Items: make([]ValueRef, 1)}
	cyclic.Items[0] = cyclic
	if _, err := ValueRefToParam(cyclic, nil, nil); err == nil {
		t.Fatal("cyclic reference was resolved")
	}
}

func TestValueRefCloneBoundsOversizedPath(t *testing.T) {
	ref := ValueRef{
		Kind:       ValueRefCapabilityResult,
		Capability: "cap",
		Path:       make([]string, maxValueRefDepth*1024),
	}
	clone := ref.Clone()
	if clone == nil {
		t.Fatal("Clone returned nil")
	}
	if len(clone.Path) != len(ref.Path) {
		t.Fatalf("clone path length = %d, want %d", len(clone.Path), len(ref.Path))
	}
	if err := clone.Validate(); err == nil {
		t.Fatal("oversized path clone unexpectedly validated")
	}
}

func TestValueRefStringHandlesCycles(t *testing.T) {
	cyclic := ValueRef{Kind: ValueRefArray, Items: make([]ValueRef, 1)}
	cyclic.Items[0] = cyclic
	if got := cyclic.String(); got != "[<cycle>]" {
		t.Fatalf("cyclic reference string = %q, want [<cycle>]", got)
	}
}
