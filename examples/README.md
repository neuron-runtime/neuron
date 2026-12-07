# Examples

The examples directory is organized around one maintained end-to-end project and a small set of focused runtime test harnesses.

## Recommended starting point

- **[release_pipeline](./release_pipeline/README.md)** — the flagship multi-Assembly TypeScript project. It combines the Assembly SDK, filesystem/command/set/http built-ins, four local Go capability runtimes, local-only registry resolution, guarded/fan-out composition, typed `connect()`, detached retry configuration, and an opt-in public REST API. The deploy operation is explicitly a simulation.

Follow the [Getting Started guide](../docs/GETTING_STARTED.md) to build the CLI and runtime from this checkout, register the project from its local catalog, and run all three Assemblies.

## Focused runtime examples

- **[assembly_sdk_e2e](./assembly_sdk_e2e/README.md)** — SDK execution tests, including a forced-restart durability harness. This is a validation project, not the primary user tutorial.
- **[capability-runtimes](./capability-runtimes/README.md)** — reference Go capability runtime implementations and local package generation.
- **[durable_execution_ts](./durable_execution_ts/README.md)** — TypeScript example focused on detached execution and durable execution configuration.

## Run the flagship

From the repository root:

```bash
pnpm install --frozen-lockfile
pnpm --filter @neuronruntime/sdk build
pnpm --dir examples/release_pipeline typecheck
pnpm --dir examples/release_pipeline test
pnpm --dir examples/release_pipeline build:runtimes
```

Build the CLI/runtime binaries as shown in the [Getting Started guide](../docs/GETTING_STARTED.md), then register and run the project from `examples/release_pipeline`.

## Validate the workspace

```bash
./scripts/script.sh
```

The full validation script builds and tests the Go modules and pnpm packages, registers the flagship project using the generated local catalog, and executes the durable restart harness. CI runs this same script.
