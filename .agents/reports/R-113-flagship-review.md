# R-113 — Flagship example branch review and implementation boundary

**Date:** 2026-12-07  
**Branch:** `feature/flagship-example-and-runtime-hardening`  
**Base:** `707b937d8c69a6dd3fc6fc74d147cea3da4f7737`  
**Scope:** Review the branch changes, correct statically identifiable defects in the existing draft, and propose the flagship example architecture.  
**Execution boundary:** Per user direction, do not create, build, or execute the flagship example in this task. No project build, TypeScript typecheck, Go test, or runtime smoke test is claimed here.

## 1. Branch delta

The feature branch was two commits ahead of the prior inspected branch at review start. Its additions include:

- ADRs for result casing, archive-only local discovery, and flagship-example boundaries.
- A research/ownership ledger and reports for the SDK, project config, built-in capabilities, local runtime packaging, and CI wiring.
- Local runtime build-controller/archive hardening.
- Assembly result-casing changes and regression tests.
- A draft `examples/release_pipeline` with two TypeScript assemblies and three Go runtime command entrypoints.

The architecture research is useful and should be preserved. The example implementation was not ready to serve as a flagship.

## 2. Defects corrected in this review

### 2.1 Local runtime command entrypoints did not compile or conform to the JSON protocol

The three draft entrypoints had multiple independent defects:

- `os.Stdin.ReadAll()` is not a Go API; use `io.ReadAll(os.Stdin)`.
- `artifacts/main.go` referenced `strings` without importing it, referenced an undefined `ComputeDigest`, constructed a `Failures` field absent from its response struct, and declared an unused local.
- `checks/main.go` declared an unused local.
- `deploy/main.go` referenced undefined `DeploymentID` and `computeSHA256` helpers.
- All three programs decoded a request object directly instead of the JSON runtime envelope `{"params":{...}}`.
- All three emitted raw response objects instead of the required `{"result":{...}}` envelope (or `{"error":"..."}`).
- The artifact runtime returned an array of objects while its TypeScript result contract declared `list(string())`.

**Changes made:** the three entrypoints now use `io.ReadAll`, decode the JSON protocol envelope, emit result/error envelopes, and share the deterministic digest/deployment helpers in `internal/release`. The artifacts entrypoint now returns string artifact references matching the TypeScript result schema. The invalid `// +build ignore` constraints were removed with the entrypoint replacements.

These are source-level corrections only; no Go build or test was run because the example was explicitly not to be built yet.

### 2.2 Detached publish assembly contradicted its own comment and result semantics

The draft described deployment as detached with retry but did not configure either. It also attempted to use `data.release_id` outside the `withParams` callback, where `data` is not in scope. A detached capability's result is not available as a normal parent-execution result.

**Changes made:** `release:deploy` now declares capability-level detached execution and exponential retry configuration. The parent assembly reports a dispatch acknowledgement using its assembly-param expression rather than trying to read the detached child's result.

The child execution's eventual result remains a separate execution concern and must be documented/verified separately.

### 2.3 Approval built-in result schema did not match the value set

The `neuron:core:set` approval capability declared an `approved` result but did not pass an `approved` parameter, so the built-in had no value to return.

**Change made:** the capability input now includes `approved`, populated from the guarded validation result.

### 2.4 Release gate referenced a missing script

The default Assembly attempted to execute `scripts/release-info.sh`, but that script was absent. The command was changed to a bounded `/usr/bin/env printf` invocation that does not depend on an untracked script.

This remains Unix-path-specific because the project policy allowlists `/usr/bin/env`; the eventual README must state supported host assumptions.

### 2.5 Filesystem built-in input did not match its runtime contract

The draft declared `document_path` as the input to `neuron:core:filesystem`, but the built-in requires `path`. The Assembly input may remain named `document_path`; the mapping into the built-in must target `path`.

**Change made:** the capability schema and mapping now use the built-in's actual `path` parameter.

### 2.6 Package scripts referenced files that did not exist

The draft package declared:

- `build:runtimes` → `runtimes/build.sh` (missing);
- `test` → `test/*.test.ts` (missing);
- `build` → the missing runtime script and a second `neuron build --root yaml` target, where no nested YAML project existed.

These scripts made the project appear runnable while pointing at absent implementation. They were removed for now; the package retains only the validly defined `typecheck` script. Reintroduce build/test scripts only alongside their actual build script, tests, catalog generation, and runbook.

## 3. Remaining blockers in the current draft

These are not silently treated as fixed:

1. **No runtime builder:** `examples/release_pipeline/runtimes/build.sh` is absent. There is no code that compiles the three Go entrypoints, writes their `runtime.json` manifests, computes artifact checksums, creates canonical package archives, or places them into the configured local catalog.
2. **No local runtime catalog:** `neuron.config.yaml` points `capabilityRuntimes.localRoots` at `catalog`, but no catalog generation path is committed.
3. **No manifest tests:** the package's prior `test/*.test.ts` target had no corresponding test directory or test files.
4. **No project runbook:** `examples/release_pipeline/README.md` is absent. There is no validated input fixture or precise command sequence.
5. **No public REST API assembly:** the draft has no `neuron:core:http` capability or opt-in public API assembly. It therefore does not satisfy the requested REST API demonstration.
6. **No complete end-to-end wiring:** the existing source does not yet provide a coherent, runnable path from a checked-in release document through validation, artifact handling, approval, and deployment.
7. **Artifact digest semantics are illustrative, not real artifact hashing:** the draft artifacts runtime synthesizes a digest from name/platform/version when the input digest is absent. That must not be presented as a cryptographic digest of an actual file. The final design must either require supplied content digests or hash actual, confined files and clearly define the canonical digest input.
8. **Validation helper is too weak for release semantics:** the current version check is a simple three-numeric-component check, not full SemVer; it should reject leading-zero numeric identifiers and document whether prerelease/build metadata are supported. Artifact validation should require a valid digest if the digest is used for release identity.
9. **Built-in command is host-specific:** `/usr/bin/env` is an absolute path and the current policy is Linux/macOS-oriented. Avoid describing the command example as cross-platform unless the runtime is selected by platform.
10. **HTTP host policy is not configured:** once a public API Assembly is added, `builtins.http.allowedHosts` must explicitly restrict it to `api.github.com`. No credentials or arbitrary user-controlled URL should be introduced.
11. **The draft release-publish capability's local package still needs a manifest/catalog and runtime installation path:** local default registry behavior alone does not build or publish local runtime artifacts.

## 4. Recommended flagship project — proposal, not implemented here

Use a **release engineering / artifact promotion system** as the single flagship scenario. It is more representative than a toy echo project and can demonstrate Neuron's composition model without pretending to be a production deployment platform.

Keep one TypeScript project with multiple named Assemblies. All Assembly definitions use the current workspace TypeScript SDK. The project config may be JSON or YAML, but it must not mix authoring languages inside one project.

### Assemblies

| Assembly | Default | Purpose |
|---|---:|---|
| `release-gate` | Yes | Read a release descriptor, validate it, calculate/verify artifact digests, evaluate policy, and produce a gate decision |
| `release-publish` | No | Consume an approved release, dispatch an idempotent deployment operation with retry/detach, and return a dispatch acknowledgement |
| `upstream-status` | No | Make an explicitly opt-in public REST request to the GitHub public repository API and return HTTP status/body metadata |

The public API assembly must be separate and opt-in. It must not be part of default CI tests or the offline default build/run path. Configure `builtins.http.allowedHosts: ["api.github.com"]`, use a fixed endpoint (or strictly constrained URL), GET only, no token, and bounded timeout/response size.

### Built-in capabilities

Use the actual in-process built-ins to show their distinct responsibilities:

- `neuron:core:filesystem`: read a checked-in release descriptor and list/read confined project artifacts.
- `neuron:core:set`: shape and pass typed data between steps; demonstrate a literal/config value and a result projection.
- `neuron:core:command`: run one committed deterministic validation/inspection script through an explicitly allowlisted interpreter, with project-root confinement, bounded timeout, and bounded output.
- `neuron:core:http`: used only by `upstream-status`, with an explicit host allowlist.

Do not invent a built-in module for hashing or approval. Use a local capability runtime for domain-specific validation/digest work, and let the composition express when it runs.

### Local capability runtimes

Build three independently packaged Go capability runtimes from one Go module using the repository's canonical Go executor SDK and gRPC protocol template:

1. `release:validate` — validate release ID, supported SemVer, artifact list, unique artifact identities, and required digest shape; return structured checks/failures.
2. `release:artifacts` — verify digest inputs and calculate a deterministic aggregate release manifest digest. If it reads files, enforce project-root confinement; never synthesize a file digest from labels.
3. `release:deploy` — deterministic, idempotent deployment simulation keyed by stable business inputs. Clearly label it as a simulation; do not claim to deploy to a real provider.

Package each runtime separately in the local catalog, with its own `runtime.json`, content checksums, canonical archive, and immutable version. The project must set only `localRoots` and `defaultRegistries: ["local"]`; it must not configure or require GitHub registry.

### TypeScript SDK features worth demonstrating

- Typed Assembly params/results and explicit result mappings.
- Typed capability contracts and schema-builder rules (required/optional/nullable, enum/min constraints).
- Sequential composition, `.bind([...])` fan-out, fan-in, and guarded binds.
- `connect()` with an explicit typed mapping where it improves readability; do not add it just to tick a box.
- Assembly-param, capability-result, and literal result sources.
- Capability-level `runtimeConfig` for bounded timeout, retry policy, and detached execution.
- Multi-Assembly registration and selecting a non-default Assembly by name.
- Explicit local runtime requirement versions and local-only registry resolution.

Do not claim TypeScript SDK support for signal/timer authoring or variables until the SDK exposes and tests those authoring APIs. Do not claim project config `runtime.execution.mode/timeout` changes execution semantics; the current evidence says those keys are inert. Durability is a deployment setting via `NEURON_EXECUTION_DURABILITY=durable`.

### Test strategy

Separate deterministic/offline checks from network and manual durability demonstrations:

1. `typecheck`: TypeScript typecheck of all Assembly source and tests.
2. `test`: SDK manifest assertions only; no runtime, local catalog, shell, or network required.
3. `build`: build local Go runtimes, package/checksum them, then run `neuron build` using only the local registry.
4. Runtime smoke: execute default gate and publish simulation with a local CLI built from the same tree.
5. Optional REST smoke: run `upstream-status` explicitly, outside CI, and document expected rate-limit/network failure behavior.
6. Durability runbook: detached publish + forced restart + instance-scoped result lookup; state at-least-once semantics and idempotency requirements.

CI must never invoke the public API Assembly. It must prove the default build and tests work with network access disabled after dependencies are available.

## 5. Files changed in this review

- `examples/release_pipeline/runtimes/cmd/artifacts/main.go`
- `examples/release_pipeline/runtimes/cmd/checks/main.go`
- `examples/release_pipeline/runtimes/cmd/deploy/main.go`
- `examples/release_pipeline/assemblies/release-gate.ts`
- `examples/release_pipeline/assemblies/release-publish.ts`
- `examples/release_pipeline/package.json`

## 6. Verification status

No build or execution was performed, intentionally, in accordance with the user's instruction not to create/build the flagship example yet. The fixes above are static corrections based on repository source and protocol contracts. The branch still requires the remaining blockers in section 3 to be resolved before the example can be called complete.
