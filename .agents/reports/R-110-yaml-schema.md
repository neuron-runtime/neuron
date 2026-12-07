# R-110 — YAML authoring schema (captured before `examples/ecommerce_order` deletion)

Dispatch label: R-108 (re-dispatched explore agent after cancellation). Ledger id R-110 is unique.

Agent: explore (read-only), model `opencode/nemotron-3.5-lightning-free`.
Coordinator re-read every file below directly; only statements marked "agent-reported" are
unverified.

`examples/ecommerce_order` is the only complete YAML project in the repo and is scheduled for
deletion. This report preserves its schema.

## Project config — `neuron.config.yaml`

Verified by reading `examples/ecommerce_order/neuron.config.yaml` in full:

```yaml
name: order-processing
version: "1.0.0"
lang: yaml
assemblies:
  - name: order-processing
    entry: assemblies/order-processing/assembly.yaml
    default: true
variables:
  environment: development
  api:
    base_url: https://api.example.com
    timeout: 10s
runtime:
  execution:
    mode: wait
    timeout: 120s
  workers:
    min: 2
    max: 8
inspector:
  enabled: true
  address: 127.0.0.1:7433
```

- Multiple assemblies are declared under `assemblies[]`; at most one `default: true`.
- `variables` is free-form and is carried into the compiled manifest.
- Caution (from R-102, verified independently): `runtime.execution.mode` and
  `runtime.execution.timeout` are copied into opaque execution configuration and do **not**
  change wait/detach or the invocation bound. `runtime.workers.max` and `detachedDrainTimeout`
  are effective. `inspector.*` has no runtime consumer. Nothing in the example may claim that
  `runtime.execution.*` controls behaviour.

## Assembly — `assemblies/<name>/assembly.yaml`

Verified structure (`examples/ecommerce_order/assemblies/order-processing/assembly.yaml`):

```yaml
apiVersion: neuron/v1
kind: Assembly

metadata:
  name: order-processing
  version: 1.0.0

capabilities:
  - ref: validate-order
    entry: ../../capabilities/validate-order.yaml

bindings:
  - from: validate-order
    to: parse-order
    mappings:
      - target: validation_data
        expression: "source.result"
    validations:
      - expression: "source.result.valid == true"
        message: "Order validation failed"

result:
  schema:
    - name: order_id
      type: string
  fields:
    - name: order_id
      source:
        kind: assemblyParams
        path: [order, id]
    - name: status
      source:
        kind: literal
        value: confirmed
    - name: grand_total
      source:
        kind: capabilityResult
        capability: send-confirmation
        path: [grand_total]
```

- `capabilities[].ref` is the logical name used by `bindings[].from/to`.
- `capabilities[].entry` is a path relative to the assembly file.
- `bindings[]` are ordered edges; `mappings[].expression` is a source expression string
  (`source.result...`, `execution.params...`, literals). `validations[].expression` is a
  predicate over `source.result` and does not map data.
- Fan-in is expressed by one mapping per upstream source on the same binding target; there is
  no separate join primitive or `joinPolicy` in this format.
- `result.schema[]` declares the public output ports. `result.fields[]` maps each to a
  `ValueRef` with `kind: assemblyParams | literal | capabilityResult` (`capability` + `path`
  required for the last).
- Result field names keep the author's casing; the compiler only snake-cases `ValueRef.Path`
  segments (`application/compiler/manifest/canonical.go:120-122`). See ADR-001 for the runtime
  side of that contract.

## Capability — `capabilities/<name>.yaml`

Verified structure:

```yaml
apiVersion: neuron/v1
kind: Capability

metadata:
  name: validate-order
  version: 1.0.0
  description: Validate incoming order request

spec:
  capability runtime:
    type: neuron:core:set
    runtimeConfig:
      execution:
        mode: wait
        timeout: 5s

  config:
    status: validated
    valid: true

  mappings:
    - direction: input
      source: execution.params.order
      target: order
    - direction: output
      source: grand_total
      target: grand_total
```

**Important quirk:** the YAML key is literally `capability runtime:` with a space
(`application/project/types.go:166`, tag `yaml:"capability runtime"`). It is intentional in the
current schema and `application/compiler/manifest/yaml.go:113` refers to
`capability runtime: runtimeConfig:`. A flagship YAML capability must use this exact key; do not
"fix" it to `capabilityRuntime`.

- `spec.capabilityRuntime.type` selects the runtime: `neuron:core:set|http|command|filesystem`
  for built-ins, or a logical type such as `release:checks` resolved through the project's
  registries.
- `spec.capabilityRuntime.runtimeConfig` is the canonical per-capability execution/retry block
  (`core.RuntimeConfig`). The legacy `spec.execution` block is deprecated and folded into it;
  `concurrency` and `continueOnFail` are rejected.
- `spec.config` is capability configuration data. For `neuron:core:set` it becomes part of the
  returned value set; it is not generic runtime input for other built-ins.
- `spec.mappings[]` is `{name?, direction?, source, target, expression?}` where `source` is a
  plain string (`execution.params.<path>`, upstream result field, or literal name). Input
  mappings feed params; output mappings declare result ports.
- `version` and `source` (registry) are optional on the runtime declaration; unpinned types
  resolve "latest" through the configured registries, so pin exact versions.

## Built-in runtime references from YAML

Built-ins need no registry/installation. External local runtimes are referenced by type name
and resolved during `neuron build` from `capabilityRuntimes.localRoots` +
`defaultRegistries: ["local"]` (R-103/R-111), then installed into the store.

## Supported vs unsupported in YAML (evidence-based)

Supported: multiple assemblies per project; sequential bindings; fan-out (multiple `to`
bindings from one `from`); fan-in via multiple mappings into one target; binding validations;
all three result source kinds; nested paths; typed result schema; per-capability
`runtimeConfig` including retry and `mode: detach`.

Not expressible / rejected in this format:
- `spec.execution.concurrency` and `spec.execution.continueOnFail` — rejected by validation.
- `spec.capabilityRuntime` (camelCase) — the tag is `capability runtime` with a space.
- Signals/timers/waits — protocol/runtime features, not YAML authoring constructs.
- `runtime.execution.mode`/`timeout` as behavioural controls — inert (R-102).
- Computed predicates as mapping values — predicates are validations only.
- `joinPolicy` — not present in the YAML schema; join is implicit/all.

## Recommended flagship YAML assembly

Use the YAML assembly for the **network-dependent** HTTP demonstration, so the main testable
assemblies stay offline:

- `upstream-status`: one `neuron:core:http` capability (`GET`) plus `neuron:core:set` for the
  result contract.
- Map `url`, `method`, `headers` from `execution.params.*` so the projection is explicit.
- Confine the URL with `builtins.http.allowedHosts: ["api.github.com"]` in the project config
  (R-112), so a user-supplied URL cannot reach any other host.
- Do not mark it `default: true`; document it as network-dependent and opt-in.
- Its README must state the exact curl-equivalent request and that failure is expected when
  offline.

## Documentation to update after deletion

`docs/ARCHITECTURE.md:168,237`, `docs/INSTALLATION.md:162`, `application/README.md:753`,
`examples/README.md:19` (all from R-103/R-109; re-verify line numbers during T-205).

## Invalid agent suggestions (do not use)

- `"${timestamp}"` literal in a result field — YAML literals are JSON scalars, not templates.
- A `release-pipeline` YAML assembly that duplicates the TypeScript pipeline — it would not add
  coverage and would compete with the primary example.
- `spec.capabilityRuntime` camelCase — wrong key for this schema.
