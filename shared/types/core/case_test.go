package core

import "testing"

func TestCamelToSnake(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"customerId", "customer_id"},
		{"customerEmail", "customer_email"},
		{"amountCents", "amount_cents"},
		{"shippingAddress", "shipping_address"},
		{"validationData", "validation_data"},
		{"grandTotal", "grand_total"},
		{"JSONData", "json_data"},
		{"URL", "url"},
		{"id", "id"},
		{"order_id", "order_id"},
		{"priceCents", "price_cents"},
		{"_id", "_id"},
		{"HTTPStatus", "http_status"},
		{"URLPath", "url_path"},
		{"order2ID", "order2_id"},
		{"v2Endpoint", "v2_endpoint"},
		{"ID", "id"},
		{"A", "a"},
		{"aB", "a_b"},
		{"already_snake_case", "already_snake_case"},
		{"mixed_Case_Key", "mixed_case_key"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := CamelToSnake(tt.in); got != tt.want {
			t.Errorf("CamelToSnake(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCamelToSnakeIdempotent(t *testing.T) {
	inputs := []string{
		"customerId",
		"customerEmail",
		"amountCents",
		"shippingAddress",
		"validationData",
		"grandTotal",
		"JSONData",
		"URL",
		"id",
		"order_id",
		"priceCents",
		"_id",
		"HTTPStatus",
		"URLPath",
		"order2ID",
		"v2Endpoint",
		"ID",
		"A",
		"aB",
		"already_snake_case",
		"mixed_Case_Key",
		"",
	}
	for _, in := range inputs {
		once := CamelToSnake(in)
		twice := CamelToSnake(once)
		if twice != once {
			t.Errorf("CamelToSnake not idempotent for %q: once=%q twice=%q", in, once, twice)
		}
	}
}
