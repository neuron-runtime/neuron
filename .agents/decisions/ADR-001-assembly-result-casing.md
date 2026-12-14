# ADR-001: Assembly Result Casing Contract

## Status

Review 2 — the assembly result resolution contract uses lookup-level snake_case normalization, matching the compiler's canonicalization and the TypeScript SDK's validation pattern. The `pathValue` function now performs exact-key-first, then normalized-match, without rewriting payload keys.

## Context

The Neuron repository has an inconsistency between manifest canonicalization and runtime resolution regarding identifier casing:

1. **Compiler canonicalization** (`application/compiler/manifest/canonical.go:120-122`): The `Canonicalize` function rewrites every `ValueRef.Path` segment to lower snake_case via `core.CamelToSnake(segment)`. This applies to assembly result field sources, binding mapping sources, and expression tokens.

2. **`field.Name` preservation** (`application/compiler/manifest/assembly_result_test.go:114-121`): The test `TestCanonicalizeNormalizesAssemblyResultSourcePaths` explicitly asserts that result schema ports and params keep the author's exact casing — they are NOT normalized. Only the `ValueRef.Path` segments are snake_cased.

3. **Runtime resolution** (`nore/internal/execution/execution.go:922-942`): `ResolveAssemblyResult` iterates over `e.Blueprint.Result.Fields`, and for each field calls `resolveValueRefFromExecution` → `pathValue`. The `pathValue` function performs raw map key lookup `m[segment]` without any snake_casing of the segment.

4. **Capability result storage** (`nore/internal/execution/execution.go:357`): `MarkCapabilityCompleted` stores results via `data.CanonicalMap(output)`, which preserves original map keys (only canonicalizes JSON numeric values).

5. **Upstream normalization patterns** (all snake_case the author side):
   - `Instance.Execute` snake-cases incoming params via `data.SnakeMap` (`nore/internal/instance/instance.go:699`)
   - Scheduler validates input by snake_casing declared port names: `canonicalName := core2.CamelToSnake(port.Name)` (`nore/internal/execution/scheduler/validation.go:16`)
   - Binding environment snake-cases params/result/output via `data.SnakeMap` (`nore/internal/execution/scheduler/transition.go:21`)
   - TypeScript SDK validates result paths by snake_casing both the path and capability port names (`packages/assembly-sdks/typescript/src/assembly.ts:383-394`): `camelToSnake(source.path[0])` vs `camelToSnake(p.name)`

6. **Key collision** (`nore/internal/data/snake.go:14-18`): `DeepSnakeCase` silently collides keys — `CamelToSnake("amountCents")` and `CamelToSnake("amount_cents")` both produce `"amount_cents"`, with the latter overwriting the former.

**The gap:** The compiler canonicalizes `ValueRef.Path` segments to snake_case, but `pathValue` in `ResolveAssemblyResult` does raw key lookup against capability result maps that retain original keys. This means an assembly authored with camelCase result port names (e.g., `amountCents`) will fail at runtime because the canonicalized path `amount_cents` won't match the stored key `amountCents`. The TypeScript SDK already expects snake_case normalization (it validates by snake_casing both sides), but the Go runtime resolution does not perform the same normalization.

## Decision

**`pathValue` in `nore/internal/execution/execution.go:922-942` performs lookup-level snake_case normalization: it tries the segment as an exact map key first, then falls back to finding a map key whose `CamelToSnake(key)` matches the segment. This aligns the runtime lookup with the compiler's canonicalization of `ValueRef.Path` segments to snake_case and the TypeScript SDK's validation pattern, without rewriting payload keys or inheriting `DeepSnakeCase` collision behavior.**

This revises the original ADR-001's proposal of applying `data.DeepSnakeCase` to the payload. The lookup-level approach is preferred because:

- **It preserves user data shape:** Free-form map keys like `{"userID": ...}`, `{"URL": ...}` are not silently rewritten.
- **It avoids collision semantics:** There is no "last wins" behavior; the first matching key is used, or a "key not found" error is returned.
- **The path segments are already snake_case** (`canonical.go:120-122`), so the only mismatch is between snake_case segments and original-case map keys — this approach fixes the mismatch at the lookup boundary.
- **The TypeScript SDK already validates by snake_casing both sides** (`assembly.ts:383-394`), confirming the design intent that result paths should be resolved on a snake_case basis regardless of the author's chosen casing.

### Alternatives considered and rejected

| Alternative | Description | Reason for Rejection |
|---|---|---|
| **`DeepSnakeCase(payload)` (original ADR-001)** | Normalize the entire payload map keys to snake_case before path lookups. | Rewritten payload changes subtree shape for shallow paths, rewrites free-form user keys, and inherits collision behavior where `amountCents`/`amount_cents` both become `amount_cents` with last-wins. Contradicts the "preserve user data shape" principle. |
| **Exact-match lookup only** — `m[segment]` with no snake_casing. | Authors must write paths in the exact casing of capability result keys. | Contradicts the compiler's canonicalization (which already snake_cases segments) and the TypeScript SDK's validation pattern. Would break all TypeScript-authored assemblies that use camelCase result port names. |
| **Snake_case only the path segment** — `core.CamelToSnake(segment)` before `m[segment]`, leave map keys unchanged. | Would not fix the problem because map keys retain original casing (e.g., `amountCents`), and `CamelToSnake("amount_cents")` = `"amount_cents"` still wouldn't match `m["amountCents"]`. | Insufficient; the map keys themselves must be matched against the segment. |

### Exact code change

**File: `nore/internal/execution/execution.go`** — `pathValue` function, lines 922-942.

**Before:**
```go
func pathValue(payload any, path []string, source core.ValueRef) (any, error) {
	if len(path) == 0 {
		return payload, nil
	}
	current := payload
	for i, segment := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s reference path %q: expected object at %q, got %T", source.Kind, strings.Join(path[:i+1], "."), segment, current)
		}
		next, ok := m[segment]
		if !ok {
			return nil, fmt.Errorf("%s reference path %q: key %q not found", source.Kind, strings.Join(path[:i+1], "."), segment)
		}
		if i == len(path)-1 {
			return next, nil
		}
		current = next
	}
	return nil, fmt.Errorf("%s reference path %q: unexpected end", source.Kind, strings.Join(path, "."))
}
```

**After:**
```go
func pathValue(payload any, path []string, source core.ValueRef) (any, error) {
	if len(path) == 0 {
		return payload, nil
	}
	current := payload
	for i, segment := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s reference path %q: expected object at %q, got %T", source.Kind, strings.Join(path[:i+1], "."), segment, current)
		}
		// Try exact key match first, then snake_case match.
		// The compiler canonicalizes ValueRef.Path segments to lower snake_case
		// (canonical.go:120-122), so the segment is already snake_case. We match
		// against map keys by snake_casing each key so that authors' camelCase
		// result port names resolve correctly without rewriting user data.
		var next any
		var found bool
		if next, found = m[segment]; !found {
			for k, v := range m {
				if core.CamelToSnake(k) == segment {
					next = v
					found = true
					break
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("%s reference path %q: key %q not found", source.Kind, strings.Join(path[:i+1], "."), segment)
		}
		if i == len(path)-1 {
			return next, nil
		}
		current = next
	}
	return nil, fmt.Errorf("%s reference path %q: unexpected end", source.Kind, strings.Join(path, "."))
}
```

**Important:** The `core` import is already used in `execution.go` (e.g., `core.CamelToSnake` references, `core.ValueRef`). No new import is needed.

### Required tests

Add the following test functions to `nore/internal/execution/execution_test.go` (or a new test file in the same package):

**Test: `TestPathValue_ExactKeyMatch`**
- **Setup:** `pathValue` called with payload `{"amountCents": 100}`, path `["amountCents"]`, source with `ValueRef.Path: ["amountCents"]`
- **Expect:** Returns `100` via exact key match (no normalization needed)

**Test: `TestPathValue_CamelCaseKeySnakeCasePath`**
- **Setup:** `pathValue` called with payload `{"amountCents": 100}`, path `["amount_cents"]`, source with `ValueRef.Path: ["amount_cents"]`
- **Expect:** Returns `100` via snake_case key match (camelCase key matched to snake_case path segment)

**Test: `TestPathValue_SnakeCaseKeySnakeCasePath`**
- **Setup:** `pathValue` called with payload `{"amount_cents": 100}`, path `["amount_cents"]`, source with `ValueRef.Path: ["amount_cents"]`
- **Expect:** Returns `100` via exact key match (snake_case key matches snake_case path)

**Test: `TestPathValue_KeyNotFound`**
- **Setup:** `pathValue` called with payload `{"otherKey": 100}`, path `["amount_cents"]`, source with `ValueRef.Path: ["amount_cents"]`
- **Expect:** Returns error `"key not found"`

**Test: `TestPathValue_DeepNestedSnakeCaseMatch`**
- **Setup:** `pathValue` called with payload `{"outer": {"amountCents": 100}}`, path `["outer", "amount_cents"]`, source with `ValueRef.Path: ["outer", "amount_cents"]`
- **Expect:** Returns `100` — outer key matched exactly, inner key matched via snake_case

**Test: `TestPathValue_PreservesUserKeys`**
- **Setup:** `pathValue` called with payload `{"userID": "u1", "amountCents": 100}`, path `["amount_cents"]`, source with `ValueRef.Path: ["amount_cents"]`
- **Expect:** Returns `100` and the payload map is unchanged (no DeepSnakeCase rewriting of `userID`)

**Existing tests that should continue passing:**
- `TestCanonicalizeNormalizesAssemblyResultSourcePaths` (`application/compiler/manifest/assembly_result_test.go`) — asserts params/schema keep exact casing, only ValueRef.Path segments are snake_cased.
- `TestAssemblyResultRoundTrip` — round-trip preservation of declared names.

### Compatibility and Migration Notes

#### Blast Radius

The change has a **moderate** compatibility impact:

- **Go YAML-authored assemblies with camelCase result port names** (e.g., `amountCents` with path `["amount_cents"]`): Previously may have failed at runtime with "key not found" during `ResolveAssemblyResult`. Now resolve correctly via the snake_case key match.

- **Go YAML-authored assemblies with snake_case result port names** (e.g., `amount_cents` with path `["amount_cents"]`): Continue to work unchanged — exact key match succeeds first.

- **TypeScript-authored assemblies with camelCase paths**: The TypeScript SDK already validates by snake_casing both sides (manifest.ts:383-394), so TypeScript authors writing camelCase result port names were already operating under the expectation that the runtime would normalize. This change makes the Go runtime consistent with the SDK's expectations.

- **Assemblies that depended on the old failure behavior**: Any code that explicitly checked for "key not found" errors during assembly result resolution would need updating. This is expected — the previous behavior was a bug, not a contract.

- **Collision-exposed assemblies**: If a capability result payload intentionally contains both `amountCents` and `amount_cents`, the lookup-level approach finds the first matching key during iteration (Go map iteration order is randomized). This is more deterministic than the previous undefined behavior and does not silently "last wins" after a payload-wide DeepSnakeCase transformation. Applications should avoid having both casings present in the same payload.

#### Migration Path

1. **No code change required for most assemblies.** Assemblies that already work will continue working. The lookup-level normalization is transparent: exact matches are unaffected, and snake_case keys continue to resolve via the exact-match branch.

2. **TypeScript authors** who wrote result port names in camelCase should verify their assemblies still resolve correctly. The TypeScript SDK's validation (manifest.ts:383-394) already confirmed the path/snake_case matching; this change makes the Go runtime consistent.

3. **Go authors** who wrote YAML/JSON assemblies with result source paths should verify. Assemblies written with snake_case paths (`amount_cents`) are unaffected. Assemblies written with camelCase paths (`amountCents`) will now resolve correctly.

4. **Rollback:** Reverting the `pathValue` change restores the previous raw `m[segment]` lookup behavior. The only risk is that assemblies that previously silently failed or returned errors during result resolution would start producing correct output — this is a bug fix, not a breaking change.

#### Defect vs. Intentional Contract

**The current behavior (before this ADR's revision) is a DEFECT.**

Evidence:
1. **R-105 explicitly flags this as a "likely defect":** "Assembly result casing asymmetry: bindings tolerate camelCase capability results, but assembly result mapping (raw lookup) may not. Needs a contract decision + test." (R-105:25-27)
2. **The compiler already canonicalizes to snake_case** (`canonical.go:120-122`), but the runtime resolution does not align with this canonicalization. This is an inconsistency within the same repository, not an intentional design choice.
3. **The TypeScript SDK validates by snake_casing both sides** (`manifest.ts:383-394`), confirming the design intent that result paths should be resolved on a snake_case basis regardless of the author's chosen casing. The Go runtime was not implementing this intent.
4. **Upstream normalization patterns are consistent** but disjoint: `Instance.Execute` snake-cases params, the scheduler snake-cases declared port names, the transition environment snake-cases result output, but `ResolveAssemblyResult` does not. This asymmetry across the same codebase is the defect.
5. **The repository's quality goals** (from `AGENTS.md`) state: "Treat public SDK APIs as contracts." The TypeScript SDK is a public API contract; the Go runtime should honor the same casing contract.
6. **The `DeepSnakeCase` function and its collision documentation** (R-105:31-32) exist precisely because the project recognized that key casing matters and needs deterministic handling. The gap was that `DeepSnakeCase` was available but not applied at the resolution boundary.

The fix documented in this ADR revises the approach from payload-wide DeepSnakeCase to lookup-level normalization, resolving the defect while preserving user data shape and avoiding collision pitfalls.

## Coordinator amendment (Review 3) — required before implementation

Accepted as written except for one point. The ADR claims the fallback scan is "more deterministic
than the previous undefined behavior", then immediately notes that Go map iteration order is
randomized and that `amountCents`/`amount_cents` both match `amount_cents`. Those two statements
contradict each other: with two matching keys the resolved value is nondeterministic.

Normative contract for the implementation:

1. Exact key match wins.
2. Otherwise collect **all** keys whose `core.CamelToSnake(key) == segment`.
   - 0 matches → the existing "key not found" error.
   - 1 match → use it.
   - more than 1 → return an error naming the path and the ambiguous keys. Do not guess and do
     not depend on map iteration order.
3. Payload keys are never rewritten; the returned subtree is the stored value as-is.

Rationale: silently returning whichever key the runtime happened to iterate first is exactly the
class of defect this ADR exists to remove. An explicit ambiguity error is deterministic and tells
the author to rename a key.

Also note in the implementation comment that `pathValue` serves all three source kinds
(`capabilityResult`, `capabilityParams`, `assemblyParams`); lookup-level normalization is correct
for all three because it only changes how a path segment is matched, never the data.

Required additional test: `TestPathValue_AmbiguousSnakeCaseKeys` — payload
`{"amountCents": 1, "amount_cents": 2}`, path `["amount_cents"]` → exact match returns `2`
(exact wins); payload `{"amountCents": 1, "AmountCents": 2}` with path `["amount_cents"]` → error
mentioning both keys. Call it twice to prove determinism.