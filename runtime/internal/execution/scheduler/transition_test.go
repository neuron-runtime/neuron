package scheduler

import (
	"context"
	"reflect"
	"strings"
	"testing"

	exec "github.com/xiron-runtime/xiron/runtime/internal/execution"
	"github.com/xiron-runtime/xiron/runtime/internal/resolver"
	"github.com/xiron-runtime/xiron/runtime/internal/types"
	core "github.com/xiron-runtime/xiron/shared/types/core"
)

func reference(kind core.ValueRefKind, capability string, path ...string) core.ValueRef {
	return core.ValueRef{Kind: kind, Capability: capability, Path: path}
}

func TestResolveReference(t *testing.T) {
	environment := resolver.Environment{
		Source: map[string]any{
			"id": "validate-order",
			"result": map[string]any{
				"order":     map[string]any{"customer_id": "c-1"},
				"validated": true,
			},
			"params": map[string]any{"order_id": "o-1"},
		},
		Execution: map[string]any{
			"params": map[string]any{"order": map[string]any{"total_cents": 2250}},
		},
	}

	tests := []struct {
		name string
		ref  core.ValueRef
		want any
	}{
		{"capability result whole", reference(core.ValueRefCapabilityResult, "validate-order"), map[string]any{"order": map[string]any{"customer_id": "c-1"}, "validated": true}},
		{"capability result nested", reference(core.ValueRefCapabilityResult, "validate-order", "order", "customer_id"), "c-1"},
		{"capability params", reference(core.ValueRefCapabilityParams, "validate-order", "order_id"), "o-1"},
		{"assembly params nested", reference(core.ValueRefAssemblyParams, "", "order", "total_cents"), 2250},
		{"literal", core.ValueRef{Kind: core.ValueRefLiteral, Value: "fixed"}, "fixed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveReference(environment, tt.ref)
			if err != nil {
				t.Fatalf("resolveReference: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resolveReference = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestResolveReferenceFailures(t *testing.T) {
	environment := resolver.Environment{
		Source: map[string]any{
			"id":     "validate-order",
			"result": map[string]any{"order": "not-an-object"},
		},
		Execution: map[string]any{"params": map[string]any{}},
	}

	tests := []struct {
		name string
		ref  core.ValueRef
	}{
		{"missing field", reference(core.ValueRefCapabilityResult, "validate-order", "absent")},
		{"non-object intermediate", reference(core.ValueRefCapabilityResult, "validate-order", "order", "customer_id")},
		{"identity mismatch", reference(core.ValueRefCapabilityResult, "other-capability", "order")},
		{"variable has no provider", reference(core.ValueRefVariable, "", "project")},
		{"unknown kind", reference(core.ValueRefKind("mystery"), "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := resolveReference(environment, tt.ref); err == nil {
				t.Errorf("resolveReference(%s) = nil error, want rejection", tt.ref)
			}
		})
	}
}

func TestApplyTransitionStructuralMappings(t *testing.T) {
	environment := resolver.Environment{
		Source: map[string]any{
			"id":     "auth",
			"result": map[string]any{"payment": map[string]any{"intent_id": "pi_123"}},
		},
		Execution: map[string]any{"params": map[string]any{"currency": "usd"}},
	}
	transition := types.ExecutionTransition{
		BindingID: "a-b",
		Mappings: []types.CompiledMapping{
			{TargetPath: "intent_id", Source: reference(core.ValueRefCapabilityResult, "auth", "payment", "intent_id")},
			{TargetPath: "currency", Source: reference(core.ValueRefAssemblyParams, "", "currency")},
		},
	}
	input, err := applyTransition(context.Background(), environment, transition)
	if err != nil {
		t.Fatalf("applyTransition: %v", err)
	}
	want := map[string]any{
		"intent_id": "pi_123",
		"currency":  "usd",
	}
	if !reflect.DeepEqual(input, want) {
		t.Errorf("applyTransition = %#v, want %#v", input, want)
	}
}

func TestApplyTransitionLiteral(t *testing.T) {
	transition := types.ExecutionTransition{
		BindingID: "a-b",
		Mappings: []types.CompiledMapping{
			{TargetPath: "status", Source: core.ValueRef{Kind: core.ValueRefLiteral, Value: "authorized"}},
			{TargetPath: "tries", Source: core.ValueRef{Kind: core.ValueRefLiteral, Value: 3}},
		},
	}
	input, err := applyTransition(context.Background(), resolver.Environment{}, transition)
	if err != nil {
		t.Fatalf("applyTransition: %v", err)
	}
	want := map[string]any{"status": "authorized", "tries": 3}
	if !reflect.DeepEqual(input, want) {
		t.Errorf("applyTransition = %#v, want %#v", input, want)
	}
}

func TestApplyTransitionFailureMessageNamesReference(t *testing.T) {
	environment := resolver.Environment{
		Source:    map[string]any{"id": "auth", "result": map[string]any{}},
		Execution: map[string]any{"params": map[string]any{}},
	}
	transition := types.ExecutionTransition{
		BindingID: "a-b",
		Mappings: []types.CompiledMapping{
			{TargetPath: "intent", Source: reference(core.ValueRefCapabilityResult, "auth", "payment")},
		},
	}
	_, err := applyTransition(context.Background(), environment, transition)
	if err == nil {
		t.Fatal("expected a missing-field error")
	}
	if !strings.Contains(err.Error(), "source.result.payment") {
		t.Errorf("error should name the reference, got %q", err.Error())
	}
}

func TestResolveReferenceNestedComposite(t *testing.T) {
	environment := resolver.Environment{
		Source: map[string]any{
			"id": "source",
			"result": map[string]any{
				"id":    "item-1",
				"valid": true,
			},
		},
		Execution: map[string]any{"params": map[string]any{"region": "eu"}},
	}
	ref := core.ValueRef{
		Kind: core.ValueRefObject,
		Fields: map[string]core.ValueRef{
			"items": core.ValueRef{
				Kind: core.ValueRefArray,
				Items: []core.ValueRef{
					{Kind: core.ValueRefCapabilityResult, Capability: "source", Path: []string{"id"}},
					{Kind: core.ValueRefLiteral, Value: "fallback"},
				},
			},
			"metadata": core.ValueRef{
				Kind: core.ValueRefObject,
				Fields: map[string]core.ValueRef{
					"valid":  {Kind: core.ValueRefCapabilityResult, Capability: "source", Path: []string{"valid"}},
					"region": {Kind: core.ValueRefAssemblyParams, Path: []string{"region"}},
				},
			},
		},
	}
	got, err := resolveReference(environment, ref)
	if err != nil {
		t.Fatalf("resolveReference nested composite: %v", err)
	}
	want := map[string]any{
		"items": []any{"item-1", "fallback"},
		"metadata": map[string]any{
			"valid":  true,
			"region": "eu",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resolveReference = %#v, want %#v", got, want)
	}
}

func TestResolveReferenceRejectsMalformedCompositeBeforeTraversal(t *testing.T) {
	cyclic := core.ValueRef{Kind: core.ValueRefArray, Items: make([]core.ValueRef, 1)}
	cyclic.Items[0] = cyclic
	if _, err := resolveReference(resolver.Environment{}, cyclic); err == nil {
		t.Fatal("cyclic mapping reference was traversed")
	}

	badLiteral := core.ValueRef{Kind: core.ValueRefLiteral, Value: "x", Path: []string{"unexpected"}}
	if _, err := resolveReference(resolver.Environment{}, badLiteral); err == nil {
		t.Fatal("malformed literal reference was resolved")
	}
}

// TestBuildTransitionEnvironmentSnakeCasesCamelCaseKeys pins the binding side
// of the casing contract: the scheduler environment is snake_cased before a
// binding reference walks it, so a snake_case path resolves against the
// author's camelCase result and param keys without any lookup normalization in
// transition.go.
func TestBuildTransitionEnvironmentSnakeCasesCamelCaseKeys(t *testing.T) {
	e, err := exec.NewExecution(&types.ExecutionBlueprint{
		Metadata:           core.Metadata{ID: "bp", Name: "bp", Version: "1"},
		Nodes:              map[core.ID]types.ExecutionNode{"up": {Capability: core.Capability{Metadata: core.Metadata{ID: "up", Name: "up"}}}},
		EntryCapabilityIDs: []core.ID{"up"},
	}, "corr", "inst", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{"orderId": "o1"}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := e.MarkCapabilityReady("up", map[string]any{"amountCents": 100}); err != nil {
		t.Fatalf("MarkCapabilityReady: %v", err)
	}
	if err := e.MarkCapabilityRunning("up"); err != nil {
		t.Fatalf("MarkCapabilityRunning: %v", err)
	}
	if err := e.MarkCapabilityCompleted("up", map[string]any{"amountCents": 100, "nestedObj": map[string]any{"userID": "u1"}}); err != nil {
		t.Fatalf("MarkCapabilityCompleted: %v", err)
	}

	node := types.ExecutionNode{Capability: core.Capability{Metadata: core.Metadata{ID: "up", Name: "up"}}}
	// Read the payload production actually stores instead of a hand-built map:
	// recorded capability results are canonicalized, so every number is float64
	// even when the capability wrote an int literal.
	env := buildTransitionEnvironment(e, node, e.Results()["up"])

	source := env.Source["result"].(map[string]any)
	if source["amount_cents"] != float64(100) {
		t.Fatalf("result amount_cents = %#v, want 100", source["amount_cents"])
	}
	nested := source["nested_obj"].(map[string]any)
	if nested["user_id"] != "u1" {
		t.Fatalf("nested user_id = %#v, want u1", nested["user_id"])
	}
	params := env.Source["params"].(map[string]any)
	if params["amount_cents"] != float64(100) {
		t.Fatalf("params amount_cents = %#v, want 100", params["amount_cents"])
	}
	execParams := env.Execution["params"].(map[string]any)
	if execParams["order_id"] != "o1" {
		t.Fatalf("execution params order_id = %#v, want o1", execParams["order_id"])
	}
	// Pin that the scheduler-side environment is already normalized, so a
	// snake_case binding reference resolves without changing transition code.
	got, err := resolveReference(env, core.ValueRef{Kind: core.ValueRefCapabilityResult, Capability: "up", Path: []string{"amount_cents"}})
	if err != nil {
		t.Fatalf("resolveReference: %v", err)
	}
	if got != float64(100) {
		t.Fatalf("resolved = %#v, want 100", got)
	}
	// Normalization happens on the environment copy, not on stored results.
	if _, ok := e.Results()["up"]["amountCents"]; !ok {
		t.Fatalf("production result keys were rewritten: %#v", e.Results()["up"])
	}
}
