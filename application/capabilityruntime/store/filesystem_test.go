package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
)

// TestInstalledDirRejectsEscapingPathSegments proves store paths are joined
// only from validated single segments. The type path was already validated;
// version and digest paths must follow the same authoritative rule.
func TestInstalledDirRejectsEscapingPathSegments(t *testing.T) {
	s := newStore(t)

	cases := []struct {
		name    string
		typ     string
		version string
		digest  string
	}{
		{name: "type traversal", typ: "../escape", version: "1.0.0", digest: "sha256:abc"},
		{name: "version traversal", typ: "example:echo", version: "../escape", digest: "sha256:abc"},
		{name: "version absolute", typ: "example:echo", version: "/escape", digest: "sha256:abc"},
		{name: "digest traversal", typ: "example:echo", version: "1.0.0", digest: "sha256:../escape"},
		{name: "digest parent", typ: "example:echo", version: "1.0.0", digest: ".."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.InstalledDir(tc.typ, tc.version, tc.digest); err == nil {
				t.Fatal("InstalledDir accepted an unsafe store path segment")
			}
		})
	}
}

// TestGetAndRemoveRejectEscapingVersion proves read and removal paths apply
// the same containment check as installation paths, instead of reporting a
// misleading not-found after joining an unsafe version.
func TestGetAndRemoveRejectEscapingVersion(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	if _, err := s.Get(ctx, "example:echo", "../escape"); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Get unsafe version error = %v, want a path validation error", err)
	}
	if err := s.Remove(ctx, "example:echo", "../escape"); err == nil || errors.Is(err, capabilityruntime.ErrNotFound) {
		t.Fatalf("Remove unsafe version error = %v, want a path validation error", err)
	}
}

// TestInstalledDirAcceptsPrefixedDigest guards against over-validation: a
// sha256: prefix is part of the digest format, not an unsafe path separator.
func TestInstalledDirAcceptsPrefixedDigest(t *testing.T) {
	s := newStore(t)

	got, err := s.InstalledDir("example:echo", "1.0.0", "sha256:abc")
	if err != nil {
		t.Fatalf("InstalledDir: %v", err)
	}
	want := filepath.Join(s.Root(), "example", "echo", "1.0.0", "sha256:abc")
	if got != want {
		t.Errorf("InstalledDir = %q, want %q", got, want)
	}
}
