package result

import (
	"bytes"
	"testing"

	"github.com/neuron-runtime/neuron/shared/types/protocol"
)

func TestNewRequiresInstanceAndExecutionIDsAndSupportsJSON(t *testing.T) {
	cmd := New()
	if cmd.Use != "result <instance-id> <execution-id>" {
		t.Fatalf("Use = %q, want result <instance-id> <execution-id>", cmd.Use)
	}
	if err := cmd.Args(cmd, []string{"inst_123", "exec_123"}); err != nil {
		t.Fatalf("instance and execution IDs rejected: %v", err)
	}
	if err := cmd.Args(cmd, []string{"exec_123"}); err == nil {
		t.Fatal("missing instance ID was accepted")
	}
	if err := cmd.Args(cmd, nil); err == nil {
		t.Fatal("missing IDs were accepted")
	}
	flag := cmd.Flags().Lookup("json")
	if flag == nil || flag.DefValue != "false" {
		t.Fatalf("--json flag = %#v, want default false", flag)
	}
}

func TestWriteTextResultSortsResultFields(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := New()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)

	writeTextResult(cmd, protocol.ExecutionResultResponse{
		ExecutionID: "exec_123",
		Status:      "completed",
		Result: map[string]any{
			"zeta":  3,
			"alpha": "first",
			"mu":    true,
		},
	})

	const want = "status: completed\n  alpha: first\n  mu: true\n  zeta: 3\n"
	if got := stdout.String(); got != want {
		t.Fatalf("text output = %q, want %q", got, want)
	}
	if got := stderr.String(); got != "" {
		t.Fatalf("stderr = %q, want empty", got)
	}
}
