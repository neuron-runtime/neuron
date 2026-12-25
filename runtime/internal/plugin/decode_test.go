package plugin

import (
	"encoding/json"
	"testing"

	executor "github.com/xiron-runtime/xiron/shared/types/executor"
)

// The frozen executor set is the only part of the execution
// configuration payload that crosses the module boundary. These tests pin the
// wire key from the consumer side; application/compiler pins the same constant
// from the producer side, so neither module can drift alone.

func TestDecodeResolvedExecutorsReadsFrozenSet(t *testing.T) {
	frozen := executor.ResolvedExecutor{
		Type:             "example:echo",
		RequestedVersion: "^1.0.0",
		ResolvedVersion:  "1.0.0",
		Registry:         "local",
		Digest:           "sha256:abc",
		Runtime: executor.RuntimeInfo{
			Type:       executor.RuntimeKindProcess,
			Protocol:   executor.ProtocolJSONV1,
			Entrypoint: "echo",
		},
		Capabilities: []string{"example:echo"},
	}

	// A payload shaped exactly like the one the CLI persists: neighbouring
	// configuration keys must not interfere with the frozen set.
	payload := map[string]any{
		"executor_registries":   []any{map[string]any{"name": "local", "url": "/catalog"}},
		"executor_requirements": []any{map[string]any{"name": "example:echo", "version": "^1.0.0"}},
		executor.ResolvedExecutorsKey: []any{
			map[string]any{
				"type":             frozen.Type,
				"requestedVersion": frozen.RequestedVersion,
				"resolvedVersion":  frozen.ResolvedVersion,
				"registry":         frozen.Registry,
				"digest":           frozen.Digest,
				"runtime": map[string]any{
					"type":       frozen.Runtime.Type,
					"protocol":   frozen.Runtime.Protocol,
					"entrypoint": frozen.Runtime.Entrypoint,
				},
				"capabilities": []any{"example:echo"},
			},
		},
		"inspector": map[string]any{"enabled": true},
	}

	got, err := DecodeResolvedExecutors(payload)
	if err != nil {
		t.Fatalf("DecodeResolvedExecutors: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d frozen executors, want 1", len(got))
	}
	if got[0].Type != frozen.Type || got[0].ResolvedVersion != frozen.ResolvedVersion || got[0].Digest != frozen.Digest {
		t.Fatalf("frozen executor mismatch:\n got %+v\nwant %+v", got[0], frozen)
	}
}

// A value re-read from SQLite arrives as map[string]any, never as the producer's
// typed struct, so the decode must work from either shape.
func TestDecodeResolvedExecutorsFromTypedPayload(t *testing.T) {
	typed := struct {
		Resolved []executor.ResolvedExecutor `json:"resolved_executors"`
	}{
		Resolved: []executor.ResolvedExecutor{{Type: "example:echo", ResolvedVersion: "1.0.0"}},
	}

	got, err := DecodeResolvedExecutors(typed)
	if err != nil {
		t.Fatalf("DecodeResolvedExecutors: %v", err)
	}
	if len(got) != 1 || got[0].Type != "example:echo" {
		t.Fatalf("unexpected decode result: %+v", got)
	}
}

func TestDecodeResolvedExecutorsWithoutFrozenSet(t *testing.T) {
	for name, payload := range map[string]any{
		"nil":    nil,
		"no key": map[string]any{"inspector": map[string]any{"enabled": true}},
		"empty":  map[string]any{executor.ResolvedExecutorsKey: nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := DecodeResolvedExecutors(payload)
			if err != nil {
				t.Fatalf("DecodeResolvedExecutors: %v", err)
			}
			if len(got) != 0 {
				t.Fatalf("got %+v, want no frozen executors", got)
			}
		})
	}
}

// A payload that is not a JSON object is a corrupt registration, not an empty
// one: it must surface instead of silently yielding no executors.
func TestDecodeResolvedExecutorsRejectsNonObjectPayload(t *testing.T) {
	if _, err := DecodeResolvedExecutors("resolved set"); err == nil {
		t.Fatal("expected an error decoding a non-object payload")
	}
}

func TestDecodeResolvedExecutorsRejectsMalformedFrozenSet(t *testing.T) {
	payload := map[string]any{
		executor.ResolvedExecutorsKey: json.RawMessage(`{"type":`),
	}

	if _, err := DecodeResolvedExecutors(payload); err == nil {
		t.Fatal("expected an error decoding a malformed frozen set")
	}
}
