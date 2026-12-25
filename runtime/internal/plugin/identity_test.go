package plugin

import (
	"context"
	"testing"

	"github.com/xiron-runtime/xiron/runtime/internal/contracts"
	core "github.com/xiron-runtime/xiron/shared/types/core"
)

// TestInstanceAdapterStoresIdentityAsPlainStrings proves the adapter normalizes
// domain IDs before handing them to a provider. The process worker reads these
// keys with a string type assertion, so a named core.ID would be dropped and
// the executor would receive empty identity fields.
func TestInstanceAdapterStoresIdentityAsPlainStrings(t *testing.T) {
	instance := &recordingInstance{}
	adapter := &instanceAdapter{instance: instance, typ: "acme:echo"}

	_, err := adapter.Execute(context.Background(), contracts.ExecutionContext{
		AttemptID:          core.ID("attempt-42"),
		LogicalOperationID: core.ID("logical-7"),
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if instance.ctx == nil {
		t.Fatal("the runtime received no context")
	}

	for _, tc := range []struct {
		key  string
		want string
	}{
		{"xiron:attempt_id", "attempt-42"},
		{"xiron:logical_operation_id", "logical-7"},
	} {
		stored := instance.ctx.Value(tc.key)
		got, ok := stored.(string)
		if !ok {
			t.Errorf("context value for %q has type %T, want plain string", tc.key, stored)
			continue
		}
		if got != tc.want {
			t.Errorf("context value for %q = %q, want %q", tc.key, got, tc.want)
		}
	}
}
