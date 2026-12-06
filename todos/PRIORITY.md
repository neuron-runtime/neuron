# Priority: TypeScript Assembly SDK / local Runtime end-to-end findings

**Test date:** 2026-12-06  
**Target branch:** `fix/sdk-runtime-durability-hardening` (non-default working branch; not `main`)  
**Inspected base commit:** `4d7241eb08f9c97e0e38d5c742ebd185debae661`  
**Execution environment:** Vercel Sandbox, repository checkout from the target branch

## Executive result

The current TypeScript Assembly SDK source, multi-Assembly compilation, local process Capability Runtime installation and invocation, built-in capability composition, and durable recovery all executed successfully in a Vercel Sandbox. The test uncovered and fixed four product defects and one stale CLI documentation contract. Their regression tests and the example project are committed on this branch.

GitHub registry resolution was deliberately not attempted. The project sets `defaultRegistries: ["local"]` and points `localRoots` at the repository's local capability-runtime catalog. The external registry therefore cannot be mistaken for a passing test.

## Exact test project

Added `examples/assembly_sdk_e2e/`. It declares three Assemblies, all authored in TypeScript with `@neuronruntime/sdk`:

| Assembly | Coverage |
| --- | --- |
| `sdk-local-echo` | External local process Capability Runtime `example:echo@1.0.0`; JSON protocol; Assembly-to-runtime input/result mapping |
| `sdk-core-pipeline` | Two connected built-in `neuron:core:set` capabilities; camelCase typed ports; capability binding and result mapping |
| `sdk-durable-work` | Multi-capability Assembly with a bounded 25-second built-in command for restart/recovery testing |

The project dependency is `"@neuronruntime/sdk": "workspace:*"`; the lockfile resolves it to `link:../../packages/assembly-sdks/typescript`. This links the current checked-out source directly. It does **not** install the published npm package. The package's current `package.json` still reports version `0.1.0`; that metadata label is not the dependency used by this test. A future SDK release should bump package metadata deliberately rather than silently changing it as part of this E2E test.

The project uses the existing Go echo runtime example. `neuron.config.json` configures only the local root and local default registry. All three Assembly definitions are TypeScript; the JSON project config is runtime/build configuration, not an alternative Assembly authoring format.

## Verification performed

### TypeScript SDK and project

| Command | Result |
| --- | --- |
| `pnpm install --frozen-lockfile` | Passed |
| `pnpm --filter @neuronruntime/sdk typecheck` | Passed |
| `pnpm --filter @neuronruntime/sdk test` | Passed: 10 test files, 148 tests |
| `pnpm --filter @neuronruntime/sdk build` | Passed: ESM and declaration files generated |
| `cd examples/assembly_sdk_e2e && pnpm typecheck` | Passed |

### Local Capability Runtime

The local runtime build creates both a native process binary and a WASI module from `examples/capability-runtimes/echo`. After the packaging fixes below, the native process directory, its canonical package archive, and the WASI directory all passed `neuron capability-runtime verify`.

The project build installed the process runtime from the configured local root and registered all three Assemblies. No GitHub registry was configured or contacted.

Successful execution examples:

- Assembly process-runtime invocation returned `echoed: "local-runtime-after-restart"`, `protocol: "neuron/capability-runtime-v1-json"`, `runtimeType: "example:echo"`, and `runtimeVersion: "1.0.0"`.
- Direct local runtime invocation with `neuron run -c example:echo@1.0.0` returned the same JSON protocol and runtime identity, without going through the Assembly engine.
- The core pipeline returned `orderId: "ord-camel-fixed"`, `state: "recorded"`, and `amountCents: 7250`. The original fixture input `{"orderId":"ord-e2e-1","totalCents":4250}` also completed with the expected values.

The active E2E execution exercised the **process** provider. The WASI artifact was built and verified, but this test did not execute a WASI capability at runtime.

### Durability

The project runtime was started with `NEURON_EXECUTION_DURABILITY=durable` and SQLite storage. A detached `sdk-durable-work` execution was started, then both the N.O.R.E. project-runtime process and its Neuron parent were forcibly terminated while the command was in flight. The runtime was restarted from the same project directory and storage path.

The recovered execution completed with:

- `execution_id`: `exec_01a24bd4eac56dff4887c7396a99c8fdf3df`
- `instance_id`: `inst_01a24bd4eac4efa2ccc072940411171a2e4a`
- terminal status: `completed`
- result output: `recovered-once`
- `success`: `true`
- `exitCode`: `0`
- a fresh attempt ID after restart

An immediate result lookup after restart correctly returned HTTP 409 while the execution was still running; a subsequent lookup returned the terminal result. The command was invoked again after recovery. This confirms the documented **at-least-once** recovery behavior, not exactly-once side-effect execution. Capability implementations that perform external side effects must be idempotent.

### Go regression suites

The following focused package suites passed in the sandbox:

```bash
cd application
go test ./capabilityruntime/... ./internal/cli/run ./internal/runtimectl

cd ../nore
go test ./internal/execution/... ./internal/instance/...
```

These cover local registry packaging/install, the detached CLI renderer, runtime-controller installation, scheduler validation, execution/reconciliation, and instance recovery paths. This was a focused suite run, not a claim that every package in the repository or the full repository CI workflow was executed.

## Defects found and fixes applied

### P0 — Local example manifests did not include required platform checksums

**Observed:** `neuron capability-runtime verify` rejected both generated example packages as an invalid capability-runtime manifest. The generated `runtime.json` declared platform artifacts without their required `sha256`.

**Fix:** `examples/capability-runtimes/build.sh` now computes SHA-256 for the native and WASI payloads and writes each digest into the corresponding platform entry.

### P0 — Example archive packaging conflicted with hardened archive extraction

**Observed:** The original `tar ... .` archive included a leading `./` directory member. The hardened archive reader rejected that shape. Rebuilding could also leave an old archive in the package directory, risking accidental inclusion in a later archive.

**Fix:** The builder removes prior archive files before packaging and includes only the explicit root members (`runtime.json` and the relevant binary). The generated archive has the canonical root-level package structure.

### P0 — Local registry used the platform binary digest for a package archive

**Observed:** The local registry preferred the canonical `.tar.gz` package but populated `Artifact.SHA256` from `platform.SHA256`. That value identifies the extracted platform binary, while the installer verifies the downloaded archive bytes. The mismatch made local archive installation fail even when the package contents were otherwise valid.

**Fix:** `application/capabilityruntime/source/local/registry.go` now computes the digest of the archive file when the selected payload is an archive. For a raw platform artifact, it continues to use the manifest's platform digest. The API returns digest-read errors, and `application/internal/runtimectl/build.go` propagates them with package context.

**Regression test:** `TestPackageArchiveUsesArchiveChecksum` proves that the archive digest differs from the inner binary digest and that the local registry returns the archive digest.

### P0 — CamelCase TypeScript ports failed N.O.R.E. entry-param validation

**Observed:** `Instance.Execute` canonicalizes incoming request keys to snake_case, but `scheduler.validateInput` looked up declared port names without the same normalization. A TypeScript port such as `orderId` therefore appeared missing after the input had become `order_id`.

**Fix:** `nore/internal/execution/scheduler/validation.go` now applies `core.CamelToSnake` to each declared port name before lookup.

**Regression test:** `TestValidateInputCamelCasePortUsesCanonicalSnakeCaseKey` covers camelCase port declarations with canonical snake_case input. The real multi-capability TypeScript pipeline passed with camelCase Assembly inputs after this fix.

### P1 — Detached CLI execution printed JSON null instead of its handle

**Observed:** `neuron run --detach --json` used the synchronous Assembly result renderer. A detached response has no final result map yet, so the CLI serialized the nil result as JSON `null` and discarded the execution and instance IDs.

**Fix:** `application/internal/cli/run/run.go` now has a dedicated detached renderer. It returns `execution_id`, `instance_id`, and `status` in JSON or text, and fails clearly if either identifier is missing.

**Regression tests:** `TestOutputDetachedResultJSONIncludesExecutionHandle` and `TestOutputDetachedResultRejectsMissingIdentifiers`.

### P1 — The result command documentation omitted the required instance ID

**Observed:** The CLI result API requires both the owning instance ID and execution ID, but `application/README.md` documented only `neuron result <execution-id>`.

**Fix:** The CLI reference now documents `neuron result <instance-id> <execution-id>` and explains that the instance ID is part of the result authorization boundary. The E2E guide uses the same command.

### Test-harness corrections (not product defects)

- The TypeScript schema builders in this source tree treat fields as required by default; the initial example incorrectly used a non-existent `.required()` method. The harness now uses the SDK's current schema API.
- The built-in `neuron:core:command` policy caps its timeout at 60 seconds. The initial 2-minute test parameter was rejected; the fixture now declares `60s` while retaining its 25-second operation.
- The local runtime builder has a fixed catalog output under `examples/capability-runtimes/catalog`; the example config points to that path instead of assuming the builder accepts a custom output directory.

## Remaining boundaries and follow-up priorities

1. **GitHub registry remains unverified by design.** The user's constraint was to test only the local capability Runtime because GitHub registry support is not available for this run. Do not infer GitHub registry health from these results.
2. **WASI execution remains unverified.** Both WASI artifact creation and manifest verification passed, but the end-to-end invocation used the local process provider.
3. **Extend casing tests beyond top-level fields.** The new regression covers camelCase ports at the scheduler boundary and the multi-Assembly E2E. Add nested object, array item, and mixed-case mapping cases so manifest/param normalization stays consistent through deeper schemas.
4. **Keep durability claims at-least-once.** The restart test confirms redispatch. It does not establish exactly-once execution; downstream side effects need idempotency based on stable logical operation/delivery identity.
5. **Keep archive and raw-payload checksum semantics separate.** Add tests for repeated catalog builds, raw binary downloads, and archive extraction to protect both paths.
6. **Resolve SDK package version metadata as a release task.** The example intentionally links the current workspace source. The SDK package metadata still says `0.1.0`; bump and tag a later source version as part of an intentional release, not as a substitute for workspace-source testing.

## Changed files

- `examples/assembly_sdk_e2e/**` — dedicated three-Assembly TypeScript E2E fixture and runbook
- `pnpm-lock.yaml` — workspace importer linked to the current SDK source
- `examples/capability-runtimes/build.sh` — checksummed, canonical local package archives
- `application/capabilityruntime/source/local/registry.go` and `registry_test.go` — archive checksum resolution and regression test
- `application/internal/runtimectl/build.go` — propagate package digest errors
- `nore/internal/execution/scheduler/validation.go` and `validation_test.go` — camelCase port normalization
- `application/internal/cli/run/run.go` and `run_test.go` — detached execution handle output
- `application/README.md` — correct instance-scoped result lookup documentation
