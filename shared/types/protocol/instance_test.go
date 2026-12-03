package protocol

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseUserKey(t *testing.T) {
	tests := []struct {
		in   string
		want InstanceKey
	}{
		{"order-processing", InstanceKey{AssemblyID: "order-processing", Version: VersionLatest}},
		{"order-processing@1.0.0", InstanceKey{AssemblyID: "order-processing", Version: "1.0.0"}},
		{"order-processing@1.0.0#abc123:dev",
			InstanceKey{AssemblyID: "order-processing", Version: "1.0.0", Hash: "abc123", Env: "dev"}},
		{"order-processing@1.0.0#abc123",
			InstanceKey{AssemblyID: "order-processing", Version: "1.0.0", Hash: "abc123"}},
		{"order-processing:2.0.0", InstanceKey{AssemblyID: "order-processing", Version: "2.0.0"}},
		{"order-processing:2.0.0:def456:prod",
			InstanceKey{AssemblyID: "order-processing", Version: "2.0.0", Hash: "def456", Env: "prod"}},
	}
	for _, tt := range tests {
		got, err := ParseUserKey(tt.in)
		if err != nil {
			t.Errorf("ParseUserKey(%q) unexpected error: %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseUserKey(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestParseUserKeyErrors(t *testing.T) {
	for _, in := range []string{"", "   ", "@1.0.0"} {
		if _, err := ParseUserKey(in); err == nil {
			t.Errorf("ParseUserKey(%q) expected error, got none", in)
		}
	}
}

func TestParseUserKeyColonStringRoundTrip(t *testing.T) {
	key := InstanceKey{AssemblyID: "sys", Version: "1.0.0", Hash: "h", Env: "development"}
	parsed, err := ParseUserKey(key.ColonString())
	if err != nil {
		t.Fatalf("parse colon string: %v", err)
	}
	if parsed != key {
		t.Errorf("round trip mismatch: %+v != %+v", parsed, key)
	}

	parsed, err = ParseUserKey(key.String())
	if err != nil {
		t.Fatalf("parse at-form: %v", err)
	}
	if parsed != key {
		t.Errorf("round trip mismatch: %+v != %+v", parsed, key)
	}
}

func TestColonStringPreservesPartialKey(t *testing.T) {
	tests := []struct {
		key  InstanceKey
		want string
	}{
		{InstanceKey{AssemblyID: "order-processing-ts", Version: "2.0.0"}, "order-processing-ts:2.0.0::"},
		{InstanceKey{AssemblyID: "order-processing-ts"}, "order-processing-ts:latest::"},
		{InstanceKey{AssemblyID: "sys", Version: "1.0.0", Hash: "abc123"}, "sys:1.0.0:abc123:"},
		{InstanceKey{AssemblyID: "sys", Version: "1.0.0", Hash: "abc123", Env: "prod"}, "sys:1.0.0:abc123:prod"},
	}
	for _, tt := range tests {
		got := tt.key.ColonString()
		if got != tt.want {
			t.Errorf("ColonString(%+v) = %q, want %q", tt.key, got, tt.want)
		}

		parsed, err := ParseKey(got)
		if err != nil {
			t.Fatalf("ParseKey(%q): %v", got, err)
		}
		if parsed.Hash != tt.key.Hash || parsed.Env != tt.key.Env {
			t.Errorf("ParseKey(%q) = %+v, want hash %q env %q", got, parsed, tt.key.Hash, tt.key.Env)
		}
	}
}

// TestExecutionResultResponseJSON pins the wire shape of the result DTO: the
// stable identifiers, the status, and either a result or a structured error,
// with the optional fields omitted when absent. Struct field order is part of
// the assertion because encoding/json emits struct fields in declaration order.
func TestExecutionResultResponseJSON(t *testing.T) {
	completedAt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		resp ExecutionResultResponse
		want string
	}{
		{
			name: "completed with result",
			resp: ExecutionResultResponse{
				ExecutionID: "exec_1",
				InstanceID:  "inst_1",
				Status:      "completed",
				Result:      map[string]any{"total": 42},
				CompletedAt: &completedAt,
				AttemptID:   "attempt_1",
			},
			want: `{"execution_id":"exec_1","instance_id":"inst_1","status":"completed","result":{"total":42},"completed_at":"2026-12-03T10:00:00Z","attempt_id":"attempt_1"}`,
		},
		{
			name: "failed with error and no result",
			resp: ExecutionResultResponse{
				ExecutionID: "exec_2",
				Status:      "failed",
				Error: &ExecutionError{
					Code:    "execution_failed",
					Message: "capability failed",
				},
			},
			want: `{"execution_id":"exec_2","status":"failed","error":{"code":"execution_failed","message":"capability failed"}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.resp)
			if err != nil {
				t.Fatalf("marshal result response: %v", err)
			}
			if got := string(data); got != tc.want {
				t.Fatalf("JSON = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestParseUserKeyAtFormColonRoundTrip(t *testing.T) {
	key, err := ParseUserKey("order-processing-ts@2.0.0")
	if err != nil {
		t.Fatalf("parse at-form: %v", err)
	}
	parsed, err := ParseUserKey(key.ColonString())
	if err != nil {
		t.Fatalf("parse colon form: %v", err)
	}
	if parsed != key {
		t.Errorf("at->colon round trip mismatch: %+v != %+v", parsed, key)
	}
	if parsed.Env != "" || parsed.Hash != "" {
		t.Errorf("expected partial key to stay env/hash-less, got %+v", parsed)
	}
}
