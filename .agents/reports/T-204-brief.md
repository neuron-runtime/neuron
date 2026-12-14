# T-204 implementation brief — `examples/release_pipeline`

Coordinator-authored, evidence-verified. ADR-003 (including its Coordinator amendment) is the
architectural decision; this brief is the concrete implementation contract. Where this brief and
ADR-003 disagree, this brief wins and the coder must say so in the report.

## Objective

One flagship example that teaches Neuron end to end, replacing `examples/hello`,
`examples/ecommerce_order`, `examples/ecommerce_order_ts`. It must be hermetic (no network) except
for one explicitly opt-in assembly, and it must pass `scripts/script.sh`.

## Layout (exact)

```text
examples/release_pipeline/
  README.md                     overview, quickstart, honest-claims section
  neuron.config.yaml            TypeScript project: release-gate, release-publish
  package.json                  name "release_pipeline", private, SDK workspace:*
  tsconfig.json                 ES2022/ESNext, strict, noEmit
  assemblies/
    release-gate.ts             default assembly (offline)
    release-publish.ts          detached publish (offline)
  runtimes/
    go.mod  go.sum
    build.sh                    builds 3 binaries + runtime.json + canonical archives
    cmd/checks/main.go          release:checks
    cmd/artifacts/main.go       release:artifacts
    cmd/deploy/main.go          release:deploy
    internal/release/release.go shared pure helpers (document parsing, digests, receipts)
  fixtures/
    release.json                valid release document
    release-invalid.json        document with a duplicate artifact + bad semver
  scripts/
    release-info.sh             command-capability payload (deterministic, no network)
  test/manifest.test.ts         tsx --test assertions over toManifest()
  docs/
    assemblies.md               one section per assembly
    runtimes.md                 one section per local runtime contract
  yaml/                         SEPARATE project, lang: yaml
    neuron.config.yaml
    assemblies/upstream-status/assembly.yaml
    capabilities/fetch-upstream.yaml
    capabilities/format-status.yaml
    README.md
  catalog/                      gitignored build output (runtimes/build.sh)
```

`catalog/` must be added to `.gitignore` (the existing entry covers only
`examples/capability-runtimes/catalog/`).

## Why `yaml/` is a separate project (verified)

`application/internal/cli/build/build.go:129-171` resolves **one** project language
(`language.Resolve(opts.Lang, cfg.Lang, root)`) and builds every declared entry with that
language's builder (`application/build/build.go:81`). `resolveAssemblyEntry`
(`build.go:269-281`) only stats the entry; it does not dispatch per entry. A TS project therefore
cannot build a `.yaml` assembly. `neuron build --root yaml` is a real flag
(`build.go:93`) that redirects config discovery (`application/internal/cli/cli.go:122-131`).

## Local capability runtimes (Go executor SDK, gRPC)

- Author all three with `capabilityruntime.Serve(capabilityruntime.Handler{...})` from
  `github.com/neuron-runtime/neuron/packages/executor-sdks/golang`.
- Declare `runtime.protocol: "neuron/capability-runtime-v1"` in `runtime.json`. `Serve` selects gRPC
  when `NEURON_CAPABILITY_RUNTIME_SOCKET` is set, which the process backend always sets.
- The protocol carries **no capability name**: one package = one capability type. Do not multiplex
  three capabilities into one binary. Three `cmd/` packages, three `runtime.json`, three archives.
- `go.mod`: module `github.com/neuron-runtime/neuron/examples/release_pipeline/runtimes`, with
  `replace github.com/neuron-runtime/neuron/packages/executor-sdks/golang => ../../../packages/executor-sdks/golang`
  and `replace github.com/neuron-runtime/neuron/shared => ../../../shared`. Copy the require block
  and `go.sum` from `application/internal/cli/newcmd/templates/go/`.
- Build with `GOWORK=off`. `go mod tidy` must be a no-op afterwards.
- `runtime.json` must satisfy `shared/types/capabilityruntime/manifest.go`: `apiVersion:
  neuron/v1`, `kind: CapabilityRuntime`, `metadata.name` containing `:` (e.g. `release:checks`),
  `metadata.version: 1.0.0`, `runtime.type: process`, `runtime.entrypoint`, `capabilities`,
  `platforms[GOOS-GOARCH] = {artifact, sha256}`.
- `build.sh` writes into `catalog/release/<name>/1.0.0/`: binary, `runtime.json` with the real
  SHA-256, and a canonical `PackageArchiveName` archive containing `runtime.json` + binary at the
  archive root. Delete a stale archive before writing. Pattern to copy:
  `examples/capability-runtimes/build.sh` (verified working).

### Runtime contracts (must be implemented exactly; docs quote these)

`release:checks` — params `{document: string}` (JSON text). Result:
`{release_id, version, passed, checks:[{name, passed, detail}], failures:[string]}`.
Validates: document parses; `release_id` and `version` non-empty; `version` matches
`^\d+\.\d+\.\d+`; `artifacts` non-empty; artifact names unique; each artifact has non-empty
`name` and `platform`. Deterministic; no I/O; no network.

`release:artifacts` — params `{release_id, version}`. Result:
`{release_id, artifacts:[{name, platform, digest}], manifest_digest}` where each `digest` is
`sha256:<hex>` of `<release_id>/<version>/<name>/<platform>` and `manifest_digest` is
`sha256:<hex>` over the newline-joined sorted `name/platform/digest` lines. Pure and idempotent.

`release:deploy` — params `{release_id, artifact_digest, target}`. Result:
`{deployment_id, release_id, target, status:"scheduled", steps:[string]}` where `deployment_id`
is `sha256:<hex>` of `<release_id>/<target>/<artifact_digest>`. Pure and idempotent: the same
inputs always produce the same `deployment_id`, so at-least-once redelivery is safe.

Controlled failures: return an `error` from `Handler.Execute` for invalid params; never panic.

## `neuron.config.yaml` (TypeScript project)

Only effective keys, no inert claims:

```yaml
name: release-pipeline
version: "1.0.0"
lang: typescript
assemblies:
  - name: release-gate
    entry: assemblies/release-gate.ts
    default: true
  - name: release-publish
    entry: assemblies/release-publish.ts
capabilityRuntimes:
  localRoots: ["catalog"]
  defaultRegistries: ["local"]
runtime:
  workers:
    max: 4
builtins:
  filesystem:
    roots: ["fixtures"]
  command:
    allowedExecutables: ["/usr/bin/env"]
  limits:
    maxFileReadBytes: 1048576
    maxCommandOutputBytes: 65536
    defaultTimeout: "20s"
```

- `capabilityRuntimes.localRoots` / `defaultRegistries` are the capability-runtime surface
  (`application/config/config.go:59,267-286`). Do **not** use `providers.*` (that is provider
  artifacts) and do not claim it configures runtimes.
- Project-level `runtime.execution.mode` / `timeout` are inert (`application/config/config.go`,
  R-102). Do not set them or document them as behavioural.
- `workers.max` is effective (`application/internal/cli/cli.go:268`,
  `nore/cmd/nore/main.go:241,642`). `workers.min` is inert — omit.
- Do not set `inspector.*` (inert) or `storage.*` (denied in project config,
  `application/config/validate.go`).

## `release-gate` assembly (TypeScript, default, offline)

1. `neuron:core:filesystem` capability `read-release` — params
   `{operation: "read", path: <assembly param path>}`; result used as `content`.
2. `release:checks` capability `check-release` — params `{document: read.result.content}`.
3. Fan-out from `check-release`:
   - `release:artifacts` capability `build-artifacts` — params
     `{release_id: check.result.release_id, version: check.result.version}`.
   - `neuron:core:command` capability `collect-info` — params
     `{command: "/usr/bin/env", args: ["sh", "scripts/release-info.sh"], failOnNonZeroExit: true}`.
4. Fan-in + guard: `neuron:core:set` capability `record-approval` with params
   `{release_id, version, checks: check.result.checks, artifact_digest: build.result.manifest_digest}`
   and `.bind(target, {when: check.result.passed, message: "release checks failed"})`.
   Document it as the side-effect boundary that must not run for a failing release.
5. `result.fields`: `release_id`, `version`, `approved` (from `check.result.passed`),
   `artifact_digest` (from `build.result.manifest_digest`), `check_count`
   (from `check.result.checks` — if the schema cannot express a length, use
   `document` from `read.result.content` instead and adjust docs), `command_exit_code`
   (from `collect-info.result.exit_code`).

Never read `record-approval.result` in `result.fields`: a guarded step must be able to fail without
the assembly result depending on its payload.

Params schema: `{document_path: string()}`.

## `release-publish` assembly (TypeScript, offline)

1. `release:artifacts` capability `build-artifacts` — params from assembly params
   `{release_id, version}`.
2. `connect` from artifacts → deploy:
   `connect<BuildArtifactsResult, DeployParams>((source) => ({ release_id: source.result.release_id, artifact_digest: source.result.manifest_digest, target: "staging" }))`.
3. `release:deploy` capability `deploy-release`:
   `.runtime({name:"release:deploy", version:"1.0.0", registry:"local", runtimeConfig:{
   execution:{mode:"detach", timeout:"10s"},
   retry:{policy:"exponential", maxAttempts:3, initialBackoff:"250ms", maxBackoff:"2s"}}})`.
4. `result.fields`: `release_id` (assemblyParams), `status` (literal `"dispatched"`).

Rules for this assembly:
- Never reference `deploy-release.result`: a detached capability's result is unavailable to the
  parent (`nore/internal/planner/detach.go:61-68,171`).
- `status: "dispatched"` is the only honest claim. `"deployed"` is false; the parent does not
  observe completion.
- Retry applies to transient failures; the runtime is idempotent by `deployment_id`, which is what
  makes at-least-once redelivery safe. Say that, not "exactly once".

## YAML project (`yaml/`)

`neuron.config.yaml`: `name: release-pipeline-upstream`, `version: "1.0.0"`, `lang: yaml`, one
assembly `upstream-status` at `assemblies/upstream-status/assembly.yaml` (not `default`, though it is
the only one — document that it is opt-in), plus:

```yaml
builtins:
  http:
    allowedHosts: ["api.github.com"]
  limits:
    maxHTTPResponseBytes: 262144
    defaultTimeout: "20s"
```

Assembly: `apiVersion: neuron/v1`, `kind: Assembly`, capability `neuron:core:http` with params
`url: https://api.github.com/repos/neuron-runtime/neuron`, `method: GET`,
`headers: {"User-Agent": "neuron-release-pipeline/1.0.0"}`, `format: json`, `timeout: 15s`; a
`neuron:core:set` capability folds `status_code` + `full_name` into the result. The capability YAML
must use the literal key `capability runtime:` (space, `application/project/types.go:166`).

README must state: network-dependent, expected to fail offline, exactly which host is allowed, that
the URL is pinned in the capability (not mapped from params), and that `allowPrivateNetworks` is not
project-configurable.

## package.json / tsconfig

```json
{
  "name": "release_pipeline",
  "private": true,
  "version": "1.0.0",
  "type": "module",
  "dependencies": { "@neuronruntime/sdk": "workspace:*" },
  "devDependencies": { "typescript": "5.9.2", "tsx": "<version already used by another example; copy>" },
  "scripts": {
    "build:runtimes": "bash runtimes/build.sh",
    "typecheck": "tsc --noEmit",
    "test": "tsx --test test/*.test.ts",
    "build": "bash runtimes/build.sh && neuron build && neuron build --root yaml"
  }
}
```

`build` must be self-sufficient: `script.sh` runs `typecheck`, `test`, `build` for this package and
does not prebuild anything (`scripts/script.sh:60-77`).

## Tests (`test/manifest.test.ts`, `tsx --test`)

Assert against `toManifest()` output; no runtime, no catalog, no network:

- `release-gate` declares 5 capabilities with the expected refs and runtime names.
- `read-release` params map `path` from `execution.params.document_path`.
- `record-approval` carries a binding validation (guard) and its target capability is not the
  result source of any `result.fields` entry.
- `build-artifacts` and `collect-info` are both reachable from `check-release` (fan-out) and both
  feed `record-approval` (fan-in).
- `release-publish` declares `mode: "detach"`, `retry.maxAttempts: 3`,
  `retry.policy: "exponential"`, and its `result.fields` never reference `deploy-release`.
- `release:checks` / `release:artifacts` / `release:deploy` declare `version: "1.0.0"` and
  `registry: "local"`.

Inspect the real manifest shape from `toManifest()` before writing assertions; do not guess key
names. `examples/assembly_sdk_e2e` and `examples/ecommerce_order_ts` show the compiled shape.

## Go runtime tests

`runtimes/internal/release/release_test.go` table tests for the three pure functions
(valid document, duplicate artifact, bad semver, digest stability, idempotent deployment id).
`build.sh` runs `GOWORK=off go test ./...` before building.

## README / docs requirements

`README.md`: what the example teaches, prerequisites, `pnpm install`, `pnpm build`, `pnpm test`,
`neuron run` commands with expected output shape, the policy block and why each allowlist exists,
the "what this example does not claim" section (inert project execution mode, no signal/timer SDK
API, at-least-once durability, detached deploy is dispatched not confirmed, `upstream-status` needs
network), and cleanup.

`docs/assemblies.md`: per assembly — purpose, inputs, steps table, result contract, failure path
(including the invalid-fixture run that trips the guard).

`docs/runtimes.md`: per runtime — params, result, error behaviour, idempotency key, how it is
packaged and installed, how to rebuild.

## Verification (the coder must run these and paste tails)

```bash
cd packages/assembly-sdks/typescript && pnpm build        # SDK dist needed for tsc in the example
cd examples/release_pipeline && pnpm typecheck
cd examples/release_pipeline && pnpm test
cd examples/release_pipeline && pnpm build                # builds runtimes, then neuron build twice
# rebuild the CLI from this tree so the verification exercises current code, not a stale binary:
cd application && go build -o /tmp/opencode/neuron ./cmd/neuron
PATH=/tmp/opencode:$PATH ...                              # rerun the build + the runbook commands
```

The runbook commands in the README must actually be executed once (build the CLI from this tree
first) and their real output pasted into `.agents/reports/T-204-flagship.md`.

## Constraints

- No network in `release-gate`, `release-publish`, `pnpm test`, or `build.sh`.
- No secrets, no tokens, no `Authorization` headers.
- Do not modify `application/**`, `nore/**`, `shared/**`, `packages/**`, `scripts/script.sh`,
  `.github/**`, or any other example. Those are owned by other tasks.
- Do not add the runtimes module to `go.work`.
- Delete any temporary file you create (`*.bak`, scratch output) before reporting.
- Report every deviation from this brief, with the reason, in `.agents/reports/T-204-flagship.md`.
