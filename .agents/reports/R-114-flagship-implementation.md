# R-114 — Flagship architecture implementation progress

**Date:** 2026-12-07  
**Branch:** `feature/flagship-example-and-runtime-hardening`  
**Base reviewed:** `4476831162e0e15d7ea5f312b4f6f723db220653`  
**Status:** implementation committed incrementally; build and execution verification remain outstanding.

## Implemented

### Project shape
- Three named TypeScript Assemblies are registered in `neuron.config.yaml`: default `release-gate`, optional `release-publish`, and opt-in `upstream-status`.
- The project config uses only `capabilityRuntimes.localRoots: ["catalog"]` and `defaultRegistries: ["local"]`. No GitHub registry is configured.
- The public HTTP Assembly is separately registered and constrained by `builtins.http.allowedHosts: ["api.github.com"]`; the HTTP response limit is narrowed to 256 KiB.

### Runtime packaging and contracts
- Added `runtimes/build.sh`, which compiles four Go stdio-JSON executables for the current host platform, generates per-runtime `runtime.json` manifests with artifact SHA-256 checksums, and creates canonical package archives in the local catalog.
- The runtime package names and capabilities are `release:validate`, `release:artifacts`, `release:deploy`, and `release:project-config`.
- Added runtime documentation and ignored generated catalog output.
- Reworked validation to use a SemVer 2.0.0 pattern, reject duplicate name/platform identities, and require SHA-256 digest declarations.
- Removed synthetic artifact digests. The artifact runtime now validates caller-supplied digest declarations and computes only a canonical aggregate manifest digest. It explicitly does not claim to hash artifact bytes.
- The deploy runtime returns a stable idempotency key and an explicit `simulation: true` receipt; it performs no real deployment.

### Assembly SDK coverage
- `release-gate` demonstrates filesystem, command, and set built-ins; local validation/artifact runtimes; fan-out; and a guarded approval bind.
- `release-publish` reads the fixture, aggregates its artifact manifest, uses a typed `connect()` mapping into the deploy runtime, and declares detached execution with exponential retry.
- Parent publish result is deliberately a dispatch acknowledgement. Detached child completion/result is not represented as a synchronous parent result.
- `upstream-status` binds a no-input local request-policy runtime into the HTTP built-in. The local runtime supplies a fixed public GitHub repository GET with a User-Agent header; it requires no token and is not invoked by the default test path.
- A root capability's literal `.withParams()` values are not represented as dependency bindings by the current SDK manifest. The design therefore uses a zero-input `release:project-config` local source capability and explicit result bindings into filesystem and HTTP built-ins rather than relying on unsupported root literal inputs.
- Added fixture-driven manifest tests and a complete project runbook.

## Validation and CI wiring

- Extended `scripts/script.sh` to format/vet/test/build the standalone Go runtime module, run the example package typecheck/manifest tests/local runtime packaging, build the CLI from this checkout, register the example against the generated local catalog.
- Extended `.github/workflows/ci.yml` to run standalone Go runtime checks, module-integrity checks, TypeScript typecheck/manifest tests, local runtime packaging, and a local-only `neuron build`. The REST Assembly is never invoked in CI; live Assembly execution requires a running project runtime and is documented as a manual step.
- CI is currently pending for the latest branch commit; it has not yet provided a passing result.

## Verification boundary

CI has executed a substantial part of the validation sequence on the latest architecture before the N.O.R.E. bootstrap fix: SDK build, SDK tests (148 tests), SDK typecheck, flagship TypeScript typecheck, flagship manifest assertions, and packaging of all four local Go runtimes passed. `neuron build` installed all four runtimes from the local catalog, then failed because CI had not supplied a N.O.R.E. runtime binary. The workflow and full validation script now build N.O.R.E. and pass it through `--nore-path`. The next CI attempt also showed the SDK CLI is not placed on PATH by pnpm in this invocation; CI and the script now provide an explicit `neuron-sdk` shim that executes the built SDK CLI entrypoint. With that shim and the N.O.R.E. path, registration advanced until provider resolution reported that the first-party `process` provider was not bootstrapped. CI and the script now run `neuron provider build` before Assembly registration.

Go vet passed on the latest full CI attempt, and module integrity passed. The Go test/build job was canceled before completion when the SDK registration job failed at provider bootstrap. The installer test helper/type issues are fixed. The current workflow rerun after adding provider bootstrap is pending. No complete current-commit pass is confirmed yet. Full Go test/build, final CLI build/registration after provider bootstrap, live Assembly execution, REST request, and durability restart verification remain unconfirmed.

Before T-204 can be marked done, run at minimum:

```bash
cd examples/release_pipeline
pnpm typecheck
pnpm test
GOWORK=off go -C runtimes vet ./...
GOWORK=off go -C runtimes test ./...
pnpm build:runtimes
neuron --nore-path /path/to/nore build
neuron run release-gate
```

Start the project runtime with `neuron` in one terminal before invoking `neuron run release-gate` or `neuron run release-publish` in another. Run `upstream-status` separately with network access. Verify detached child result lookup and forced-restart recovery in a durable runtime deployment; do not infer those from the Assembly declaration alone.

## Open review items

1. TypeScript typecheck and manifest assertions passed on the latest architecture. The current CI rerun must confirm Go tests, final local runtime registration with the supplied N.O.R.E. binary, and module integrity.
2. The shell builder assumes Bash, `tar`, `install`, and either `sha256sum` or `shasum`; the command built-in additionally assumes `/usr/bin/env`.
3. The four local runtimes currently implement the documented one-shot JSON protocol directly; they do not use the Go executor SDK or advertise gRPC/suspend support.
4. The checked-in fixture digests are shape-valid illustrative values, not checksums verified against actual binary artifacts.
5. Documentation-wide consolidation/removal of obsolete example references and removal of legacy example directories remain separate T-205/T-206 work.

T-204 remains in progress until the required commands have actually been run and any resulting failures fixed.
