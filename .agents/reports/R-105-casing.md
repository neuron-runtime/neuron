# R-105 — Casing normalization pipeline and gaps

Agent: explore (read-only).

## Pipeline

- TS emits authored names; compiler canonicalizes binding targets and `ValueRef.Path`
  segments to snake_case (`application/compiler/manifest/canonical.go:23,36-59,100-106,120-122`).
- Port names and result field names are NOT normalized
  (`application/compiler/manifest/assembly_result_test.go:114-121`).
- `Instance.Execute` snake-cases incoming params once via `data.SnakeMap`
  (`nore/internal/instance/instance.go:697-699`).
- Scheduler validates entry input against declared ports; prior fix snake-cases port names
  (`nore/internal/execution/scheduler/validation.go`; test
  `validation_test.go:152-164`).
- Binding environment snake-cases params/result/initial params
  (`nore/internal/execution/scheduler/transition.go:19-29`).
- Stored results preserve keys (`nore/internal/data/value.go:67-93`; test
  `value_test.go:175-184`).
- Assembly result resolution reads raw stored values without `SnakeMap`
  (`nore/internal/execution/execution.go:833-855,866-884,922-942`).

## Gaps / likely defects

1. Assembly result casing asymmetry: bindings tolerate camelCase capability results, but
   assembly result mapping (raw lookup) may not. Reachable because compiler accepts camelCase
   result ports via `CamelToSnake` (`compiler.go:218,239`). Needs a contract decision + test.
2. Resume/signal payloads are stored with keys preserved, resume skips `validateInput`, and
   delivery hashing is casing-sensitive (`wait.go:296-304`, `scheduler/wait.go:414-417`,
   `signal_delivery.go:57-64`).
3. `DeepSnakeCase` silently collapses colliding keys and rewrites arbitrary map keys
   (`nore/internal/data/snake.go:14-18`).
4. Port `Rules` (nested properties/items) are validated then dropped; runtime only checks
   top-level type (`compiler.go:127-145`; `core.Port` has no Rules).
5. Dotted query params are stored verbatim; may not resolve nested ports
   (`nore/internal/api/utils/utils.go:39-56`).
6. Thin acronym/numeric coverage in `TestCamelToSnake`.

## Proposed test matrix (bounded)

- `shared/types/core/case_test.go`: acronyms/digits/collisions.
- `nore/internal/data/snake_test.go`: deep arrays/objects, collisions, free-form maps.
- `scheduler/validation_test.go`: dotted port, acronym port, object/array ports.
- `scheduler/path_test.go`: `getPath`/`setPath` nested, array rejection.
- `application/compiler/manifest/canonical_test.go`: dotted/acronym targets, expression
  identifiers, object-key preservation.
- `execution` result tests: pin assembly-result casing contract (fix or document).
- `signal_delivery`/`wait` tests: pin resume hash/casing behavior.
