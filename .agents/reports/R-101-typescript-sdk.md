# R-101 — TypeScript Assembly SDK surface

Agent: explore (read-only). Scope: `packages/assembly-sdks/typescript/**`.

## Supported surface (highlights, evidence in source)

- Authoring: `Capability(name)`, `Assembly()`, `connect()`; immutable builders
  (`capability.ts:657`, `assembly.ts:439`, `connection.ts:6`).
- Schemas: typed `.paramsSchema<T>()` / `.resultSchema<T>()` and runtime builders
  `string/number/boolean/list/record` with rules, enum, optional, nullable, nested objects,
  nested arrays (`schema.ts:143,195,241,261,304`; `schema.ts:401-493`).
- Ports: required by default; `.optional()` / `.nullable()` are port flags
  (`schema.ts:98-126`; type-tests `:378-420`).
- Expressions: comparison and boolean operators compile to CEL strings
  (`expression.ts:8-31,490-497`).
- Composition: sequential `.bind`, sibling fan-out via `.bind([...])`, independent roots via
  `.run([...])`, fan-in via one mapping per source, guarded bindings `.bind(target,{when,message})`,
  explicit `connect().when(...)` (`capability.ts:231-271,772-783`; `assembly.ts:547-589`).
- Mapping: literals, assembly params, capability results, recursive objects/arrays; one
  capability per mapping leaf (`expression.ts:203-323`; `assembly.ts:591-632`).
- Runtime selection: `.runtime({name,version,registry,runtimeConfig})`; defaults version
  `latest`, registry `local` (`capability.ts:624-639`).
- Runtime config per capability: `execution.mode` `wait|detach`, `execution.timeout`,
  `retry.policy` `none|fixed|exponential`, `maxAttempts`, backoffs (`capability.ts:39-76`).
- Built-ins via `@neuronruntime/sdk/core`: `set`, `http`, `command`, `filesystem`
  (`core.ts:2-5`; `core/capabilities/*`).
- Result contract: `.resultSchema(...)` + `.result({...})` (`assembly.ts:133-242`).
- CLI: `neuron-sdk build` validates and writes `.neuron/manifest.json` (`src/cli/*`).

## Limits / gaps

- No mixing typed and runtime schema forms per contract (`capability.ts:399-449`).
- Computed predicates are conditions only, never mapping values (`expression.ts:238-264`).
- No arithmetic/aggregation in mappings; fan-in must hand separate params to an aggregator.
- No `Parallel()`/`Join()` primitive and no `joinPolicy` emitted; join is implicit and
  runtime-owned (`assembly.ts:547-589`).
- Detach only via `runtimeConfig.execution.mode`; no standalone `detach()`.
- No SDK authoring API for signals, timers, waits, durable-instance configuration, or
  `variables` (grep over `src`).
- Built-ins emit empty ports; runtime owns their contract (`core/capabilities/*`).
- README drift: `ExecutionConfig` documented but not exported; stale `CapabilityComposition`
  comment still claims fan-in is rejected (`capability.ts:167-173`).

## Coverage implications for the flagship example

Use: typed + runtime schemas, nested objects/arrays, enum/optional/nullable/bounds, fan-out,
fan-in, guarded bind, `connect().when`, assembly params + literal + capability results,
`runtimeConfig` retry/timeout/detach, all four built-ins, one or more external local runtimes,
multi-assembly project. Do not claim SDK support for signals/timers.
