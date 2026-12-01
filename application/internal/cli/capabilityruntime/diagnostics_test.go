package capabilityruntime

import (
	"errors"
	"strings"
	"testing"
)

func TestScrubDiagnosticsRemovesCredentialsWithoutDroppingContext(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			"download https://alice:hunter2@example.com/archive: unexpected status",
			"download https://***@example.com/archive: unexpected status",
		},
		{
			"GET https://example.com/a?token=s3cr3t&page=2 failed",
			"GET https://example.com/a?token=***&page=2 failed",
		},
		{
			"authorization: Bearer abc.def-123 rejected",
			"authorization=*** rejected",
		},
		{
			"api_key=abcdef rejected",
			"api_key=*** rejected",
		},
	}
	for _, tc := range cases {
		got := scrubDiagnostics(tc.in)
		if got != tc.want {
			t.Errorf("scrubDiagnostics(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if again := scrubDiagnostics(got); again != got {
			t.Errorf("scrubbing is not idempotent: %q -> %q", got, again)
		}
	}
}

func TestScrubDiagnosticsLeavesPlainPathsAlone(t *testing.T) {
	in := "pack /tmp/example:echo/1.2.0: checksum mismatch"
	if got := scrubDiagnostics(in); got != in {
		t.Errorf("scrubDiagnostics(%q) = %q", in, got)
	}
}

func TestScrubErrorPreservesCauseAndCleanMessage(t *testing.T) {
	cause := errors.New("registry refused https://u:pass@example.com/x?token=abc")
	err := scrubError(cause)
	if err == nil {
		t.Fatal("scrubError returned nil")
	}
	if strings.Contains(err.Error(), "pass") || strings.Contains(err.Error(), "abc") {
		t.Errorf("scrubbed error leaks credentials: %s", err)
	}
	if !errors.Is(err, cause) {
		t.Error("scrubbed error lost its cause")
	}
	if scrubError(nil) != nil {
		t.Error("scrubError(nil) should stay nil")
	}
}
