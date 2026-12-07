# T-202 implementation brief — deeper casing coverage + the ADR-001 result fix

Coordinator-authored from verified source. ADR-001 (including the "Coordinator amendment (Review 3)"
section) is normative. This brief is the operational contract.

## Objective

Fix the assembly-result casing defect in `pathValue`, and extend casing coverage so the contract is
pinned where it is decided (compiler canonicalization), where it is applied (runtime lookup), and in
the shared normalizers. Close `todos/PRIORITY.md` item #3.

## The defect (verified)

- `application/compiler/manifest/canonical.go:121` rewrites every `ValueRef.Path` segment with
  `core.CamelToSnake`. That covers result fields, binding mapping sources, and composite refs.
- `nore/internal/execution/execution.go:922-942` `pathValue` then does a raw `m[segment]` lookup
  against `e.results[...]`, which `MarkCapabilityCompleted` stored with original keys
  (`data.CanonicalMap`, `execution.go:357`). A camelCase capability result port therefore fails to
  resolve at `ResolveAssemblyResult`.
- Bindings do **not** have this defect: `nore/internal/execution/scheduler/transition.go:21,29`
  normalizes the environment with `data.SnakeMap` before the scheduler's own `pathValue`
  (`transition.go:152`) walks it. That asymmetry is the defect.

## Required production change (one file, one function)

`nore/internal/execution/execution.go`, `pathValue` only. Do not change its callers, its
`ValueRef` contract, or any other function.

Normative algorithm per ADR-001 + Review 3 amendment:

1. `len(path) == 0` → return payload (unchanged).
2. For each segment:
   - non-map current → existing "expected object" error, unchanged text.
   - exact key match wins immediately.
   - otherwise collect **all** keys `k` with `core.CamelToSnake(k) == segment`:
     - 0 → existing "key not found" error, unchanged text.
     - 1 → use that key's value.
     - >1 → return a new error naming the reference and the ambiguous keys, sorted so the message
       is deterministic. Do not pick a key. Do not depend on map iteration order.
3. Payload maps and returned subtrees are never rewritten.

Implementation comment must say that `pathValue` serves all three source kinds (`capabilityResult`,
`capabilityParams`, `assemblyParams`) and that normalizing only the lookup is safe for all three
because it never mutates data.

`core` is already imported as `core` in `execution.go:13`. No new import.

Do **not** touch `nore/internal/execution/scheduler/transition.go` production code. Its environment
is already snake-cased; adding lookup normalization there would duplicate the rule. Record, in the
report and in `todos/`, that `data.SnakeMap` on a payload containing both `amountCents` and
`amount_cents` is last-wins under randomized map iteration — a pre-existing scheduler-side
limitation, out of scope for this task.

## Tests required

### `nore/internal/execution/execution_result_test.go` (or a new `pathvalue_test.go` in the same package)

Unit tests on `pathValue` directly:

- `TestPathValue_ExactKeyMatch` — `{"amountCents":100}`, `["amountCents"]` → `100`.
- `TestPathValue_CamelCaseKeySnakeCasePath` — `{"amountCents":100}`, `["amount_cents"]` → `100`.
- `TestPathValue_SnakeCaseKeySnakeCasePath` — `{"amount_cents":100}`, `["amount_cents"]` → `100`.
- `TestPathValue_KeyNotFound` — `{"otherKey":100}`, `["amount_cents"]` → error.
- `TestPathValue_DeepNestedSnakeCaseMatch` — `{"outer":{"amountCents":100}}`,
  `["outer","amount_cents"]` → `100`.
- `TestPathValue_PreservesUserKeys` — `{"userID":"u1","amountCents":100}`, `["amount_cents"]` →
  `100`, and the input map still has `userID` and `amountCents` afterwards.
- `TestPathValue_AcronymAndDigitKeys` — keys `{"HTTPStatus":200,"v2Endpoint":"x","order2ID":"o"}`,
  paths `["http_status"]`, `["v2_endpoint"]`, `["order2_id"]` resolve. Confirm each expectation by
  reading `shared/types/core/case.go`, not by guessing.
- `TestPathValue_NonObjectIntermediate` — `{"outer":"scalar"}`, `["outer","inner"]` → error.
- `TestPathValue_AmbiguousSnakeCaseKeys` — required by ADR-001:
  - `{"amountCents":1,"amount_cents":2}` with `["amount_cents"]` → `2` (exact wins), called twice.
  - `{"amountCents":1,"AmountCents":2}` with `["amount_cents"]` → error naming both keys, called
    twice with the same error text (proves determinism).
- `TestPathValue_ArrayOfObjects` — payload `{"items":[]any{map[string]any{"priceCents":1}}}`:
  path `["items"]` returns the slice unchanged (arrays are not traversed by path segments; pin
  that). Do not invent array indexing support.

Integration through `ResolveAssemblyResult` (extend the existing helpers in
`execution_result_test.go`; do not duplicate them):

- `TestResolveAssemblyResultResolvesCamelCaseCapabilityResultKeys` — capability result stored as
  `{"amountCents":100}`, result field source path `["amount_cents"]` → `100`.
- `TestResolveAssemblyResultKeepsDeclaredFieldNames` — result field `Name` is emitted verbatim as
  the result map key even when it is camelCase (`amountCents`), while the source path is
  snake_case. This is the compiler/SDK contract from ADR-001 point 2.
- `TestResolveAssemblyResultResolvesCamelCaseAssemblyParamKeys` — `ValueRefAssemblyParams` with a
  camelCase initial param key resolves via the normalized lookup.
- `TestResolveAssemblyResultReportsAmbiguousKeys` — the ambiguity error surfaces wrapped as
  `assembly result field "<name>": ...`.

### `shared/types/core/case_test.go`

Extend the table only (production `case.go` is out of scope and is already correct):

`HTTPStatus`→`http_status`, `URLPath`→`url_path`, `order2ID`→`order2_id`, `v2Endpoint`→`v2_endpoint`,
`ID`→`id`, `A`→`a`, `aB`→`a_b`, `already_snake_case`→`already_snake_case`,
`mixed_Case_Key`→`mixed_case_key`, `""`→`""`.

Add `TestCamelToSnakeIdempotent`: for every table input, `CamelToSnake(CamelToSnake(in)) ==
CamelToSnake(in)`.

### `nore/internal/data/snake_test.go`

- `TestDeepSnakeCaseNestedArraysAndDigits` — nested `[]any` of maps with camelCase and digit keys is
  normalized recursively, and the input is not mutated.
- `TestDeepSnakeCaseCollisionIsSingleKey` — `{"amountCents":1,"amount_cents":2}` normalizes to a map
  of length 1 whose key is `amount_cents` and whose value is **either** `1` or `2`. Do **not**
  assert which value wins: `DeepSnakeCase` iterates a Go map, so the winner is not deterministic.
  Assert the structural contract only and add a comment saying the tie-break is unspecified.
- `TestSnakeMapDoesNotAliasInput` — mutating the normalized map does not mutate the input map.

### `application/compiler/manifest/canonical_test.go`

Test-only additions pinning what `canonicalizeValueRef` does:

- `TestCanonicalizeNormalizesAcronymAndDigitPathSegments` — path segments `HTTPStatus`, `order2ID`
  become `http_status`, `order2_id`.
- `TestCanonicalizeNormalizesMappingSourceAndTarget` — binding mapping source path and
  `mappings[].target` are both snake_cased (`canonical.go:23,121`).
- `TestCanonicalizeLeavesPortAndFieldNamesVerbatim` — result schema port names and result field
  names keep the author's casing while their source paths are normalized. If the manifest validator
  rejects a specific shape (e.g. dotted port names), pin the shapes it does accept and report the
  rejection instead of forcing an invalid fixture. Verify with `go test`, do not assume.

## Acceptance

- `ResolveAssemblyResult` resolves camelCase capability result/param keys through snake_case source
  paths, with exact-key precedence and a deterministic ambiguity error.
- No other production behaviour changes. No public API change. No payload rewriting.
- Every test above exists and passes. No existing test is weakened, skipped, or deleted.
- `gofmt` clean; `go vet` clean.

## Verification (run all, paste exact tails in the report)

```
cd /home/muhammad/Desktop/neuron/shared && go test -count=1 ./types/core/...
cd /home/muhammad/Desktop/neuron/nore && go test -count=1 ./internal/data/... ./internal/execution/...
cd /home/muhammad/Desktop/neuron/application && go test -count=1 ./compiler/manifest/...
cd /home/muhammad/Desktop/neuron && test -z "$(gofmt -l nore/internal/execution nore/internal/data shared/types/core application/compiler/manifest)"
cd /home/muhammad/Desktop/neuron && git status --short
```

If `./internal/execution/...` exposes a failure unrelated to casing, report it with `path:line`
instead of "fixing" it.

## Lease / write scope

- `nore/internal/execution/execution.go`
- `nore/internal/execution/execution_result_test.go` and/or a new `pathvalue_test.go` in that package
- `nore/internal/execution/scheduler/transition_test.go` (new, test only) or additions to an
  existing scheduler test file — for the binding-tolerance test
- `shared/types/core/case_test.go`
- `nore/internal/data/snake_test.go`
- `application/compiler/manifest/canonical_test.go`
- `.agents/reports/T-202-casing.md`

Everything else is read-only. `application/**` outside `compiler/manifest/canonical_test.go` is
read-only. Do not commit.
