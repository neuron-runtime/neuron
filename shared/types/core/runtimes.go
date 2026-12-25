package core

import "strings"

// CoreOwner is the reserved registry owner for in-process (core) capability
// runtimes.
const CoreOwner = "xiron"

// CoreNamespace is the second path segment that distinguishes core capability
// runtimes from ordinary packages published under the xiron owner.
// Everything under xiron:core runs in-process and is never resolved or
// installed as a package.
const CoreNamespace = "core"

// ExecutorType identifies the runtime that executes a Capability.
// It is written as owner:capability[:sub], e.g. "xiron:core:set" for the
// built-in set runtime or "example:echo" for an external package.
type ExecutorType string

// CoreTypes lists the core executors Xiron Engine registers in-process
// at startup.
//
// It is derived from the built-in descriptors so the runtime registers
// exactly the built-ins the contract declares, and so there is one
// authoritative list rather than a name list that can drift from it.
//
// The names are the bare forms; the canonical namespaced form of a core
// executor is xiron:core:<name>.
var CoreTypes = BuiltinTypeNames()

// CoreName returns the canonical namespaced name for a core capability
// runtime, e.g. CoreName("set") == "xiron:core:set".
func CoreName(name string) ExecutorType {
	return ExecutorType(CoreOwner + ":" + CoreNamespace + ":" + name)
}

// CanonicalCoreType returns the canonical xiron:core:<name> form of a core
// executor type. Namespaced inputs pass through unchanged; legacy
// bare names (such as "set") are namespaced. Callers must establish
// IsCoreRuntimeType first — this function does not validate that <name> is a
// registered core runtime.
func CanonicalCoreType(t ExecutorType) ExecutorType {
	if strings.Contains(string(t), ":") {
		return t
	}
	return CoreName(string(t))
}

// IsCoreRuntimeType reports whether t denotes an in-process (core) capability
// runtime: the canonical xiron:core:<name> namespace or a legacy bare core
// name such as "set". "xiron:set" is NOT core; it is a regular package under
// the xiron owner.
func IsCoreRuntimeType(t ExecutorType) bool {
	s := string(t)

	for _, n := range CoreTypes {
		if s == n {
			return true
		}
	}

	parts := strings.Split(s, ":")
	if len(parts) >= 3 && parts[0] == CoreOwner && parts[1] == CoreNamespace {
		return true
	}

	return false
}
