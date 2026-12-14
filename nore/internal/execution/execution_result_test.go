package execution

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/neuron-runtime/neuron/nore/internal/types"
	shared "github.com/neuron-runtime/neuron/shared/types/core"
)

// resultContractBlueprint builds a blueprint whose Assembly result contract
// exercises every resolvable source kind: a capability result, the assembly's
// initial params, a capability's own params, and a literal.
func resultContractBlueprint() *types.ExecutionBlueprint {
	return &types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "result-contract", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"say": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "say"}}},
		},
		EntryCapabilityIDs: []shared.ID{"say"},
		Result: &types.ExecutionResult{
			Schema: []shared.Port{
				{Name: "name", Type: "string"},
				{Name: "order_id", Type: "string"},
				{Name: "status", Type: "string"},
				{Name: "typed", Type: "string"},
			},
			Fields: []types.ExecutionResultField{
				{Name: "name", Source: &shared.ValueRef{
					Kind:       shared.ValueRefCapabilityResult,
					Capability: "say",
					Path:       []string{"name"},
				}},
				{Name: "order_id", Source: &shared.ValueRef{
					Kind: shared.ValueRefAssemblyParams,
					Path: []string{"order", "id"},
				}},
				{Name: "status", Source: &shared.ValueRef{
					Kind:  shared.ValueRefLiteral,
					Value: "confirmed",
				}},
				{Name: "typed", Source: &shared.ValueRef{
					Kind:       shared.ValueRefCapabilityParams,
					Capability: "say",
					Path:       []string{"name"},
				}},
			},
		},
	}
}

// startedResultExecution drives an execution through the lifecycle far enough
// for every result source kind to be resolvable: initial params are set by
// Start and the capability result is set by MarkCapabilityCompleted.
func startedResultExecution(t *testing.T) *Execution {
	t.Helper()
	e, err := NewExecution(resultContractBlueprint(), "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{
		"order": map[string]any{"id": "ord_1001"},
	}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := e.MarkCapabilityReady("say", map[string]any{"name": "World"}); err != nil {
		t.Fatalf("MarkCapabilityReady: %v", err)
	}
	if err := e.MarkCapabilityRunning("say"); err != nil {
		t.Fatalf("MarkCapabilityRunning: %v", err)
	}
	if err := e.MarkCapabilityCompleted("say", map[string]any{"name": "World"}); err != nil {
		t.Fatalf("MarkCapabilityCompleted: %v", err)
	}
	return e
}

func TestResolveAssemblyResultAssemblesEverySourceKind(t *testing.T) {
	e := startedResultExecution(t)

	got, err := e.ResolveAssemblyResult()
	if err != nil {
		t.Fatalf("ResolveAssemblyResult: %v", err)
	}

	want := map[string]any{
		"name":     "World",
		"order_id": "ord_1001",
		"status":   "confirmed",
		"typed":    "World",
	}
	if len(got) != len(want) {
		t.Fatalf("ResolveAssemblyResult = %+v, want %+v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("result[%q] = %#v, want %#v", k, got[k], v)
		}
	}
}

func TestResolveAssemblyResultWithoutAContractIsNil(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "no-result", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"say": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "say"}}},
		},
		EntryCapabilityIDs: []shared.ID{"say"},
	}, "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}

	got, err := e.ResolveAssemblyResult()
	if err != nil {
		t.Fatalf("ResolveAssemblyResult: %v", err)
	}
	if got != nil {
		t.Fatalf("ResolveAssemblyResult = %+v, want nil when no result contract is declared", got)
	}
}

func TestResolveAssemblyResultReportsAnUnresolvableCapabilityResult(t *testing.T) {
	e, err := NewExecution(resultContractBlueprint(), "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{
		"order": map[string]any{"id": "ord_1001"},
	}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The capability never completed, so its result is absent.
	if _, err := e.ResolveAssemblyResult(); err == nil {
		t.Fatal("a result field reading an absent capability result must fail")
	}
}

func TestResolveAssemblyResultCompositeNestedRefs(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "composite", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"a": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "a"}}},
			"b": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "b"}}},
		},
		EntryCapabilityIDs: []shared.ID{"a", "b"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name: "out",
			Source: &shared.ValueRef{Kind: shared.ValueRefObject, Fields: map[string]shared.ValueRef{
				"list": {Kind: shared.ValueRefArray, Items: []shared.ValueRef{
					{Kind: shared.ValueRefCapabilityResult, Capability: "a", Path: []string{"v"}},
					{Kind: shared.ValueRefLiteral, Value: nil},
					{Kind: shared.ValueRefObject, Fields: map[string]shared.ValueRef{
						"from_b": {Kind: shared.ValueRefCapabilityResult, Capability: "b", Path: []string{"n"}},
						"p":      {Kind: shared.ValueRefAssemblyParams, Path: []string{"p"}},
					}},
				}},
			}},
		}}},
	}, "corr", "inst", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{"p": "param"}, 2); err != nil {
		t.Fatalf("Start: %v", err)
	}
	for _, id := range []shared.ID{"a", "b"} {
		if err := e.MarkCapabilityReady(id, nil); err != nil {
			t.Fatalf("ready %s: %v", id, err)
		}
		if err := e.MarkCapabilityRunning(id); err != nil {
			t.Fatalf("running %s: %v", id, err)
		}
	}
	if err := e.MarkCapabilityCompleted("a", map[string]any{"v": "A"}); err != nil {
		t.Fatalf("complete a: %v", err)
	}
	if err := e.MarkCapabilityCompleted("b", map[string]any{"n": 2}); err != nil {
		t.Fatalf("complete b: %v", err)
	}

	got, err := e.ResolveAssemblyResult()
	if err != nil {
		t.Fatalf("ResolveAssemblyResult: %v", err)
	}
	// Capability payloads are canonicalized on the way into the execution, so
	// every JSON number is float64 even when the author wrote an int literal.
	want := map[string]any{"out": map[string]any{"list": []any{"A", nil, map[string]any{"from_b": float64(2), "p": "param"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}

func TestResolveAssemblyResultErrNotTerminalOnlyForMissingCapabilityResult(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "nonterminal", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"a": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "a"}}},
		},
		EntryCapabilityIDs: []shared.ID{"a"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name: "v", Source: &shared.ValueRef{Kind: shared.ValueRefArray, Items: []shared.ValueRef{{Kind: shared.ValueRefCapabilityResult, Capability: "a", Path: []string{"x"}}}},
		}}},
	}, "corr", "inst", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(nil, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	_, err = e.ResolveAssemblyResult()
	if !errors.Is(err, shared.ErrNotTerminal) {
		t.Fatalf("expected ErrNotTerminal, got %v", err)
	}
}

func TestResolveAssemblyResultRejectsMalformedCompositeReference(t *testing.T) {
	cyclic := shared.ValueRef{Kind: shared.ValueRefArray, Items: make([]shared.ValueRef, 1)}
	cyclic.Items[0] = cyclic
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "cyclic-result", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"a": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "a"}}},
		},
		EntryCapabilityIDs: []shared.ID{"a"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name: "value", Source: &cyclic,
		}}},
	}, "corr", "inst", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(nil, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := e.ResolveAssemblyResult(); err == nil {
		t.Fatal("cyclic assembly result source was resolved")
	}
}

func TestPathValue_ExactKeyMatch(t *testing.T) {
	got, err := pathValue(map[string]any{"amountCents": 100}, []string{"amountCents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amountCents"}})
	if err != nil {
		t.Fatalf("pathValue: %v", err)
	}
	if got != 100 {
		t.Fatalf("got %#v want 100", got)
	}
}

func TestPathValue_CamelCaseKeySnakeCasePath(t *testing.T) {
	got, err := pathValue(map[string]any{"amountCents": 100}, []string{"amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amount_cents"}})
	if err != nil {
		t.Fatalf("pathValue: %v", err)
	}
	if got != 100 {
		t.Fatalf("got %#v want 100", got)
	}
}

func TestPathValue_SnakeCaseKeySnakeCasePath(t *testing.T) {
	got, err := pathValue(map[string]any{"amount_cents": 100}, []string{"amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amount_cents"}})
	if err != nil {
		t.Fatalf("pathValue: %v", err)
	}
	if got != 100 {
		t.Fatalf("got %#v want 100", got)
	}
}

func TestPathValue_KeyNotFound(t *testing.T) {
	_, err := pathValue(map[string]any{"otherKey": 100}, []string{"amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amount_cents"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != `capabilityResult reference path "amount_cents": key "amount_cents" not found` {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPathValue_DeepNestedSnakeCaseMatch(t *testing.T) {
	got, err := pathValue(map[string]any{"outer": map[string]any{"amountCents": 100}}, []string{"outer", "amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"outer", "amount_cents"}})
	if err != nil {
		t.Fatalf("pathValue: %v", err)
	}
	if got != 100 {
		t.Fatalf("got %#v want 100", got)
	}
}

func TestPathValue_PreservesUserKeys(t *testing.T) {
	payload := map[string]any{"userID": "u1", "amountCents": 100}
	got, err := pathValue(payload, []string{"amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amount_cents"}})
	if err != nil {
		t.Fatalf("pathValue: %v", err)
	}
	if got != 100 {
		t.Fatalf("got %#v want 100", got)
	}
	if _, ok := payload["userID"]; !ok {
		t.Fatalf("payload key userID was rewritten: %#v", payload)
	}
	if _, ok := payload["amountCents"]; !ok {
		t.Fatalf("payload key amountCents was rewritten: %#v", payload)
	}
	if len(payload) != 2 {
		t.Fatalf("payload mutated: %#v", payload)
	}
}

func TestPathValue_AcronymAndDigitKeys(t *testing.T) {
	// Expectations verified against shared/types/core/case.go:
	// HTTPStatus -> http_status, v2Endpoint -> v2_endpoint, order2ID -> order2_id.
	payload := map[string]any{"HTTPStatus": 200, "v2Endpoint": "x", "order2ID": "o"}
	cases := []struct {
		path string
		want any
	}{
		{path: "http_status", want: 200},
		{path: "v2_endpoint", want: "x"},
		{path: "order2_id", want: "o"},
	}
	for _, tc := range cases {
		got, err := pathValue(payload, []string{tc.path}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{tc.path}})
		if err != nil {
			t.Fatalf("path %s: %v", tc.path, err)
		}
		if got != tc.want {
			t.Fatalf("path %s: got %#v want %#v", tc.path, got, tc.want)
		}
	}
}

func TestPathValue_NonObjectIntermediate(t *testing.T) {
	_, err := pathValue(map[string]any{"outer": "scalar"}, []string{"outer", "inner"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"outer", "inner"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != `capabilityResult reference path "outer.inner": expected object at "inner", got string` {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPathValue_AmbiguousSnakeCaseKeys(t *testing.T) {
	// Exact key wins even when a normalized collision exists.
	exactPayload := map[string]any{"amountCents": 1, "amount_cents": 2}
	for i := 0; i < 2; i++ {
		got, err := pathValue(exactPayload, []string{"amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amount_cents"}})
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		if got != 2 {
			t.Fatalf("iteration %d: got %#v want 2 (exact key must win)", i, got)
		}
	}

	// No exact match and multiple normalized matches: deterministic ambiguity error.
	ambiguous := map[string]any{"amountCents": 1, "AmountCents": 2}
	var first string
	for i := 0; i < 2; i++ {
		_, err := pathValue(ambiguous, []string{"amount_cents"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"amount_cents"}})
		if err == nil {
			t.Fatalf("iteration %d: expected ambiguity error", i)
		}
		msg := err.Error()
		if !strings.Contains(msg, "ambiguous") || !strings.Contains(msg, "AmountCents") || !strings.Contains(msg, "amountCents") {
			t.Fatalf("iteration %d: error missing ambiguous key names: %v", i, err)
		}
		if i == 0 {
			first = msg
		} else if msg != first {
			t.Fatalf("ambiguity error not deterministic:\nfirst: %s\nsecond: %s", first, msg)
		}
	}
}

func TestPathValue_ArrayOfObjects(t *testing.T) {
	payload := map[string]any{"items": []any{map[string]any{"priceCents": 1}}}
	got, err := pathValue(payload, []string{"items"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"items"}})
	if err != nil {
		t.Fatalf("pathValue: %v", err)
	}
	want := []any{map[string]any{"priceCents": 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
	// Arrays are not traversed by path segments; pin that no indexing support is invented.
	_, err = pathValue(payload, []string{"items", "0"}, shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Path: []string{"items", "0"}})
	if err == nil {
		t.Fatal("expected error when traversing into array by segment")
	}
}

func TestResolveAssemblyResultResolvesCamelCaseCapabilityResultKeys(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "camel-result", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"say": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "say"}}},
		},
		EntryCapabilityIDs: []shared.ID{"say"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name:   "amount_cents",
			Source: &shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Capability: "say", Path: []string{"amount_cents"}},
		}}},
	}, "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := e.MarkCapabilityReady("say", map[string]any{}); err != nil {
		t.Fatalf("MarkCapabilityReady: %v", err)
	}
	if err := e.MarkCapabilityRunning("say"); err != nil {
		t.Fatalf("MarkCapabilityRunning: %v", err)
	}
	if err := e.MarkCapabilityCompleted("say", map[string]any{"amountCents": 100}); err != nil {
		t.Fatalf("MarkCapabilityCompleted: %v", err)
	}
	got, err := e.ResolveAssemblyResult()
	if err != nil {
		t.Fatalf("ResolveAssemblyResult: %v", err)
	}
	if got["amount_cents"] != float64(100) {
		t.Fatalf("result amount_cents = %#v, want 100", got["amount_cents"])
	}
}

func TestResolveAssemblyResultKeepsDeclaredFieldNames(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "field-name", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"say": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "say"}}},
		},
		EntryCapabilityIDs: []shared.ID{"say"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name:   "amountCents",
			Source: &shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Capability: "say", Path: []string{"amount_cents"}},
		}}},
	}, "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := e.MarkCapabilityReady("say", map[string]any{}); err != nil {
		t.Fatalf("MarkCapabilityReady: %v", err)
	}
	if err := e.MarkCapabilityRunning("say"); err != nil {
		t.Fatalf("MarkCapabilityRunning: %v", err)
	}
	if err := e.MarkCapabilityCompleted("say", map[string]any{"amountCents": 100}); err != nil {
		t.Fatalf("MarkCapabilityCompleted: %v", err)
	}
	got, err := e.ResolveAssemblyResult()
	if err != nil {
		t.Fatalf("ResolveAssemblyResult: %v", err)
	}
	if _, ok := got["amountCents"]; !ok {
		t.Fatalf("declared field name must be emitted verbatim, got keys: %#v", got)
	}
	if _, ok := got["amount_cents"]; ok {
		t.Fatalf("field name must not be rewritten to snake_case: %#v", got)
	}
}

func TestResolveAssemblyResultResolvesCamelCaseAssemblyParamKeys(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "param-camel", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"say": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "say"}}},
		},
		EntryCapabilityIDs: []shared.ID{"say"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name:   "order_id",
			Source: &shared.ValueRef{Kind: shared.ValueRefAssemblyParams, Path: []string{"order_id"}},
		}}},
	}, "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	// Initial params keep author-provided keys (CanonicalMap preserves keys).
	if err := e.Start(map[string]any{"orderId": "ord_1001"}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	got, err := e.ResolveAssemblyResult()
	if err != nil {
		t.Fatalf("ResolveAssemblyResult: %v", err)
	}
	if got["order_id"] != "ord_1001" {
		t.Fatalf("order_id = %#v, want ord_1001", got["order_id"])
	}
}

func TestResolveAssemblyResultReportsAmbiguousKeys(t *testing.T) {
	e, err := NewExecution(&types.ExecutionBlueprint{
		Metadata: shared.Metadata{ID: "bp", Name: "ambiguous", Version: "1"},
		Nodes: map[shared.ID]types.ExecutionNode{
			"say": {Capability: shared.Capability{Metadata: shared.Metadata{ID: "say"}}},
		},
		EntryCapabilityIDs: []shared.ID{"say"},
		Result: &types.ExecutionResult{Fields: []types.ExecutionResultField{{
			Name:   "amount_cents",
			Source: &shared.ValueRef{Kind: shared.ValueRefCapabilityResult, Capability: "say", Path: []string{"amount_cents"}},
		}}},
	}, "corr_1", "inst_1", "", "", "", "")
	if err != nil {
		t.Fatalf("NewExecution: %v", err)
	}
	if err := e.Start(map[string]any{}, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := e.MarkCapabilityReady("say", map[string]any{}); err != nil {
		t.Fatalf("MarkCapabilityReady: %v", err)
	}
	if err := e.MarkCapabilityRunning("say"); err != nil {
		t.Fatalf("MarkCapabilityRunning: %v", err)
	}
	if err := e.MarkCapabilityCompleted("say", map[string]any{"amountCents": 1, "AmountCents": 2}); err != nil {
		t.Fatalf("MarkCapabilityCompleted: %v", err)
	}
	_, err = e.ResolveAssemblyResult()
	if err == nil {
		t.Fatal("expected ambiguity error")
	}
	if !strings.Contains(err.Error(), `assembly result field "amount_cents"`) {
		t.Fatalf("error missing field context: %v", err)
	}
	if !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), "AmountCents") || !strings.Contains(err.Error(), "amountCents") {
		t.Fatalf("error missing ambiguous keys: %v", err)
	}
}
