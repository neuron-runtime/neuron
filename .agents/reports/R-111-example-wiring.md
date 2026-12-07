# R-111 — Example/workspace/CI/validation wiring

Dispatch label: R-109 (the explore agent was re-dispatched after a cancellation; this file
uses the ledger-unique id R-111 to avoid colliding with the existing R-109 SDK report).

Agent: explore (read-only), model `opencode/nemotron-3.5-lightning-free`.
Coordinator re-verified every load-bearing claim below directly; items marked
"agent-reported, unverified" were not re-checked.

## Verified facts

### Workspace membership

- `pnpm-workspace.yaml:1-4` includes `packages/assembly-sdks/*`, `packages/executor-sdks/*`,
  `examples/*`. Any new `examples/<dir>/package.json` becomes a workspace member automatically.
- `pnpm-lock.yaml` importers today: `examples/ecommerce_order_ts:11`, `examples/hello:24`,
  `examples/durable_execution_ts:37`, `examples/assembly_sdk_e2e:47`,
  `packages/assembly-sdks/typescript:57`. `examples/ecommerce_order` has **no** importer
  (YAML-only, no `package.json`).
- Root `package.json:4` pins `packageManager: pnpm@10.33.0`.

### SDK dependency convention

| Example | Declaration | Evidence |
|---|---|---|
| `examples/hello` | `file:../../packages/assembly-sdks/typescript` | `examples/hello/package.json:3` |
| `examples/durable_execution_ts` | `file:...` | `examples/durable_execution_ts/package.json:7` |
| `examples/ecommerce_order_ts` | `workspace:*` | `examples/ecommerce_order_ts/package.json:12` |
| `examples/assembly_sdk_e2e` | `workspace:*` | `examples/assembly_sdk_e2e/package.json:7` |

Recommendation: use `workspace:*` for the flagship (matches the two newest examples).
R-109 (SDK report) already established the newer convention; the `file:` examples are older.

### Go modules

- `go.work:1-8` contains only `./application`, `./nore`, `./packages/executor-sdks/golang`,
  `./shared`.
- Example Go modules are standalone; `examples/capability-runtimes/build.sh` builds with
  `GOWORK=off` (R-103/R-107).
- `scripts/script.sh:9-14` validates only those four modules. A flagship Go runtime must be
  built by the example's own script, not by the Go module loop.

### `scripts/script.sh` behaviour

- Go loop: `go mod tidy` (GOWORK=off) + tidy-diff check + `gofmt -l` + `go vet ./...` +
  `go test ./...` + `go build` into a scratch dir (`scripts/script.sh:16-59`).
- pnpm loop: `for pkg in ./packages/assembly-sdks/* ./packages/executor-sdks/* ./examples/*`
  then `pnpm run --if-present typecheck && ... test && ... build` (`scripts/script.sh:60-77`).
  Every failure exits non-zero; success prints `All modules built and tested successfully.`
  (`scripts/script.sh:79`).
- Consequence: a new `examples/<flagship>` with `package.json` is picked up automatically, but
  only for `typecheck`/`test`/`build` scripts it declares. Any expensive or network-dependent
  step must live behind an explicit script that CI can also run.
- Consequence: adding a `build` script to the flagship makes `script.sh` build it on every run;
  build must be hermetic and local-registry-only.

### CI

- `.github/workflows/ci.yml:101-107` builds/tests/typechecks the SDK only.
- `.github/workflows/ci.yml:109-113` explicitly typechecks exactly two examples:
  `durable_execution_ts` and `ecommerce-order-ts` (the package `name`, not the directory).
- No example is auto-discovered by CI; a flagship must be registered explicitly, and removing
  `ecommerce_order_ts` requires deleting line 112-113.

### Removal blast radius (verified references)

- `pnpm-lock.yaml` importers for `examples/hello` and `examples/ecommerce_order_ts`.
- `.github/workflows/ci.yml:112-113` filter on `ecommerce-order-ts`.
- Docs (from R-103/R-109): `docs/GETTING_STARTED.md`, `docs/ARCHITECTURE.md`,
  `docs/INSTALLATION.md`, `application/README.md`, `examples/README.md`.
- `examples/ecommerce_order` (YAML-only) removal has no workspace/CI impact; its YAML shape
  must be captured first (R-110).

## Agent-reported, not independently re-verified

- Exact `.gitignore` entries and whether example `.neuron/` / `node_modules/` are tracked.
- The end-to-end "token/discovery" recipe: the agent claimed no API token is needed for local
  development. This conflicts with R-104 and was not verified; treat R-104 as authoritative.
- The agent's claim that `durable_execution_ts` is among the examples to delete is **wrong**
  for this task: the user keeps `examples/durable_execution_ts` and
  `examples/assembly_sdk_e2e` as focused fixtures. Out of scope for removal.

## Correction to R-102 (coordinator-verified)

R-102 lists `providers.localRoots` / `providers.defaultRegistries` as the local-registry
surface. That is only the **provider** surface. Capability runtimes use a different block:

- `application/config/config.go:59` declares `capabilityRuntimes`
  (`yaml:"capabilityRuntimes"`), and `config.go:267-286` defines
  `LocalRoots`, `DefaultRegistries`, `Registries`, `StoreDir`.
- `application/config/config.go:60` and `config.go:302-320` define `providers`, which resolves
  provider artifacts, not capability runtimes.
- `application/project/errors.go` defines `ImplicitCapabilityRuntimeRoot`; the project's own
  `./neuron/capabilityRuntimes` directory is always an implicit capability-runtime local root
  (`config.go:272-276`). `application/internal/cli/newcmd/newcmd.go` writes new runtime
  catalogs there.
- `loader.go:365-370` expands both sets of local roots against the project root.

The flagship must therefore declare:

```yaml
capabilityRuntimes:
  localRoots: ["catalog"]
  defaultRegistries: ["local"]
```

and must not claim `providers.*` configures capability runtimes.

## Integration checklist (for the flagship task)

1. Create `examples/<flagship>/package.json` named `<flagship>`, SDK dep `workspace:*`,
   scripts `typecheck` + `test` (and `build` only if hermetic).
2. Keep the example's Go runtimes as standalone modules built by the example's own script with
   `GOWORK=off`; do not add them to `go.work` unless the module-integrity loop should own them
   (it currently would `go mod tidy` them, so avoid).
3. Run `pnpm install` from the repo root to add the importer; never hand-edit the lockfile.
4. Add explicit CI steps for the flagship (typecheck + test, plus its runtime build) and delete
   the `ecommerce-order-ts` step.
5. Delete the three example directories and their lockfile importers (`pnpm install`
   regenerates), then run `./scripts/script.sh` end to end.
6. Do not let `scripts/script.sh` depend on network or a GitHub registry.
