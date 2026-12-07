# E-203 — TypeScript Assembly SDK API Map & Example Inventory

**Repository:** /home/muhammad/Desktop/neuron  
**Branch:** feature/flagship-example-and-runtime-hardening  
**Status:** READ-ONLY investigation complete

---

## (a) SDK API Map

All exports from `@neuronruntime/sdk` (package `packages/assembly-sdks/typescript`):

### Core Factories

| Export | Signature | Description |
|---|---|---|
| `Capability` | `function Capability<TParams, TResult>(name: string): CapabilityDefinition<TParams, TResult>` | Defines a named capability with logical identity `name`. |
| `Assembly` | `function Assembly(): AssemblyDefinition` | Creates an empty assembly builder. |
| `connect` | `function connect<TSource, TTarget>(define: (source: SourceContext<TSource>) => ParamBindings<TTarget>): Connection<TSource, TTarget>` | Explicit field-mapping connection; callback receives source result, returns object checked against target params schema. |

### Capability Definition Methods

| Export | Signature | Description |
|---|---|---|
| `.runtime(declaration)` | `runtime(declaration: RuntimeDeclaration): this` | Declares runtime (name, version, registry, runtimeConfig). Defaults to `neuron:core:set` with no version/registry. |
| `.paramsSchema` | `paramsSchema<S extends SchemaObject>(schema: S): this` <br>or `paramsSchema<T extends object>(): this` | Declares input contract. Type-only form (`<T>()`) for compile-time checking. Builder form (`{...}`) emits runtime ports + validation rules. Conflicting declarations throw `SCHEMA_DECLARATION_CONFLICT`. |
| `.resultSchema` | `resultSchema<S extends SchemaObject>(schema: S): this` <br>or `resultSchema<T extends object>(): this` | Declares output contract. Same dual form as paramsSchema. Must be declared before `.result({...})`. |
| `.withParams(bindings)` | `withParams(bindings: ParamBindings<TParams>): CompositionNode<TParams, TResult>` <br>or `withParams<TSource>(connection: Connection<TSource, TParams>): CompositionNode<TParams, TResult>` | Binds capability params from literals, expressions, or a connection. Also available on `Assembly` as `.withParams((data) => ...)`. |
| `.bind` | `bind<TNextParams, TNextResult>(target: BindTarget<TResult, TNextParams, TNextResult>, condition?: Condition): Composition<TNextResult>` <br>`bind<const TTargets>(targets: TTargets, condition?: Condition): Composition<BindTargetResult<LastTupleElement<TTargets>>>` | Chains one or more downstream capabilities. Array declares sibling branches (fan-out). Condition as second arg applies guard to every array entry. |
| `.result(fields)` | `result(fields: ResultArgument<TResult>): AssemblyDefinition` | Maps assembly result fields to capability results, assembly params, or literals. Must follow `.resultSchema(...)`. |
| `.toManifest()` | `toManifest(): AssemblyManifest` | Produces the canonical AssemblyManifest. Validates schema/field consistency; throws if schema declared but no result mappings, or if capability referenced in result is missing from run. |

### Runtime Configuration Types

| Type | Fields | Description |
|---|---|---|
| `RuntimeConfig` | `execution?: RuntimeExecution` <br> `retry?: RuntimeRetry` | Per-capability runtime instructions; never passed as params. |
| `RuntimeExecution` | `mode?: "wait" \| "detach"` <br> `timeout?: string` | `wait` blocks until result; `detach` hands work to child execution. Timeout bounds entire invocation including retries. |
| `RuntimeRetry` | `policy?: "none" \| "fixed" \| "exponential"` <br> `maxAttempts?: number` <br> `initialBackoff?: string` <br> `maxBackoff?: string` | Retry behavior; default: no retry (`policy: "none"`, `maxAttempts: 1`). |

### Schema Builder Types & Functions

| Export | Signature | Description |
|---|---|---|
| `string()` | `(): StringField` | Builder for string fields with rules: `minLength`, `maxLength`, `matches`, `email`, `uuid`, `optional`, `nullable`, `min`, `max`, `pattern`. |
| `number()` | `(): NumberField` | Builder for number fields with rules: `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `integer`, `optional`, `nullable`, `min`, `max`, `exclusiveMin`, `exclusiveMax`. |
| `boolean()` | `(): BooleanField` | Builder for boolean fields with rules: `optional`, `nullable`. |
| `list<T>(item?)` | `(): ListField<T>` | Builder for array fields with rules: `minimumItems`, `maximumItems`, `uniqueItems`, `of`, `optional`, `nullable`, `minItems`, `maxItems`. |
| `record<S extends SchemaObject>(properties?)` | `(): RecordField<InferSchema<S>>` | Builder for object fields with rule `properties`. |
| `SchemaField` | Methods: `optional()`, `nullable()`, `enum<V>(values)` | `optional()` = presence only; `nullable()` = null acceptance only; independent; compose in either order. |
| `StringField` / `NumberField` / `BooleanField` / `ListField` / `RecordField` | Various restriction methods | See individual definitions above. |
| `FieldRules` | `{ type, minLength?, maxLength?, pattern?, format?, minimum?, maximum?, exclusiveMinimum?, exclusiveMaximum?, multipleOf?, minItems?, maxItems?, uniqueItems?, enum?, properties?, items? }` | Canonical rule subset; rejects unsupported rules. |
| `InferSchema<S>` | Type inference from `SchemaObject` | Maps required fields to their inferred value types; optional fields are `?` prefixed. |
| `SchemaMode` | `"none" \| "typed" \| "runtime"` | Tracks declaration mode; conflicting modes rejected at build time. |

### Expression & Data Types

| Export | Signature | Description |
|---|---|---|
| `Expression<T>` | `{ readonly [brand]: T; equals(v: T): ComputedExpression<boolean>; notEquals(v: T): ComputedExpression<boolean>; toString(): string; valueOf(): string; } & OrderingOperators<T> & BooleanOperators<T>` | Typed proxy for capability result/params fields. Carries comparison operators: `equals` (`==`), `notEquals` (`!=`), `greaterThan` (`>`), `greaterThanOrEqualTo` (`>=`), `lessThan` (`<`), `lessThanOrEqualTo` (`<=`). Also `and()`, `or()`. |
| `DataExpression<T>` | `Expression<T>` without computed brand | Used for plain data references; rejects computed predicate results. |
| `Expressionify<T>` | Recursive: `Primitive` → `DataExpression`; `T[]` → `ExpressionArray<U>`; `object` → `{ [K in keyof T]: Expressionify<T[K]> }` | Surface that every leaf is a `DataExpression`; used for params type and mapping values. |
| `ExpressionArray<T>` | `{ readonly [index: number]: Expressionify<T> }` | Recursive array expression surface; no synthetic `length`. |
| `BindValue<T>` | `Primitive` → `T \| DataExpression<T>`; `T[]` → `ReadonlyArray<BindValue<U>>`; `object` → `{ [K in keyof T]: BindValue<T[K]> }` | Mapping value surface; leaves may be literal or plain data reference. |
| `SourceContext<TResult>` | `{ readonly result: Expressionify<TResult> }` | Provides `source.result` proxy to connect/callback. |
| `ExecutionContext<TParams>` | `{ readonly params: Expressionify<TParams> }` | Provides `execution.params` proxy (via `.withParams((data) => ...)`). |
| `ComputedExpression<T>` | `Expression<T> & { readonly [computedBrand]: true }` | Result of comparison/boolean operators; usable only in conditions, not as mapping values. |

### Error & Diagnostic Types

| Export | Description |
|---|---|
| `SdkError` | Structured error with `code: SdkErrorCode`, `file`, `line`, `column`, `path`, `hint`, `cause`. |
| `SdkErrorCode` | Codes: `INVALID_ARGUMENT`, `INVALID_LITERAL`, `UNSUPPORTED_RULE`, `INVALID_RULE`, `INVALID_MANIFEST`, `SCHEMA_DECLARATION_CONFLICT`, `INVALID_MAPPING`, `INVALID_ASSEMBLY`, `INVALID_COMPOSITION`, `INVALID_ENTRY`, `VERSION_READ_FAILED`. |
| `AssemblyManifest` | `{ apiVersion: "neuron/v1"; kind: "Assembly"; variables?; capabilities: CapabilityManifest[]; bindings: BindingManifest[]; params?; result?: AssemblyResultManifest }` |
| `CapabilityManifest` | `{ name: string; capabilityRuntime: CapabilityRuntimeManifest; params: PortManifest[]; results: PortManifest[]; config? }` |
| `CapabilityRuntimeManifest` | `{ name: string; version?: string; registry?: string; runtimeConfig?: RuntimeConfig }` |
| `PortManifest` | `{ name: string; type: "any"\|"string"\|"number"\|"boolean"\|"object"\|"array"; required: boolean; nullable: boolean; rules? }` |
| `BindingManifest` | `{ from: string; to: string; mappings: BindingMappingManifest[]; validations: BindingValidationManifest[] }` |
| `BindingMappingManifest` | `{ target: string; source: ValueRefManifest }` |
| `BindingValidationManifest` | `{ expression: string; message: string }` |
| `ValueRefManifest` | `{ kind: "capabilityResult"\|"capabilityParams"\|"assemblyParams"\|"variable"\|"literal"\|"array"\|"object"; capability?: string; path?: string[]; value?: unknown; items?: ValueRefManifest[]; fields?: Record<string, ValueRefManifest> }` |
| `AssemblyResultFieldManifest` | `{ name: string; source: ValueRefManifest }` |

### Internal/Re-exported Types (from `package.json` exports)

`CapabilityDefinition`, `CapabilityReference`, `Composition`, `CompositionNode`, `CapabilityComposition`, `Connection`, `ParamBindings`, `AssemblyManifest`, `CapabilityManifest`, `BindingManifest`, `Infer`, `Schema`, `SchemaField`.

---

## (b) Existing Example Inventory Table

| Example | Language | Files (key ones) | Capabilities Used | Patterns Demonstrated | Local Runtimes | Project Config Keys | How Run/Tested |
|---|---|---|---|---|---|---|---|
| **hello** | TS | `assembly.ts`, `neuron.config.json`, `package.json`, `tsconfig.json` | `hello.say` • `neuron:core:set` | - Basic assembly with one capability<br>- `paramsSchema` + `resultSchema` declaration<br>`withParams` + `.result({...})` mapping | None (in-process `set`) | `name`, `version`, `lang`, `assemblies[].name/entry`, `runtime.execution.mode/timeout`, `capabilityRuntimes.localRoots`, `inspector` | `tsc --noEmit` (typecheck), `neuron run` from example dir |
| **ecommerce_order** | YAML | `neuron.config.yaml`, `assemblies/order-processing/assembly.yaml`, 8 capability YAML files | `validate-order`, `parse-order`, `enrich-customer`, `calculate-totals`, `authorize-payment`, `capture-payment`, `create-shipment`, `send-confirmation` | - Sequential chain (8 capabilities in order)<br>- Fan-in: `calculate-totals` reads from 4 sources simultaneously<br>- Guarded `.bind()` with `.when()` conditions<br>- Result mapping from three source kinds: `assemblyParams`, `literal`, `capabilityResult`<br>- Result schema with required+optional fields | None (all `neuron:core:set`) | `name`, `version`, `lang`, `assemblies[].name/entry`, `runtime.execution.mode/timeout` (120s), `workers.min/max`, `inspector` | `neuron build` from example dir; `neuron run` deploys assembly |
| **ecommerce_order_ts** | TS | `assembly.ts`, `index.ts`, `pipeline.ts`, `types.ts`, `capabilities/` (8 TS files), `neuron.config.json`, `tsconfig.json` | `validateOrder`, `parseOrder`, `enrichCustomer`, `calculateTotals`, `authorizePayment`, `capturePayment`, `createShipment`, `sendConfirmation` | - `.bind()` with array (fan-out: `enrichCustomer` + `calculateTotals` + `authorizePayment` as siblings from same `parseOrder` result)<br>- Guarded `.bind()` with `.when()` on both payment steps<br>- Fan-in: `capturePayment` reads from `authorizePayment.result`; `createShipment` reads from `data.order` (assembly params) + `createShipment.result.order`<br>- Result mapping from all source kinds: `assembly.params`, literal `"confirmed"`, `capabilityResult` from final step<br>- `.result({...})` with mixed source types (params reference, literal, capability result) | None (all `neuron:core:set`) | `name`, `version`, `lang`, `assemblies[].name/entry`, `runtime.execution.mode/timeout` (120s), `inspector` | `neuron build` from example dir; `neuron run --params '{...}'` |
| **durable_execution_ts** | TS | `assembly.ts`, `package.json`, `README.md`, `tsconfig.json` | `durable.describe` • `neuron:core:set`<br>`durable.hold` • `neuron:core:command` | - Durable execution pattern: declare job via `set`, then long-running `command` step<br>- `command` runtime with params: `command`, `args`, `timeout`, `format`<br>- Result captures `stdout`, `success`, `exit_code` from command<br>- Assembly params: `jobId` (required), `optionalNote` (optional), `nullableLabel` (required but nullable)<br>- `.result({...})` captures both capability results and command outputs | `set` (in-process), `command` (spawns Node.js 30s step) | `name`, `version`, `lang`, `assemblies[].name/entry`, `runtime.execution.mode/timeout` (30m), `runtime.execution.durability` (set via `NEURON_EXECUTION_DURABILITY` env), `workers.min/max`, `inspector` | `pnpm typecheck` (tsc)<br>Start runtime: `NEURON_EXECUTION_DURABILITY=durable neuron`<br>Run: `neuron run --detach --json --params '{...}'`<br>Verify restart recovery manually |
| **assembly_sdk_e2e** | TS (3 assemblies) | `neuron.config.json`, `assemblies/local-echo.ts`, `assemblies/core-pipeline.ts`, `assemblies/durable-work.ts`, `README.md`, `capability-runtimes/` | `example:echo` (local catalog), `order.validate`/`order.record` (core:set), `durable.hold` • `neuron:core:command` | - `sdk-local-echo`: capability runtime from local catalog (`example:echo@1.0.0`), JSON protocol, params/result echo<br>- `sdk-core-pipeline`: typed assembly with 2-connected `neuron:core:set` capabilities, binding propagation, result mapping<br>- `sdk-durable-work`: describe + holdWork command (like durable_execution_ts)<br>- Demonstrates local capability runtime resolution, installed process provider | `example:echo` from local catalog (WASI+Go stdlib JSON stdio)<br>`neuron:core:set` (in-process)<br>`neuron:core:command` (process runtime) | `name`, `version`, `lang`, `assemblies[].name/entry` (3 assemblies)<br>`capabilityRuntimes.localRoots` + `defaultRegistries: ["local"]`<br>`runtime.execution.mode/timeout`<br>`inspector` | `pnpm install --frozen-lockfile`<br>`pnpm build:local-runtime`<br>`pnpm typecheck`<br>`neuron build`<br>Then: `neuron run sdk-local-echo --params '{...}'`<br>`neuron run sdk-core-pipeline --params '{...}'`<br>`neuron run -c example:echo@1.0.0 --params '{...}'` |

---

## (c) Project Config + Build Flow

### `neuron.config.*` Schema (from `application/config/config.go`)

| Key | Type | Required? | Description |
|---|---|---|---|
| `name` | `string` | Yes (project identity) | Assembly identity; owned by project config. |
| `version` | `string` | Yes | Participates in build hashing. |
| `lang` | `string` | No | Authoring language; defaults to `"typescript"`. |
| `assemblies` | `[]AssemblyDeclaration` | Yes (when multi-assembly) | Ordered list; each has `name`, `entry` (relative to project root), `default` (at most one). |
| `Entry` | `string` | Legacy | Superseded by `assemblies`; migrating to single declaration named after project. |
| `variables` | `map[string]any` | No | Project-level values passed into compiled assembly manifest. |
| `runtime` | `RuntimeConfig` | No | Defaults: `execution.mode = "wait"`, `timeout = "30m"`, `workers = {min: 1, max: 1}`, `durability = "none"`, `retention = {maxAge: "", maxArtifactsPerVersion: 0}`. |
| `capabilityRuntimes` | `CapabilityRuntimesConfig` | No | `registries`, `localRoots`, `storeDir` (internal, denied in config), `defaultRegistries` (defaults to `["local"]`). |
| `providers` | `ProvidersConfig` | No | `registries`, `localRoots`, `storeDir` (internal, denied). |
| `inspector` | `InspectorConfig` | No | `enabled`, `address`. |
| `builtins` | `BuiltinsConfig` | No | Bounds built-in capability runtimes. |
| `dev` | `DevConfig` | No | `maxWorkers` (defaults to 1, sequential builds). |

### How `assemblies` Entries Map to Assembly Files

- Each `AssemblyDeclaration` has `entry` field: path relative to project root.
- Example: `entry: "assembly.ts"` → reads `./assembly.ts` (or `./assemblies/order-processing/assembly.yaml`).
- `neuron build` resolves each entry, compiles the TypeScript or YAML source, and registers the resulting manifest under the declared `name`.
- Names must be unique within the project; at most one may be `default`.
- Legacy `Entry` field is superseded by `assemblies`; both present → validation error.

### `neuron-sdk build` vs `neuron build` Interaction

| Command | What it does | Artifacts emitted |
|---|---|---|
| `neuron-sdk build` | Compiles TypeScript SDK entry file (default `index.ts`) via `toManifest()`. Writes manifest to `.neuron/manifest.json`. | `.neuron/manifest.json` — SDK-only manifest (no identity, no runtime resolution). |
| `neuron build` | Full project build: <br>1. Resolves `neuron.config.*` (name, version, assemblies). <br>2. For each assembly declaration: reads entry file, invokes SDK compilation (`toManifest()`), injects identity from config, resolves capability runtimes, freezes versions/registries. <br>3. Registers assemblies in the Neuron store. <br>4. Installs capability runtimes from `capabilityRuntimes.localRoots` + registries into local store. | - `.neuron/manifest.json` (SDK manifest + injected identity). <br>- Registered assembly identities in `.neuron/assemblies/`. <br>- Installed capability runtime artifacts (archives, process runtimes) in `.neuron/capabilityRuntimes/`. |

**Key interaction:** `neuron-sdk build` produces the raw SDK manifest; `neuron build` enhances it with project identity, runtime resolution, and storage. A multi-assembly project only needs `neuron build` — `neuron-sdk build` is for SDK package authors or standalone TypeScript projects not using the full Neuron workflow.

---

## (c)continued: Verified Effective Config Keys (from R-102)

Per `.agents/reports/R-102-project-config.md`, the following keys were verified effective:

- ✅ `assemblies` — multi-assembly declaration, each with `name` + `entry`
- ✅ `providers.localRoots` — project-local capability runtime search roots
- ✅ `providers.defaultRegistries` — defaults to `["local"]`
- ✅ `workers.max` — forwarded as `--workers`, enforced by runtime
- ✅ `detachedDrainTimeout` — forwarded and applied as drain boundary
- ✅ `retention` — configurable GC policy for assembly artifacts

**NOT wired to execution semantics** (per R-102, do not claim control):
- ❌ `runtime.execution.mode` — only copied into opaque `ExecutionConfigurations`; does not change wait/detach behavior
- ❌ `runtime.execution.timeout` — only copied into opaque payloads; runtime backend applies its own invocation bound
- ❌ `inspector.*` — inert, no runtime consumer

---

## (d) Doc References to Update (if examples consolidated)

Per existing R-103 report and new analysis, documentation references to the three removal targets (`hello`, `ecommerce_order`, `ecommerce_order_ts`) appear in:

| File | Line(s) | Reference Type |
|---|---|---|
| `README.md` | `:59` | Example listing (hello mentioned) |
| `docs/GETTING_STARTED.md` | `:35,38,52,61,87` | Whole walkthrough depends on `hello` quick start |
| `docs/ARCHITECTURE.md` | `:168,237` | Anchors referencing ecommerce_order YAML example |
| `docs/INSTALLATION.md` | `:162` | Reference to ecommerce_order as complete YAML project |
| `application/README.md` | `:753` | Mentions ecommerce_order as reference YAML project |
| `examples/README.md` | `:16,18,19` | Example inventory listing all five examples including the three targets |
| `pnpm-lock.yaml` | `:11,24` | Importer entries for the three example directories |

**If examples/hello, ecommerce_order, ecommerce_order_ts are removed** (per T-206 task), these doc lines must be updated or the docs themselves removed/consolidated. The flagship example documentation should absorb the teaching roles.

---

## (e) Uncovered Features (SDK features with NO example coverage)

The following SDK features are **not demonstrated** in any existing example. A flagship project should cover these:

| Feature | Current Coverage | Gap Description |
|---|---|---|
| `.runtime({ execution: { mode: "detach" } })` at assembly level | Only `durable_execution_ts` uses `mode: "detach"` at **capability** runtime level; no example shows `.bind()` with detach or assembly-level detach propagation. | Assembly `.bind()` currently does not support a detach mode flag; detach is a capability runtime concern. |
| `.retry()` configuration on capabilities/assemblies | Zero examples declare `retry` policy. | No example demonstrates exponential backoff, maxAttempts > 1, or initialBackoff/maxBackoff. |
| Mixed typed + runtime schemas on same capability | All examples use one form per capability. | No example combines `.paramsSchema<Type>()`.runtime and `.paramsSchema({...}).runtime`. |
| Enum rules on schema fields | `record()` with `enum()` demonstrated in schema test, but no example uses it. | No example shows `.paramsSchema({ category: string().enum(["a","b","c"]) })`. |
| List item-level rules (`of()`) | `list()` with `.of()` in schema tests, but no example. | No example demonstrates `.list({ items: string().min(1) })` or `.list(number().of(string()))`. |
| `.connect()` with full type mapping | Only `connect()` API is documented in README; no example uses it. | No example shows `connect<Src, Tgt>((src) => ({...}))` + `.bind()` or `.result({...})`. |
| Nested schema rules (properties, items in resultSchema) | Top-level rules demonstrated; nested `properties` or `items` not in any example. | No example shows resultSchema with nested property rules. |
| Fan-in with same-target param names (R3-10 removed) | Test `assembly.test.ts` has "R3-10 removal" test, but no example uses same-param-name fan-in. | No example demonstrates multiple capabilities contributing to same target field name. |
| Partial `.result({...})` — mapping only some declared fields | All examples map all declared result schema fields. | No example shows mapping 2 of 4 declared result fields. |
| Capability result with `variable` kind references | `ValueRefManifest` supports `kind: "variable"` but never seen in examples. | No example uses variable-scoped references. |
| `assemblyParams` from `execution.params` in `.bind()` chains | Only `ecommerce_order_ts` uses `assemblyParams` in result mapping, not in `.bind()`. | No example binds from assembly params through a `.bind()` chain. |
| `runtimeConfig` with `retry` on capability | `RuntimeConfig` is documented but never assembled with `retry` in any example. | No example shows `.runtime({ execution: { mode: "wait", timeout: "30s" }, retry: { policy: "exponential", maxAttempts: 3 } })`. |
| Type-only `.resultSchema<T>()` emitting `any` ports | Test covers this, but no example uses the type-only form. | No example demonstrates `.resultSchema<Output>()` + `.result({...})` where SDK emits `any` ports. |

---

## (f) Example Testability Precedents

| Example | Test Types | Precedent |
|---|---|---|
| **`packages/assembly-sdks/typescript/test/`** | Unit tests (vitest) covering: capabilities, expressions, bindings, connections, schemas, full assembly manifests, recursive binding values. | All SDK API paths are exercised by unit tests. New features should have unit tests at the SDK boundary (manifest assertions). |
| **hello** | `typecheck: "tsc --noEmit"` in `package.json` scripts. | Minimal test: TypeScript compilation check. No runtime invocation tests (requires Neuron runtime). |
| **durable_execution_ts** | `typecheck: "tsc --noEmit"` + manual runtime durability verification (start runtime, run detached, kill, restart, retrieve result). | No automated runtime invocation test in the example; durability is verified manually through the Neuron CLI. |
| **assembly_sdk_e2e** | `pnpm typecheck`, `neuron build` + `neuron run` end-to-end commands documented. | Most complete test coverage: typecheck + build + runtime invocation. The README specifies exact commands to execute. |
| **ecommerce_order** | No `typecheck` script in `package.json` (YAML project). Verified via `neuron build`. | YAML projects rely on `neuron build` for validation; no standalone TypeScript typecheck. |
| **ecommerce_order_ts** | `typecheck: "tsc --noEmit"` in `package.json` scripts. | TypeScript-only validation; no runtime tests within the example directory. |

**Can an example include its own automated tests?** Yes — precedent exists in `assembly_sdk_e2e` which documents end-to-end `neuron run` commands, and in the SDK unit test suite which asserts manifest correctness. An example could include:

1. **Typecheck**: `tsc --noEmit` (all examples except ecommerce_order support this).
2. **Manifest assertions**: A small Node/vitest script that calls `toManifest()` and asserts expected shapes (precedent: `assembly.test.ts`, `capability.test.ts`, `expr.test.ts`).
3. **Runtime invocation**: `neuron run --params '{...}'` — only `assembly_sdk_e2e` and `durable_execution_ts` document this; requires a running Neuron project runtime.

No example currently combines all three (typecheck + manifest assertions + runtime invocation) in a single test suite. The flagship example could establish this pattern.

---

## Summary

This investigation provides a complete API map of the TypeScript Assembly SDK, a thorough inventory of all 5 existing example projects (hello, ecommerce_order, ecommerce_order_ts, durable_execution_ts, assembly_sdk_e2e), the project config schema and build flow, documentation update targets, uncovered SDK features the flagship must cover, and testability precedents. The flagship example project should aim to cover the gap features listed in section (e), particularly `retry` configuration, `.connect()` usage, detach mode, and mixed schema forms, while absorbing the teaching roles of the three removable examples (hello, ecommerce_order, ecommerce_order_ts) as documented in the existing R-103 and T-206 tasks.