# Examples

Neuron examples demonstrate assembly authoring, composition, built-in capabilities, and external capability-runtime packaging.

## Recommended starting point

- **[release_pipeline](./release_pipeline/README.md)** — the flagship multi-Assembly TypeScript project. It combines the current Assembly SDK, filesystem/command/set/http built-ins, four local Go capability runtimes, local-only registry resolution, guarded/fan-out composition, typed `connect()`, detached retry configuration, and an opt-in public REST API. The deploy operation is explicitly a simulation.

## Focused examples

- `hello` — minimal TypeScript assembly.
- `durable_execution_ts` — detached execution, durable recovery configuration, and instance-scoped result lookup.
- `ecommerce_order_ts` — order-processing assembly authored in TypeScript.
- `ecommerce_order` — the same order-processing assembly authored in YAML.
- `capability-runtimes` — reference Go capability runtime and local registry packaging.

The focused examples remain in the tree while the consolidation work is in progress. They are not required by the flagship project.

## Running the flagship

From the repository root:

```bash
pnpm install --frozen-lockfile
cd examples/release_pipeline
pnpm typecheck
pnpm test
pnpm build:runtimes
neuron provider build
neuron --nore-path /path/to/nore build
```

Start the project runtime in one terminal:

```bash
cd examples/release_pipeline
neuron --nore-path /path/to/nore
```

From a second terminal, run the default Assembly:

```bash
cd examples/release_pipeline
neuron run release-gate
```

Run `release-publish` separately to exercise detached deployment simulation. Run `upstream-status` only when network access is available; it calls the public GitHub REST API and is not part of the offline test path.

See [Getting started](../docs/GETTING_STARTED.md) for the repository walkthrough.
