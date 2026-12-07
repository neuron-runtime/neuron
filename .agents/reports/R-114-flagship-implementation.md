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

CI has executed part of the validation sequence on an earlier implementation commit: SDK build, SDK tests (148 tests), SDK typecheck, and flagship TypeScript typecheck passed. The flagship manifest assertion then failed because a root capability's literal params were not represented in the SDK manifest. The architecture was revised to use a zero-input `release:project-config` source capability with explicit result bindings. A later CI attempt exposed formatting/YAML issues; the new runtime file was formatted and the workflow/script files were rewritten cleanly. The latest CI run for the current branch is pending.

No complete current-commit pass is confirmed yet. Go vet/test, local runtime packaging, CLI build, `neuron build`, live Assembly execution, REST request, and durability restart verification remain unconfirmed. GitHub content reads and partial earlier CI successes do not substitute for a complete current-commit validation.

Before T-204 can be marked done, run at minimum:

```bash
cd examples/release_pipeline
pnpm typecheck
pnpm test
GOWORK=off go -C runtimes vet ./...
GOWORK=off go -C runtimes test ./...
pnpm build:runtimes
neuron build
neuron run release-gate
```

Start the project runtime with `neuron` in one terminal before invoking `neuron run release-gate` or `neuron run release-publish` in another. Run `upstream-status` separately with network access. Verify detached child result lookup and forced-restart recovery in a durable runtime deployment; do not infer those from the Assembly declaration alone.

## Open review items

1. The latest architecture revision has not yet completed CI. Earlier TypeScript typecheck passed, but the new project-config bindings and manifest assertions need the current run to confirm compatibility.
2. The shell builder assumes Bash, `tar`, `install`, and either `sha256sum` or `shasum`; the command built-in additionally assumes `/usr/bin/env`.
3. The four local runtimes currently implement the documented one-shot JSON protocol directly; they do not use the Go executor SDK or advertise gRPC/suspend support.
4. The checked-in fixture digests are shape-valid illustrative values, not checksums verified against actual binary artifacts.
5. Documentation-wide consolidation/removal of obsolete example references and removal of legacy example directories remain separate T-205/T-206 work.

T-204 remains in progress until the required commands have actually been run and any resulting failures fixed.
