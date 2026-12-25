package data

import (
	"reflect"
	"testing"
)

func TestDeepSnakeCase(t *testing.T) {
	in := map[string]any{
		"customerId":    "c1",
		"customerEmail": "a@b.c",
		"shippingAddress": map[string]any{
			"city": "SF", "zipCode": 94102,
		},
		"items": []any{
			map[string]any{"sku": "s", "priceCents": 100},
		},
		"already_snake": true,
	}
	want := map[string]any{
		"customer_id":    "c1",
		"customer_email": "a@b.c",
		"shipping_address": map[string]any{
			"city": "SF", "zip_code": 94102,
		},
		"items": []any{
			map[string]any{"sku": "s", "price_cents": 100},
		},
		"already_snake": true,
	}
	got := DeepSnakeCase(in)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DeepSnakeCase\ngot:  %#v\nwant: %#v", got, want)
	}

	// The original input must not be mutated.
	if in["customerId"] != "c1" {
		t.Errorf("DeepSnakeCase mutated its input")
	}
}

func TestSnakeMapIdempotent(t *testing.T) {
	in := map[string]any{"order": map[string]any{"customer_id": "c1"}}
	if !reflect.DeepEqual(SnakeMap(in), SnakeMap(SnakeMap(in))) {
		t.Errorf("SnakeMap should be idempotent")
	}
}

func TestDeepSnakeCaseNestedArraysAndDigits(t *testing.T) {
	in := map[string]any{
		"HTTPStatus": 200,
		"items": []any{
			map[string]any{"v2Endpoint": "x", "order2ID": "o"},
			[]any{map[string]any{"priceCents": 5}},
		},
	}
	want := map[string]any{
		"http_status": 200,
		"items": []any{
			map[string]any{"v2_endpoint": "x", "order2_id": "o"},
			[]any{map[string]any{"price_cents": 5}},
		},
	}
	got := DeepSnakeCase(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DeepSnakeCase nested/digits\ngot:  %#v\nwant: %#v", got, want)
	}
	if _, ok := in["HTTPStatus"]; !ok {
		t.Fatalf("DeepSnakeCase mutated input: %#v", in)
	}
	inner := in["items"].([]any)[0].(map[string]any)
	if _, ok := inner["v2Endpoint"]; !ok {
		t.Fatalf("DeepSnakeCase mutated nested input: %#v", in)
	}
}

func TestDeepSnakeCaseCollisionIsSingleKey(t *testing.T) {
	// Tie-break is unspecified: DeepSnakeCase iterates a Go map, so the winner is
	// not deterministic. We assert only the structural contract.
	got := DeepSnakeCase(map[string]any{"amountCents": 1, "amount_cents": 2}).(map[string]any)
	if len(got) != 1 {
		t.Fatalf("expected one key after collision, got %#v", got)
	}
	v, ok := got["amount_cents"]
	if !ok {
		t.Fatalf("expected amount_cents key, got %#v", got)
	}
	if v != 1 && v != 2 {
		t.Fatalf("collision value must be one of the inputs, got %#v", v)
	}
}

func TestSnakeMapDoesNotAliasInput(t *testing.T) {
	in := map[string]any{"customerId": "c1", "nested": map[string]any{"zipCode": 1}}
	out := SnakeMap(in)
	out["customer_id"] = "mutated"
	out["nested"].(map[string]any)["zip_code"] = 9
	if in["customerId"] != "c1" {
		t.Fatalf("SnakeMap aliased input top-level: %#v", in)
	}
	if in["nested"].(map[string]any)["zipCode"] != 1 {
		t.Fatalf("SnakeMap aliased input nested: %#v", in)
	}
}
