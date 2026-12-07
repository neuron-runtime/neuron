# Getting Started with Neuron

This guide builds the repository's flagship release-engineering project, registers its three TypeScript Assemblies using a local-only capability runtime catalog, starts the project runtime, and executes the offline and opt-in network paths.

The flagship is an educational release validation and deployment simulation. It does not publish artifacts or deploy to real infrastructure.

## Prerequisites

- Go (version required by the repository's Go workspace).
- Node.js and pnpm (the repository pins pnpm in the root `package.json`).
- A checkout of this repository.

## 1. Install dependencies and build the local tools

From the repository root:

```bash
pnpm install --frozen-lockfile
pnpm --filter @neuronruntime/sdk build

mkdir -p bin
(cd nore && go build -o ../bin/nore ./cmd/nore)
(cd application && go build -o ../bin/neuron ./cmd/neuron)
```

The SDK build provides the `neuron-sdk` authoring CLI through the workspace package's `node_modules/.bin` entry. The Go commands build the Neuron CLI and N.O.R.E. runtime from this checkout.

## 2. Validate and package the flagship project

```bash
pnpm --dir examples/release_pipeline typecheck
pnpm --dir examples/release_pipeline test
pnpm --dir examples/release_pipeline build:runtimes
```

The runtime builder compiles four host-platform Go capability runtimes, writes manifests with SHA-256 checksums, and packages them into the project's local catalog. The catalog is generated output and is not committed.

## 3. Register the Assemblies locally

```bash
cd examples/release_pipeline
../../bin/neuron provider build
PATH="$PWD/node_modules/.bin:$PWD/../../node_modules/.bin:$PATH" \
  ../../bin/neuron --nore-path ../../bin/nore build
```

The project config declares only the local catalog and the `local` registry. The build installs the four runtime packages from that catalog; it does not require or fall back to a GitHub registry.

The project registers three Assemblies:

| Assembly | Purpose | Network |
| --- | --- | --- |
| `release-gate` | Read the release descriptor, validate metadata and artifact digest declarations, aggregate a manifest digest, inspect the workspace, and record approval | No |
| `release-publish` | Dispatch a detached, retryable deployment simulation | No |
| `upstream-status` | Read public repository metadata from the GitHub REST API | Opt-in |

## 4. Start the project runtime

In the first terminal, still in `examples/release_pipeline`:

```bash
PATH="$PWD/node_modules/.bin:$PWD/../../node_modules/.bin:$PATH" \
  ../../bin/neuron --nore-path ../../bin/nore
```

Leave this foreground process running. In a second terminal, change to the same project directory and run the Assemblies.

## 5. Run the offline release gate

```bash
../../bin/neuron run release-gate --format json
```

The verified result includes:

- `approved: true`
- release ID `neuron-2026.12.07`
- version `1.4.0-rc.1`
- three passing validation checks
- a canonical aggregate manifest digest
- workspace exit code `0`

The digest is calculated from caller-supplied artifact digest declarations. The example validates their SHA-256 shape and aggregates the declarations; it does not read artifact files or verify their bytes.

## 6. Dispatch the simulated publish

```bash
../../bin/neuron run release-publish --params '{"target":"staging"}' --format json
```

The parent Assembly returns a `deployment_dispatched` acknowledgement. Its deploy capability runs detached with retry; the acknowledgement is not the detached child's terminal result. The deploy runtime is simulation-only and performs no external side effect. Its stable idempotency key demonstrates how an at-least-once retry should be correlated by a real deployer.

## 7. Run the optional public REST Assembly

Only run this when network access is available:

```bash
../../bin/neuron run upstream-status --format json
```

The Assembly makes a GET request to the public GitHub endpoint for `neuron-runtime/neuron`, sends a User-Agent header, requires no token, and is restricted to `api.github.com` by the built-in HTTP host allowlist. A successful smoke test returned HTTP 200 and the expected repository identity. Network availability, DNS, and GitHub rate limits can still affect this optional path.

The default `release-gate` and simulated `release-publish` paths are offline.

## 8. Run the full validation suite

From the repository root:

```bash
./scripts/script.sh
```

The script checks Go modules and pnpm packages, builds the CLI and N.O.R.E. from the checkout, registers the flagship project using its local catalog, and exercises the SDK durable restart harness. CI runs this same script; the verified run printed `All modules built and tested successfully.`.

The restart harness uses the dedicated `examples/assembly_sdk_e2e` project. It starts a durable runtime, dispatches a detached execution, forcibly terminates Neuron and N.O.R.E., restarts against the same project store, and retrieves the terminal result by both instance ID and execution ID. The verified result was `completed` with `output: "recovered-once"`, `success: true`, and `exitCode: 0`.

Durable execution is at-least-once. External side effects must be idempotent and keyed by a stable business identifier. Stop the foreground project runtime with Ctrl-C when finished.

## Next steps

- [Flagship project details](../examples/release_pipeline/README.md)
- [Architecture](./ARCHITECTURE.md)
- [Assemblies and capability runtimes](./MODULES.md)
- [Installation](./INSTALLATION.md)
- [CLI reference](../application/README.md)
- [TypeScript SDK](../packages/assembly-sdks/typescript/README.md)
