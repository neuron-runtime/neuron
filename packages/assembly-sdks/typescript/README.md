# `@neuronruntime/sdk`

A TypeScript SDK for defining **typed, composable Neuron assemblies** — describe capabilities, their contracts, and how they connect. The SDK compiles everything into a portable JSON **manifest** that the Neuron compiler and runtime consume.

```mermaid
flowchart LR
    A[TypeScript<br/>define capabilities, contracts, connections] --> B[@neuronruntime/sdk]
    B --> C[AssemblyManifest<br/>canonical JSON]
    C --> D[neuron compiler]
    D --> E[Neuron runtime]
```

> [!IMPORTANT]
> The SDK defines assemblies. It does not execute them.
> The manifest it produces is consumed by the Neuron compiler and runtime.

[![Version](https://img.shields.io/badge/version-0.1.0-3178C6?style=flat-square)](https://github.com/neuron-runtime/neuron/releases)
[![TypeScript](https://img.shields.io/badge/TypeScript-5.x-3178C6?style=flat-square)](https://www.typescriptlang.org)
[![License](https://img.shields.io/badge/license-MIT-18181B?style=flat-square)](../../../LICENSE)

---

## Quick install

```bash
pnpm add @neuronruntime/sdk
```

---

## The scenario

Throughout this guide, a single production scenario illustrates every SDK feature: **marketplace order fulfillment**.

```mermaid
flowchart LR
    A[Order received] --> B[order.validate]
    B --> C[payment.authorize]
    C -->|amount >= threshold| D[fulfillment.create-shipment]
    C -.->|below threshold| X[Rejected]
    D --> E[confirmation.send]
```

Six capabilities, typed contracts, a conditional guard, and a final manifest. By the end of this guide you will have defined the entire pipeline.

---

## Define a capability

A `Capability` is a named unit of work. Every capability has an **identity**, a **capability runtime** (the machinery that runs it), and typed **params/results contracts**.

```ts
import { Capability } from "@neuronruntime/sdk";

const validateOrder = Capability("order.validate")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema<{ order: Order }>()
  .resultSchema<{ order: Order }>();
```

`Capability(name)` takes the capability's logical identity — the string every binding, source reference, and the assembly uses to address it. The implementation version and registry identity live on the capability runtime declaration (`.runtime({ name, version, registry })`), not on the capability itself.

> [!NOTE]
> Capability runtime names follow the `owner:capability:sub` convention (for example `neuron:core:set`, `example:echo`, `github:read`), so a capability without an explicit `.runtime()` defaults to the in-process built-in `neuron:core:set` and runs without any registry or installation. To run a capability through an external module — a signed process or a WebAssembly worker — set `.runtime({ name: "<owner>:<capability>", version, registry })` explicitly; the resolved artifact is verified and frozen at `neuron build` time. See [docs/MODULES.md](../../../docs/MODULES.md).

> [!NOTE]
> A built-in capability runtime runs in-process, so it is never resolved and never installed. It therefore carries no version and no registry: the manifest writes `"capabilityRuntime": { "name": "neuron:core:set" }` and nothing more. A version and a registry on a built-in would state that a package that does not exist has a version.

### Runtime configuration

A capability runtime declares **what** runs a capability. A `runtimeConfig` declares **how the runtime should drive** it: execution mode, timeout, retry behavior, and (reserved) resource constraints.

```ts
const callPartner = Capability("partner.call")
  .runtime({
    name: "acme:http",
    version: "^1.2.0",
    registry: "github",
    runtimeConfig: {
      execution: { mode: "wait", timeout: "30s" },
      retry: { policy: "exponential", maxAttempts: 4, initialBackoff: "100ms", maxBackoff: "2s" },
    },
  })
  .paramsSchema<{ url: string }>();
```

Every field is optional and every group is optional. Anything left unset is supplied by the runtime's own defaults, so a capability that does not care can omit `runtimeConfig` entirely.

| Group | Field | Meaning |
| --- | --- | --- |
| `execution` | `mode` | `"wait"` (default) or `"detach"`. `detach` hands the capability and everything downstream of it to a separately tracked child execution that may outlive the caller; the parent continues without waiting. |
| `execution` | `timeout` | Per-invocation duration, e.g. `"5s"`. Bounds the whole invocation, including retries and backoff. Empty means no capability-level deadline; the runtime backend applies its own bound. |
| `retry` | `policy` | `"none"` (default), `"fixed"`, or `"exponential"`. |
| `retry` | `maxAttempts` | Total attempts, including the first. Defaults to `1` (never retried). |
| `retry` | `initialBackoff` / `maxBackoff` | Durations between attempts. |
| `resources` | — | Reserved for per-runtime resource constraints. No backend enforces these yet, so any key here is rejected rather than silently ignored. |

A `runtimeConfig` is **per capability**, not per capability runtime: two capabilities may share one runtime artifact while driving it differently.

```ts
const artifact = { name: "acme:http", version: "1.2.0", registry: "github" } as const;

Capability("partner.call").runtime({ ...artifact, runtimeConfig: { execution: { mode: "wait" } } });
Capability("partner.notify").runtime({ ...artifact, runtimeConfig: { execution: { mode: "detach" } } });
```

> [!IMPORTANT]
> A `runtimeConfig` is an instruction to the runtime engine, not capability input. It is never merged into params or `config`, and is never sent to the capability runtime — the capability only ever receives the params you declare.

What you declare is compiled, validated, and frozen into the registered assembly, so it participates in the assembly's identity hash. The runtime's defaults are applied when an execution plan is built and do not change the hash, so changing a default never rewrites a deployed assembly.

---

## Contracts — what goes in and out

Contracts tell TypeScript exactly what a capability accepts and produces. Two approaches are available, and you can mix them freely.

### Typed contracts (generic form)

The preferred approach for TypeScript: the contract is a TypeScript type. Autocomplete, wrong-field errors, and type mismatches are caught at compile time.

```ts
type Order = {
  id: string;
  customerId: string;
  customerEmail: string;
  currency: string;
  totalCents: number;
  items: { sku: string; name: string; qty: number; priceCents: number }[];
  shippingAddress: { street: string; city: string; zip: string };
};

const validateOrder = Capability("order.validate")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema<{ order: Order }>()
  .resultSchema<{ order: Order }>();
```

The generic form produces type-safe expressions everywhere: `validateOrder.result.order` is fully typed, and referencing a field that doesn't exist is a compile error.

### Runtime schema builders

For cases where runtime validation rules are needed — maximum lengths, presence and nullability, format constraints — the SDK provides builder functions:

```ts
import { string, number, boolean } from "@neuronruntime/sdk";

const authorizePayment = Capability("payment.authorize").paramsSchema({
  orderId: string(),
  amountCents: number().min(1),
  currency: string(),
}).resultSchema({
  authorizationId: string(),
  approved: boolean(),
});
```

Every field is **required and non-null by default**. A required, non-null field emits `{ required: true, nullable: false }`, and its inferred TypeScript value type is `T`. Opt out explicitly only where omission or `null` is meaningful:

```ts
const profileUpdate = Capability("profile.update").paramsSchema({
  id: string(),                         // string; required, non-null
  displayName: string().optional(),     // string | undefined; property may be omitted
  nickname: string().nullable(),        // string | null; property must be present, may be null
  bio: string().optional().nullable(),  // string | null | undefined; omitted or null
  alias: string().nullable().optional(), // same inferred type and emitted port as `bio`
});
```

`.optional()` affects presence only; `.nullable()` affects null acceptance only. They are independent and compose in either order, so `string().optional().nullable()` and `string().nullable().optional()` produce the same TypeScript type (`T | null | undefined`, with an optional property) and the same emitted port (`{ required: false, nullable: true }`):

| Builder | Inferred value type | Emitted port flags |
| --- | --- | --- |
| `string()` | `string` | `{ required: true, nullable: false }` |
| `string().optional()` | `string \| undefined` | `{ required: false, nullable: false }` |
| `string().nullable()` | `string \| null` | `{ required: true, nullable: true }` |
| `string().optional().nullable()` / `string().nullable().optional()` | `string \| null \| undefined` | `{ required: false, nullable: true }` |

Runtime rules are encoded into the manifest alongside the structural schema, giving the runtime validation information it can enforce before execution. Presence and nullability are port contract states, not schema rules.

> [!NOTE]
> You cannot mix the generic form and the builder form for the same capability. Choose the form that best fits the capability's contract.

---

## Expressions — referencing data across capabilities

When capabilities are composed, data flows between them. Expressions provide a typed, safe way to reference any field in a capability's result or params without constructing raw strings.

```ts
validateOrder.result.order          // Expression<Order>
validateOrder.result.order.id       // Expression<string>
authorizePayment.result.approved    // Expression<boolean>
```

Autocomplete shows exactly the declared result fields. Referencing an unknown field is a compile error:

```ts
// @ts-expect-error — `nonExistent` is not a declared result
validateOrder.result.nonExistent
```

### Conditions

Expressions carry comparison operators that build guard conditions:

```ts
import { type Expression } from "@neuronruntime/sdk";

const approved: Expression<boolean> =
  authorizePayment.result.approved.equals(true);

const thresholdMet: Expression<boolean> =
  authorizePayment.result.amountCents.greaterThanOrEqualTo(1000);
```

Available operators: `equals`, `notEquals`, `greaterThan`, `greaterThanOrEqualTo`, `lessThan`, `lessThanOrEqualTo`, `and`, `or`.

---

## Binding params to a capability

`.withParams({ ... })` binds a capability's params to values, expressions, or a connection. It is the primary way to feed data into a capability.

### Automatic binding with expressions

Map another capability's result fields to this capability's params:

```ts
authorizePayment.withParams({
  order: validateOrder.result.order,
  amountCents: validateOrder.result.order.totalCents,
  currency: validateOrder.result.order.currency,
});
```

Every binding is checked against the target's params schema at compile time — wrong field names and wrong types are caught before you run anything:

```ts
// @ts-expect-error — currency is string, but orderId expects string +
// the expression resolves to a different string type mismatch
authorizePayment.withParams({
  orderId: validateOrder.result.order.totalCents, // number, not string
});
```

### Literal values

Bindings can include static values alongside expressions:

```ts
githubRead.withParams({
  owner: "neuron-runtime",
  repository: "neuron",
  path: "README.md",
});
```

---

## Composing capabilities — `.bind()`

`.bind()` collects capability invocations into a **flat composition**. Execution edges are derived from the data each capability references: a target names its predecessor by reading a capability's `.result`, and the compiler produces the incoming binding for it. There is no separate parallel operator — concurrency is the shape of the references.

Pass one target to append a single step, or pass an array to declare multiple **sibling branches** from the same receiver. Array order does not chain one branch after another. The SDK flattens the array, derives each branch's edges from its own references, and uses the receiver as the positional fallback for targets with no explicit source references. When a condition is supplied as the second argument, it is applied to every array entry.

```ts
const pipeline = validateOrder
  .withParams({ order: assemblyParams.order })
  .bind(
    authorizePayment.withParams({
      order: validateOrder.result.order,
      amountCents: validateOrder.result.order.totalCents,
      currency: validateOrder.result.order.currency,
    })
  )
  .bind(
    capturePayment.withParams({
      order: authorizePayment.result.order,
      amountCents: authorizePayment.result.amountCents,
    })
  );
```

`authorizePayment` reads `validateOrder.result` and `capturePayment` reads `authorizePayment.result`, so the bindings are `validate-order → authorize-payment → capture-payment`.

A target that references no capability directly — a bare capability, empty bindings, or a connection-driven mapping — falls back to the `.bind()` receiver it was chained after, so chains written without result references still order correctly.

### Guard conditions

The second argument to `.bind()` is an optional guard. The next step runs **only when the condition holds**. If it fails, a controlled failure is recorded with the given message:

```ts
authorizePayment.bind(
  capturePayment.withParams({
    order: authorizePayment.result.order,
    amountCents: authorizePayment.result.amountCents,
  }),
  {
    when: authorizePayment.result.amountCents.greaterThanOrEqualTo(1000),
    message: "Payment below authorization threshold",
  }
);
```

Guard conditions are compiled into the manifest's binding validation rules, and evaluated at runtime by the CEL resolver.

---

## Explicit mapping — `.connect()`

When automatic field-by-field binding isn't enough — different field names, a transformation, or referencing a source that isn't the direct previous step — use `.connect()` to define an explicit mapping.

`.connect()` is fully typed: the callback receives the source result, and the returned object is checked against the target's params schema:

```ts
import { connect } from "@neuronruntime/sdk";

// Map a GitHub-read result to an analyzer's expected params shape
const githubToAnalyzer = connect<GitHubReadResult, AnalyzeParams>(
  (source) => ({
    content: source.result.content,
    path: source.result.path,
    region: "us-east-1", // literal value
  })
);

analyzeContent.withParams(githubToAnalyzer);
```

You can pass the connection directly to `.bind()`:

```ts
githubRead.bind(analyzeContent.withParams(githubToAnalyzer));
```

### Adding conditions to a connection

Connections support `.when()` for conditional logic — useful when a filter should gate an entire mapping:

```ts
import { connect } from "@neuronruntime/sdk";

const verifiedOnly = connect<{ verified: boolean; id: string }, { id: string }>(
  (src) => ({ id: src.result.id })
).when(src.result.verified.equals(true), "User not verified");

saveUser.withParams(verifiedOnly);
```

Reference a field that doesn't exist on the source and TypeScript catches it:

```ts
connect<{ id: string }, { content: string }>((source) => ({
  // @ts-expect-error — source result has no `content` field
  content: source.result.content,
}));
```

---

## Derived concurrency

Two capabilities that reference the **same** capability's result run in **parallel** — no `Parallel(...)` helper exists. The compiler emits one binding per reference, and the runtime schedules independent fan-out branches concurrently:

```ts
const notify = validateResult
  .withParams({ order: assemblyParams.order })
  .bind([
    sendReceipt.withParams({ email: validateResult.result.customerEmail }),
    updateCrm.withParams({ customerId: validateResult.result.customerId }),
  ]);
```

Both `sendReceipt` and `updateCrm` read `validateResult.result`, so the manifest carries two bindings from `validate-result` — a fan-out the execution engine runs in parallel. Writing them in one array makes the sibling relationship explicit:

```mermaid
flowchart LR
    A[order.validate] --> B[sendReceipt]
    A --> C[updateCrm]
    B & C --> D[execution continues]
```

Independent entries (capabilities with no incoming references and no `.bind()` anchor) also run in parallel: pass an array to `.run()`:

```ts
Assembly()
  .run([
    recordEvent.withParams({ level: "info" }),
    flushLogs.withParams({}),
  ]);
```

A capability that reads from **multiple** capabilities is **fan-in** and is now supported:
each source gets its own binding with only its mappings; the execution
engine merges inputs from all predecessors before dispatch. Route such inputs
directly — no aggregation capability is needed.

```ts
const target = Capability("target").paramsSchema({ x: string(), y: string() });
const sys = Assembly().run([
  a.withParams({}),
  b.withParams({}),
  target.withParams({ x: a.result.x, y: b.result.y }),
]);
// toManifest() succeeds; manifest carries two bindings from a and b respectively.
```

### Fan-in to a shared target field

Multiple sources may contribute to the same target field. Neuron treats these as
separate inputs to the target's join; it does not add, concatenate, or otherwise
combine the values automatically. JavaScript arithmetic such as `a.result.value + b.result.value`
is not an Assembly mapping expression.

For an aggregation, define a capability whose executor implements that operation
and pass each source as a separate parameter:

```ts
const a = Capability("a").resultSchema({ value: number() });
const b = Capability("b").resultSchema({ value: number() });
const sum = Capability("values.sum")
  .runtime({ name: "my:sum" })
  .paramsSchema({ left: number(), right: number() });

const sys = Assembly().run([
  a.withParams({}),
  b.withParams({}),
  sum.withParams({ left: a.result.value, right: b.result.value }),
]);
```

Fan-out still works as before — multiple capabilities reading from the same source
run in parallel.

---

## The assembly — composing the full pipeline

An `Assembly` ties everything together. It declares an optional typed input contract and the capability composition. The Assembly identity — `name` and `version` — is owned by `neuron.config.*`, and `neuron build` injects it into the canonical manifest; the SDK never authors it:

```ts
import { Assembly } from "@neuronruntime/sdk";

const manifest = Assembly()
  .paramsSchema<{ order: Order }>()
  .withParams((data) =>
    validateOrder
      .withParams({ order: data.order })
      .bind(
        authorizePayment.withParams({
          order: validateOrder.result.order,
          amountCents: validateOrder.result.order.totalCents,
          currency: validateOrder.result.order.currency,
        })
      )
      .bind(
        createShipment.withParams({
          order: authorizePayment.result.order,
        }),
        {
          when: authorizePayment.result.amountCents.greaterThanOrEqualTo(1000),
          message: "Payment authorization threshold not met",
        }
      )
      .bind(
        sendConfirmation.withParams({
          order: createShipment.result.order,
          email: createShipment.result.order.customerEmail,
        })
      )
  )
  .toManifest();

export default manifest;
```

### `.withParams()` vs `.run()`

| Method | Use when |
| --- | --- |
| `.withParams((data) => ...)` | The assembly receives typed input that feeds into the first capability |
| `.run(firstCapability.withParams({...}))` | The first capability has all its inputs resolved at build time (no runtime input) |

`.withParams()` calls `.run()` internally — the difference is purely ergonomic. The `data` parameter is typed by the preceding `.paramsSchema<T>()` and compiled into `execution.params` references in the manifest. Both accept a single composition, a single capability invocation, or an array of independent entries.

### Declaring the Assembly output

Use `.resultSchema(...)` to declare the public output contract and `.result(...)`
to map every required output field to a capability result, an Assembly input, or
a literal. Make one `.result({...})` call containing the complete mapping:

```ts
const assembly = Assembly()
  .paramsSchema<{ orderId: string }>()
  .resultSchema({
    orderId: string(),
    status: string(),
  });

const manifest = assembly
  .withParams((params) => validateOrder.withParams({ id: params.orderId }))
  .result({
    orderId: assembly.params.orderId,
    status: validateOrder.result.status,
  })
  .toManifest();
```

The schema-builder form emits runtime port types and validation rules. The
type-only form, `.resultSchema<MyResult>()`, preserves TypeScript checking for
the mapping but TypeScript types are erased at build time: the SDK emits
`any` ports for the mapped fields, so the runtime cannot validate their
specific types. Use the schema-builder form when runtime validation matters.
Calling `.result()` without first declaring `.resultSchema()`, omitting a
required field, or mapping an undeclared field produces a clear build error.

### `.withParams()` vs `.run()`

| Method | Use when |
| --- | --- |
| `.withParams((data) => ...)` | The assembly receives typed input that feeds into the first capability |
| `.run(firstCapability.withParams({...}))` | The first capability has all its inputs resolved at build time (no runtime input) |

`.withParams()` calls `.run()` internally — the difference is purely ergonomic. The `data` parameter is typed by the preceding `.paramsSchema<T>()` and compiled into `execution.params` references in the manifest. Both accept a single composition, a single capability invocation, or an array of independent entries.

---

## What `toManifest()` produces

`toManifest()` flattens the authored composition, collects every capability definition, derives the bindings from each capability's data references, and produces the final manifest:

```json
{
  "apiVersion": "neuron/v1",
  "kind": "Assembly",
  "capabilities": [
    {
      "name": "order.validate",
      "capabilityRuntime": { "name": "neuron:core:set" },
      "params": [],
      "results": []
    },
    {
      "name": "payment.authorize",
      "capabilityRuntime": { "name": "neuron:core:set" },
      "params": [],
      "results": []
    }
  ],
  "bindings": [
    {
      "from": "order.validate",
      "to": "payment.authorize",
      "mappings": [
        {
          "target": "amount_cents",
          "source": {
            "kind": "capabilityResult",
            "capability": "order.validate",
            "path": ["order", "total_cents"]
          }
        }
      ],
      "validations": []
    }
  ]
}
```

The Assembly's own identity (`name`/`version`) is not part of `toManifest()`; `neuron build` injects it from `neuron.config.*`. Declared `params` and `result` contracts appear as top-level keys when authored.

| Field | What it contains |
| --- | --- |
| `capabilities` | Every capability definition — logical name, runtime declaration, param/result contracts, and configuration |
| `bindings` | Derived connections — structured field mappings and guard conditions between capabilities |

> [!NOTE]
> You never author `bindings` directly. The SDK derives them from `.bind()`, `.withParams()`, and `.connect()` calls and the references those bindings carry.

---

## The CLI

The SDK ships a small CLI to build your project into a manifest:

```bash
npx neuron-sdk build
```

This compiles the entry file (default `index.ts`) and writes the manifest to `.neuron/manifest.json`.

```bash
npx neuron-sdk build --entry assembly.ts   # build a specific entry file
npx neuron-sdk version                   # print the SDK version
npx neuron-sdk help                      # show usage
```

### Entry selection

The entry file default-exporting the manifest (`Assembly(...).toManifest()`) is selected by passing `--entry` to `neuron-sdk build`. When the SDK is driven through the `neuron` CLI (the normal path for a project), the entry is taken from the project's `neuron.config.*` `entry` field and forwarded as `--entry`; no SDK-side configuration file exists.

---

## Package exports

| Export | Purpose |
| --- | --- |
| `Capability` | Define a named capability with runtime, contracts, and metadata |
| `Assembly` | Define an assembly identity, input schema, and capability composition |
| `connect` | Explicit field mappings between source result and target input |
| `string`, `number`, `boolean`, `list`, `record` | Runtime schema builders with validation rules |
| `Expression` | Typed proxy representing a capability result field |
| `CapabilityDefinition`, `CapabilityReference` | Capability identity and reference types |
| `Composition`, `CompositionNode`, `CapabilityComposition`, `Connection`, `ParamBindings`, `ExecutionConfig` | Composition and binding internals |
| `AssemblyManifest`, `CapabilityManifest`, `BindingManifest` | Manifest structure types |
| `Infer`, `Schema`, `SchemaField` | Schema type inference |

The `@neuronruntime/sdk/core` entry point exports the built-in capability runtimes:

| Export | Purpose |
| --- | --- |
| `set` | Declare a capability that materializes a value set |
| `http` | Declare a capability that performs a single HTTP request |
| `command` | Declare a capability that executes a local program |
| `filesystem` | Declare a capability that reads files and directories |

---

## Built-in capability runtimes

The runtime provides four capability runtimes. They run in-process, they are never installed from a registry, and each one takes the name of the capability it runs.

```ts
import { http, command, filesystem } from "@neuronruntime/sdk/core";

const fetchUser = http("users.get");
const listFiles = filesystem("files.list");
const runTool = command("tools.build");
```

Each export returns a capability definition with the contract of the built-in already applied, so the params and results are typed.

| Built-in | Accepts | Produces |
| --- | --- | --- |
| `set` | The capability's own configuration and params | The merged value set |
| `http` | `url`, `method`, `headers`, `query`, `body`, `contentType`, `auth`, `timeout`, `format`, `followRedirects`, `retry` | `status_code`, `headers`, `body`, `content_type`, `duration_ms` |
| `command` | `command`, `args`, `env`, `cwd`, `stdin`, `timeout`, `format`, `failOnNonZeroExit`, `maxOutputBytes` | `exit_code`, `stdout`, `stderr`, `success`, `timed_out`, `duration_ms` |
| `filesystem` | `operation`, `path`, `recursive`, `format` | `path`, `content`, `size`, `entries`, `exists`, `type` |

The runtime enforces the boundary of each built-in on the assembly's behalf, and the project configuration may only narrow it. `neuron builtins` reports the contract the runtime publishes, including those boundaries.

```bash
neuron builtins            # every built-in
neuron builtins http       # one built-in
neuron builtins http -v    # with the full descriptions
```

### Migrating from the earlier core exports

- `delay` is gone. It only waited, which is a sequencing concern rather than a capability; use an explicit dependency between the capabilities that must run in order instead.
- The exports are factories now. `http` was a capability definition named `neuron:core:http`; it is now `http("name")`, so each capability that uses the built-in has a name of its own.
- The `http` contract matches what the runtime publishes: the query parameters, the content type, the credentials, and the retry policy are accepted, and the response headers, content type, and duration are produced.

---

## Development

```bash
pnpm install          # link workspace
pnpm build:sdk        # build to dist/ via tsup
pnpm test:sdk         # run vitest
pnpm typecheck:sdk    # tsc --noEmit
```

Tests live in `packages/assembly-sdks/typescript/test/` and cover capabilities, expressions, bindings, connections, schemas, and full assembly manifests.

## Versioning and compatibility

- Current version: **0.1.0**
- The public API surface listed above is treated as a contract; changes are tracked and documented
- The SDK is developed in this monorepo and consumed from source via `pnpm install`
- Language target: modern Node.js with full TypeScript 5.x support; the SDK builds to ESM

## License

[MIT](https://github.com/neuron-runtime/neuron/blob/main/LICENSE) — see the repository `LICENSE` for terms.
