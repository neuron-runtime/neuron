# R-114 — Flagship architecture implementation and verification

**Date:** 2026-12-07  
**Branch:** `feature/flagship-example-and-runtime-hardening`  
**Base reviewed:** `4476831162e0e15d7ea5f312b4f6f723db220653`  
**Status:** flagship implementation, live integration, and full development-script validation verified.

## Implemented

### Project shape
- Three named TypeScript Assemblies are registered in one project: default `release-gate`, optional `release-publish`, and opt-in `upstream-status`.
- Runtime resolution is local-only through `capabilityRuntimes.localRoots: ["catalog"]` and `defaultRegistries: ["local"]`. No GitHub registry is configured.
- The public HTTP Assembly is separately registered and constrained by `builtins.http.allowedHosts: ["api.github.com"]`; its response limit is narrowed to 256 KiB.

### Runtime packaging and contracts
- Added a standalone Go runtime module and builder that compiles four JSON-protocol executables for the current host platform, generates `runtime.json` manifests with artifact SHA-256 checksums, and creates canonical package archives in the local catalog.
- Runtime capabilities are `release:validate`, `release:artifacts`, `release:deploy`, and `release:project-config`.
- Validation uses SemVer 2.0.0, rejects duplicate name/platform identities, and requires SHA-256 digest declarations.
- Artifact aggregation hashes a canonical manifest of caller-supplied digest declarations. It does not claim to hash artifact bytes.
- The deploy runtime returns a stable idempotency key and an explicit `simulation: true` receipt; it performs no real deployment.

### Assembly SDK coverage
- `release-gate` demonstrates filesystem, command, and set built-ins; local validation/artifact runtimes; sibling fan-out; a guarded approval bind; typed result contracts; and typed `connect()` mapping.
- Live execution exposed unsupported multi-source fan-in in the approval capability. Its inputs now depend on the validation branch only; the aggregate artifact digest remains in the Assembly result.
- `release-publish` reads the fixture, aggregates its artifact manifest, uses a typed `connect()` mapping into the deploy runtime, and declares detached execution with exponential retry. Its parent result is a dispatch acknowledgement, not the detached child's completion result.
- `upstream-status` binds the local request-policy runtime into the HTTP built-in. The local runtime supplies a fixed public GitHub repository GET with a User-Agent header; it requires no token and is not invoked by the default offline path.

## Live verification

GitHub Actions run [47878158533](https://github.com/neuron-runtime/neuron/actions/runs/47878158533) completed successfully on the feature branch. The run verified:

- TypeScript SDK tests: 148 passed; SDK typecheck passed.
- Flagship TypeScript typecheck and manifest contract tests passed.
- All four local Go runtimes packaged successfully and installed from the local catalog; local-only Assembly registration passed.
- Actual `release-gate` execution returned `approved: true`, release ID `neuron-2026.12.07`, three successful validation checks, an aggregate digest, and workspace exit code 0.
- Actual `release-publish` execution returned `deployment_dispatched` for `staging`.
- Actual opt-in `upstream-status` execution returned HTTP 200 and repository identity `neuron-runtime/neuron`.
- The durable restart harness dispatched `sdk-durable-work`, forcibly terminated the Neuron and N.O.R.E. runtime processes, restarted with `NEURON_EXECUTION_DURABILITY=durable` against the same project store, and retrieved the result by both instance and execution IDs. The terminal result was `completed`, with `output: "recovered-once"`, `success: true`, and `exitCode: 0`.
- Go workspace tests, Go vet, standalone module integrity, and the release build matrix passed.

A preceding run exposed a timing flaw in `TestGetExecutionResultReturnsCompletedResult`: it queried immediately after asynchronous dispatch and intermittently received the expected pending 409. The test now polls the result endpoint for up to five seconds until terminal completion. The subsequent run above passed the Go workspace job.

## CI and full validation script

The CI workflow now runs the offline gate, simulated publish, opt-in public REST request, and forced-restart durability test as separate checks.

The root `scripts/script.sh` previously attempted to run `neuron build` from the `assembly_sdk_e2e` package before building the CLI binary. The script now defers that package's build to its CLI integration phase, builds its local runtime catalog, registers its Assemblies with the CLI built from this checkout, stops the background build daemon after each project registration, and runs the durable restart harness. CI invokes the full script as a required step.

CI run [47880571884](https://github.com/neuron-runtime/neuron/actions/runs/47880571884) passed all four jobs. Its full validation step completed with `All modules built and tested successfully.`; the embedded durable restart test again returned a completed result with `output: "recovered-once"`, `success: true`, and `exitCode: 0`.

## Documentation consolidation

T-205 is complete. The root README now points to the release-pipeline flagship; `docs/GETTING_STARTED.md` walks through local tool builds, local runtime packaging, local-only registration, the offline gate, simulated publish, optional REST, and full validation. Installation, architecture, CLI, and examples documentation no longer point to the obsolete hello/ecommerce example directories. The focused example inventory now describes only maintained test harnesses and the capability-runtime reference.

A content scan of `README.md`, `docs/GETTING_STARTED.md`, `docs/INSTALLATION.md`, `docs/ARCHITECTURE.md`, `application/README.md`, and `examples/README.md` found no references to `examples/hello`, `examples/ecommerce_order`, or `examples/ecommerce_order_ts`. The Getting Started commands correspond to the successful full validation and live smoke paths in CI run 47880571884.

## Obsolete example removal

T-206 is complete. Removed all tracked files from `examples/hello`, `examples/ecommerce_order`, and `examples/ecommerce_order_ts`. The pnpm lockfile was regenerated by pnpm 10.33.0 in GitHub Actions and committed from the generated output; the old workspace importers are absent. The obsolete ecommerce TypeScript CI check was removed, and a recursive tree check confirms all three directories are gone.

CI run [47883145913](https://github.com/neuron-runtime/neuron/actions/runs/47883145913) passed all four jobs after the cleanup. Its `pnpm install --frozen-lockfile` step reported that the lockfile was up to date; the full development validation script and all live Assembly/durability checks also passed.

## Remaining work and boundaries

1. T-208: complete independent review with file/line evidence.
5. The shell runtime builder assumes Bash, `tar`, `install`, and `sha256sum` or `shasum`; the command built-in uses the Unix absolute path `/usr/bin/env`.
6. Fixture SHA-256 values are illustrative declarations. The runtime validates their shape and aggregates them; it does not verify artifact file bytes.

The durable execution contract remains at-least-once. External side effects require stable idempotency keys.
