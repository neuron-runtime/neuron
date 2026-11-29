package capabilityruntime

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// NameSplit holds the structural components of a logical capability runtime name.
//
// A logical name is a ':' separated path whose first segment is the registry
// owner and whose remaining segments are the functional path:
//
//	"github:read"                 -> Owner: "github", PathSegments: ["read"]
//	"neuron-runtime:github:read"    -> Owner: "neuron-runtime", PathSegments: ["github", "read"]
//	"hashicorp:vault:auth"        -> Owner: "hashicorp", PathSegments: ["vault", "auth"]
type NameSplit struct {
	Owner        string   // e.g. "neuron-runtime"
	PathSegments []string // e.g. ["github", "read"]
}

// ValidatePathSegment reports whether segment is safe to use as one component
// of a capability runtime name or store path. It is the single authoritative
// path-safety rule shared by name parsing, manifest validation, and store path
// resolution. Validation never rewrites the value: identity and the on-disk
// layout must use the same string.
//
// A valid segment is non-empty, is neither "." nor "..", and contains no
// separators, NUL, reserved ':' characters, or drive designators. The check is
// host-independent and performs no I/O, so the same name is portable across
// store backends and operating systems.
func ValidatePathSegment(segment string) error {
	if segment == "" || strings.TrimSpace(segment) == "" {
		return fmt.Errorf("path segment is empty")
	}
	if segment == "." || segment == ".." {
		return fmt.Errorf("path segment %q is reserved", segment)
	}
	if strings.ContainsRune(segment, 0) {
		return fmt.Errorf("path segment %q contains NUL", segment)
	}
	if strings.HasPrefix(segment, "/") {
		return fmt.Errorf("path segment %q is absolute", segment)
	}
	if isDriveSegment(segment) {
		return fmt.Errorf("path segment %q is a drive designator", segment)
	}
	if strings.ContainsAny(segment, `/\`) {
		return fmt.Errorf("path segment %q contains a path separator", segment)
	}
	if strings.Contains(segment, ":") {
		return fmt.Errorf("path segment %q contains a reserved ':' character", segment)
	}
	return nil
}

// validateRelativePath validates a slash-joined relative path by applying
// ValidatePathSegment to every segment. Manifest entrypoints and artifact
// names use it; callers that require a single segment call
// ValidatePathSegment directly.
func validateRelativePath(path string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}
	if strings.HasPrefix(path, "/") {
		return fmt.Errorf("path %q is absolute", path)
	}
	for _, segment := range strings.Split(path, "/") {
		if err := ValidatePathSegment(segment); err != nil {
			return fmt.Errorf("path %q: %w", path, err)
		}
	}
	return nil
}

// isDriveSegment reports whether segment is a Windows drive designator such
// as "C:" or the start of "C:/x". A value like "a:b" is not a drive, so the
// reserved ':' rule reports it instead. Such a value is never a safe relative
// segment, even on hosts where the OS would not interpret it as a drive.
func isDriveSegment(segment string) bool {
	if len(segment) < 2 || segment[1] != ':' {
		return false
	}
	if !((segment[0] >= 'a' && segment[0] <= 'z') || (segment[0] >= 'A' && segment[0] <= 'Z')) {
		return false
	}
	return len(segment) == 2 || segment[2] == '/' || segment[2] == '\\'
}

// ParseType decomposes a logical capability runtime name such as "neuron-runtime:github:read"
// or "github:read". The first segment is always the owner; at least one
// functional segment must follow it. Every segment is checked with
// ValidatePathSegment so the result can be joined into a store-relative path
// without further containment checks.
func ParseType(capabilityRuntimeType string) (*NameSplit, error) {
	parts := strings.Split(capabilityRuntimeType, ":")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid capability runtime type format %q; must contain at least one ':' separator", capabilityRuntimeType)
	}

	owner := strings.TrimSpace(parts[0])
	if owner == "" {
		return nil, fmt.Errorf("invalid capability runtime type format %q; owner segment is empty", capabilityRuntimeType)
	}
	if err := ValidatePathSegment(owner); err != nil {
		return nil, fmt.Errorf("invalid capability runtime type %q: owner: %w", capabilityRuntimeType, err)
	}

	rest := make([]string, 0, len(parts)-1)
	for i, seg := range parts[1:] {
		if seg == "" {
			return nil, fmt.Errorf("invalid capability runtime type format %q; empty path segment", capabilityRuntimeType)
		}
		if err := ValidatePathSegment(seg); err != nil {
			return nil, fmt.Errorf("invalid capability runtime type %q: path segment %d: %w", capabilityRuntimeType, i, err)
		}
		rest = append(rest, seg)
	}

	return &NameSplit{
		Owner:        owner,
		PathSegments: rest,
	}, nil
}

// ToGitHubRepo builds the "owner/repo" string GitHub's API expects. Trailing
// path segments are hyphen-joined because GitHub has no nested repositories.
//
//	"github:read"              -> "github/read"
//	"neuron-runtime:github:read" -> "neuron-runtime/github-read"
func (n *NameSplit) ToGitHubRepo() string {
	repoName := strings.Join(n.PathSegments, "-")
	return fmt.Sprintf("%s/%s", n.Owner, repoName)
}

// ToLocalPath builds the multi-level fileassembly path segments used under the
// capability runtime store. The ':' delimiters become directory separators, which is
// both cross-platform safe and keeps related capability runtimes grouped by owner.
// The NameSplit is expected to come from ParseType, which validates every
// segment with ValidatePathSegment; a hand-built NameSplit is the caller's
// responsibility.
func (n *NameSplit) ToLocalPath() string {
	return joinSegments(append([]string{n.Owner}, n.PathSegments...))
}

// TypePath converts a logical name directly to its store-relative path,
// e.g. "neuron-runtime:github:read" -> "neuron-runtime/github/read".
func TypePath(capabilityRuntimeType string) (string, error) {
	split, err := ParseType(capabilityRuntimeType)
	if err != nil {
		return "", err
	}
	return split.ToLocalPath(), nil
}

// NormalizeType rounds a logical name to its canonical ':' form. This lets
// callers compare requirements across the repository naming and storage path
// variations.
func NormalizeType(capabilityRuntimeType string) (string, error) {
	split, err := ParseType(capabilityRuntimeType)
	if err != nil {
		return "", err
	}
	return split.String(), nil
}

// String renders the canonical logical name.
func (n *NameSplit) String() string {
	return strings.Join(append([]string{n.Owner}, n.PathSegments...), ":")
}

// joinSegments joins path segments with the platform-appropriate separator.
func joinSegments(segments []string) string {
	return filepath.FromSlash(strings.Join(segments, "/"))
}

// HostPlatform returns the GOOS-GOARCH key used to select a platform artifact
// from an capability runtime manifest (e.g. "linux-amd64").
func HostPlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// PlatformForRuntime returns the platform key under which an capability runtime of the
// given runtime kind is selected from a manifest's platforms map. WASM
// modules are portable and use the single "wasm32-wasi" key; every other
// kind binds the host's native GOOS-GOARCH key because a frozen artifact is
// always installed and executed on the machine running N.O.R.E.
func PlatformForRuntime(runtimeType string) string {
	if runtimeType == RuntimeKindWasm {
		return PlatformWasm
	}
	return HostPlatform()
}
