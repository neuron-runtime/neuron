package result

import "testing"

func TestNewRequiresExecutionIDAndSupportsJSON(t *testing.T) {
	cmd := New()
	if cmd.Use != "result <execution-id>" {
		t.Fatalf("Use = %q, want result <execution-id>", cmd.Use)
	}
	if err := cmd.Args(cmd, []string{"exec_123"}); err != nil {
		t.Fatalf("one execution ID rejected: %v", err)
	}
	if err := cmd.Args(cmd, nil); err == nil {
		t.Fatal("missing execution ID was accepted")
	}
	flag := cmd.Flags().Lookup("json")
	if flag == nil || flag.DefValue != "false" {
		t.Fatalf("--json flag = %#v, want default false", flag)
	}
}
