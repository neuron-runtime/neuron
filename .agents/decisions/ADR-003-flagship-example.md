# ADR-003: Flagship Example Layout and Claim Boundaries

## Status

Accepted — the flagship example replaces `examples/hello`, `examples/ecommerce_order`, and `examples/ecommerce_order_ts` with a single `examples/release_pipeline/` directory, while `examples/assembly_sdk_e2e` and `examples/durable_execution_ts` remain as fixtures.

## Context

The user requested one flagship example replacing `examples/hello`, `examples/ecommerce_order`, and `examples/ecommerce_order_ts`, keeping `examples/assembly_sdk_e2e` and `examples/durable_execution_ts` as fixtures. The verified constraints from the repository are:

- **Workspace**: `pnpm-workspace.yaml` includes `examples/*`; `go.work` does NOT include example modules; example Go modules build with `GOWORK=off`.
- **Canonical Go runtime template**: `application/internal/cli/newcmd/templates/go/` (gRPC via `capabilityruntime.Serve`, `"protocol":"neuron/capability-runtime-v1"`).
- **Capability-runtime protocol**: No capability-name field in `Execute`; a runtime package is resolved per type (e.g. `example:echo`), so multi-capability dispatch inside one binary needs a param convention.
- **`scripts/script.sh:60-77`**: Runs `pnpm run --if-present typecheck|test|build` for every `examples/*` with a `package.json`; `examples/assembly_sdk_e2e` already has `"build": "neuron build"`.
- **YAML authoring**: Project config `neuron.config.yaml`; assemblies use `apiVersion: neuron/v1`, `kind: Assembly`; `capabilities[].ref/entry`, `bindings[].from/to/mappings/validations`, `result.schema/fields`; capability YAML uses `spec:` then the literal key `capability runtime:` (with a space, `application/project/types.go:166` tag `yaml:"capability runtime"`), `runtimeConfig`, `config`, `mappings` with `direction/source/target`.
- **SDK surface (R-101/R-109)**: `Capability`, `Assembly`, `connect`, `.runtime`, `.paramsSchema`/`.resultSchema` (typed or builder), `withParams`, `bind` (array = fan-out, condition = guard), `.result`, `runtimeConfig.execution.mode/timeout` + `retry.policy/maxAttempts/initialBackoff/maxBackoff`, built-ins `neuron:core:set|http|command|filesystem`. No SDK API for signals/timers/variables.
- **Config**: `runtime.execution.mode`/`timeout` are inert (copied only); `runtime.workers.max`, `detachedDrainTimeout`, `retention` are effective; durability is deployment config via `NEURON_EXECUTION_DURABILITY=durable`, not project config. `capabilityRuntimes.localRoots` + `defaultRegistries` are the local-registry surface.
- **Built-in policy (verified)**: `application/config/builtins.go:26-33,110-126` maps `builtins.command.allowedExecutables`, `builtins.http.allowedHosts`, `builtins.filesystem.roots`, `builtins.limits.*`; ceilings in `shared/types/builtins/policy.go`; `allowPrivateNetworks` is not project-configurable.

## Decisions

### Decision 1: One Go module with three `cmd/` binaries vs three modules

**Verdict**: **One Go module with three `cmd/` binaries** is the right boundary.

**Justification**:
- The repo rule "Every package MUST have a reason to exist. Before adding one, ask what responsibility it owns that another should not" and "Do not casually over-split packages; each package SHOULD own a cohesive responsibility with clear internal types" applies: the examples directory is a development/test area, not a product boundary. Sharing one Go module avoids over-splitting.
- Each runtime installs independently with immutable archives — the Go module structure does not affect runtime independence. The three binaries (`release:checks`, `release:deploy`, and the upstream-status runtime) each produce their own canonical archive under `catalog/release/<name>/1.0.0/`, installed via the standard registry → resolver → installer → store pipeline. The shared module is a build convenience, not a runtime coupling.
- The established pattern for example Go modules in this repo is `GOWORK=off` with replace directives pointing at the monorepo SDK and shared types (`go.mod.tmpl` lines 1-18: "TEMPORARY LOCAL REPLACES"). Using one module with three `cmd/` binaries follows this pattern exactly, avoiding the complexity of managing three separate modules, go.mod files, and dependency trees.
- If the three runtimes were split into three modules, each module would need its own `replace {{.SDKModule}} => {{.SDKRoot}}` and `replace {{.SharedModule}} => {{.SharedRoot}}` directive, multiplying the generated boilerplate without providing any runtime-level benefit. The runtimes' artifacts are already independently versioned and installable regardless of the Go module structure.
- The "one authoritative implementation / no over-splitting" rule is satisfied: there is one Go module owning the cohesive responsibility of building and installing three example runtimes, rather than three modules each owning a fragmented piece.

**Rejected alternative**: Three separate Go modules, one per runtime. This would over-split the examples directory, multiply build complexity (three go.mod files, three sets of replace directives, three `build.sh` scripts), and provide no runtime independence benefit since each runtime's artifact is already independently installable.

### Decision 2: Network-dependent assembly: separate assembly vs guarded step

**Verdict**: **The network-dependent assembly should be a separate assembly** (`upstream-status`), documented as opt-in. It must NOT be a guarded step inside a testable assembly.

**Justification**:
- Making it a separate assembly is safer for CI: network-dependent failures (DNS, rate limits, timeouts) do not block the default assemblies. The opt-in nature is explicit in the assembly's documentation, so users consciously opt into network access.
- Making it a guarded step inside a testable assembly would couple a real HTTP request to the core assembly's test suite, which is unsafe for CI (flaky tests, network dependencies blocking CI) and unclear for users (which assemblies include network steps, which are purely local).
- The proposed `upstream-status` assembly is YAML-based, does one `neuron:core:http` GET to `https://api.github.com/repos/neuron-runtime/neuron`, and is documented as "not the default assembly, opt-in." This design respects the boundary between local, testable compositions and network-dependent operations.
- The assembly's YAML declares a capability with `ref: entry: neuron:core:http` targeting `https://api.github.com/repos/neuron-runtime/neuron`. Authors who want this behavior opt-in by selecting this assembly; it is not included in the default composition.

**Rejected alternative**: Guarded step inside a testable assembly. This would embed a network request in the primary user flow, making CI unreliable and the user experience unclear. The repository's quality goals explicitly warn against mixing source-language concerns into runtime code and against making the core runtime depend on external providers (AGENTS.md: "Do not mix registry concerns into execution code, make the core runtime depend on external providers").

### Decision 3: `test` running SDK manifest assertions only, with `neuron build` in `build`

**Verdict**: **Yes** — `test` runs SDK manifest assertions only (no runtime), with `neuron build` in `build`. The `script.sh` ordering must account for catalog sharing.

**Proposed script.sh ordering**:
The existing `script.sh` loop structure is preserved (typecheck → test → build for each package), with the following semantic guidance:

1. **`typecheck`** (`tsc --noEmit`): Runs for every example with a `package.json`. No catalog or runtime dependency. Safe for all examples in any order.
2. **`test`** (`tsx --test` manifest assertions on `toManifest()`): Runs SDK manifest assertions only — no runtime execution, no catalog needed. This is the safest CI-critical path; it validates that the author's assembly description is consistent and well-formed.
3. **`build`** (`build.sh + neuron build`): Runs `build.sh` to build the capability runtime archive, then `neuron build` to compile the assembly, resolve capability runtimes, and materialize the archive into the shared catalog at `catalog/release/<name>/1.0.0/`.

**Catalog sharing behavior**: The first example's `neuron build` materializes the shared catalog at the project root. Subsequent examples' `neuron build` calls succeed because:
- `neuron build` freezes capability runtime versions and reuses cached inputs when unchanged (per `ensureLocalCapabilityRuntime` logic at `build.go:128-146`).
- The `collectLocalJobs` `seen` map (`build.go:270-274`) deduplicates duplicate `(type, version)` pairs across roots, so the first root's version wins.
- Archives are immutable — once installed, they are not rebuilt unless inputs change or `--force` is set.

**If a clean break is needed**: Remove the `catalog/` directory and re-run `script.sh`. The first example's `neuron build` will re-materialize the catalog.

**Rejected alternative**: Modifying `script.sh` to build the catalog once at the top level before running example scripts. This would add an unnecessary serialization point and contradict the per-example `build` script pattern already used by `examples/assembly_sdk_e2e`.

### Decision 4: Claims that would be false given R-102 (inert config) or SDK limitations

The following claims in the proposed README/design would be **false** and must be explicitly qualified:

| Claim | Status | Reason |
|---|---|---|
| `"project config runtime.execution.mode controls whether invocations wait or detach"` | ❌ **False** | R-102 verified: `runtime.execution.mode`/`timeout` are inert (copied only). Mode is a deployment config via `NEURON_EXECUTION_DURABILITY=durable` or per-capability `runtimeConfig.execution.mode` (`application/project/types.go:211`). |
| `"the test command exercises runtime execution"` | ❌ **False** | `test` runs `tsx --test` manifest assertions on `toManifest()` only — no runtime, no catalog, no execution (per Decision 3). |
| `"durability is configured via project config"` | ❌ **False** | Durability is deployment config via `NEURON_EXECUTION_DURABILITY=durable` env var, not project config (`application/config/builtins.go:26-33`). |
| `"SDK signal/timer APIs are available for authoring"` | ❌ **False** | Per R-101/R-109: No SDK API for signals/timers/variables. The SDK surface includes `Capability`, `Assembly`, `connect`, `.runtime`, `.paramsSchema`/`.resultSchema`, `withParams`, `bind`, `.result`, `runtimeConfig`, built-ins. No signal/timer/variables. |
| `"runtime.workers.max project config limits per-worker concurrency"` | ✅ **True** | Verified effective per `application/config/builtins.go:26-33,110-126` and `shared/types/builtins/policy.go`. |
| `"built-in policy (`allowedExecutables`, `allowedHosts`, `filesystem.roots`, `limits.*`) works via neuron.config.yaml"` | ✅ **True** | Verified at `application/config/builtins.go:26-33,110-126`. |
| `"upstream-status assembly is opt-in and network-dependent"` | ✅ **True** | Explicitly documented as opt-in, not the default assembly. |
| `"NEURON_EXECUTION_DURABILITY=durable enables durable instances"` | ✅ **True** | Deployment config, not project config. |

### Decision 5: Architectural violation flags

The following potential violations are **not present** in the proposed design, with explanation:

| Potential Violation | Status | Explanation |
|---|---|---|
| Example runtimes reaching into engine internals | ✅ **None** | Run templates use `capabilityruntime.Serve` / `executor.Serve` (canonical template at `application/internal/cli/newcmd/templates/go/main.go.tmpl`). No engine internals are exposed or duplicated. |
| Duplicating validation | ✅ **None** | Examples use standard SDK patterns (`connect`, `bind`, `toManifest()`). No duplicate validation of binding mappings, path resolution, or executor contracts. |
| Bypassing the registry/installer/store boundaries | ✅ **None** | The design explicitly follows the established pipeline: `BuildLocal` → `collectLocalJobs` → `DiscoverVersion` → `PackageFromSpec` → `Installer.Install` (`application/internal/runtimectl/build.go:84-244`). Example runtimes are installed through the same store as any other capability runtime. |
| Shared Go module bypassing module boundaries | ✅ **None** | The go.mod replace directives (`go.mod.tmpl:19`) point at monorepo paths (`../../../packages/executor-sdks/golang` and `../../../shared`). This is the established temporary pattern for example runtimes; it respects the same boundaries as production builds. |
| Network-dependent assembly bypassing auth/z boundaries | ✅ **None** | The `upstream-status` assembly uses `neuron:core:http` which has `builtins.http.allowedHosts` policy control (`application/config/builtins.go:58-67`). Network access is subject to the same policy enforcement as any other HTTP capability. |
| Catalog gitignored violating persistence guarantees | ✅ **None** | The catalog is a development build artifact, not a persistence layer. Execution semantics do not depend on persistent storage being enabled (AGENTS.md: "Execution semantics MUST NOT depend on persistent storage being enabled"). The catalog is gitignored by design for the examples directory. |

## Summary of Design

The flagship example is `examples/release_pipeline/` replacing the three old examples, with:

- **`examples/release_pipeline/`** (replaces `hello`, `ecommerce_order`, `ecommerce_order_ts`)
- **`examples/release_pipeline/runtimes/`** — three local capability runtime packages sharing one Go module
- **`examples/release_pipeline/releases-gate`** (TS assembly: filesystem read → local `release:checks` runtime → fan-out to `release:artifact` and `neuron:core:command`, fan-in + guarded bind)
- **`examples/release_pipeline/releases-publish`** (TS assembly: `.connect()`, `release:deploy` runtime with retry+timeout+`mode:"detach"`, durable when runtime started durable)
- **`examples/release_pipeline/upstream-status`** (YAML assembly: opt-in `neuron:core:http` GET to `https://api.github.com/repos/neuron-runtime/neuron`, network-dependent, not the default)
- **`examples/assembly_sdk_e2e/`** and **`examples/durable_execution_ts/`** kept as fixtures
- **`package.json` scripts**: `typecheck` (`tsc --noEmit`), `test` (`tsx --test` manifest assertions), `build` (`build.sh + neuron build`); SDK dep `workspace:*`; catalog gitignored
- **Three local runtime packages** under `runtimes/`, built by `build.sh` with `GOWORK=off` into `catalog/release/<name>/1.0.0/` with `runtime.json` + canonical archive, using relative `replace` directives to `../../../packages/executor-sdks/golang` and `../../../shared`

## Coordinator amendment (Review 2) — three corrections that change the layout

### A. One authoring language per project, so the YAML assembly cannot live in the TS project

Verified: `application/internal/cli/build/build.go:129-171` resolves a single project language with
`language.Resolve(opts.Lang, cfg.Lang, root)` and builds *every* declared entry with that language's
builder (`application/build/build.go:81`). `resolveAssemblyEntry`
(`application/internal/cli/build/build.go:269-281`) only checks that the entry exists; it does not
dispatch per entry. A `lang: typescript` project therefore cannot build a `.yaml` assembly, and a
`lang: yaml` project cannot build a `.ts` assembly.

Normative layout: the YAML assembly ships as a second, self-contained project inside the flagship
directory:

```text
examples/release_pipeline/            lang: typescript — release-gate, release-publish
examples/release_pipeline/yaml/       lang: yaml       — upstream-status (opt-in, network)
```

The flagship's `build` script runs both:
`bash runtimes/build.sh && neuron build && neuron build --root yaml`.
`--root` is a real flag (`application/internal/cli/build/build.go:93`) and it redirects config
discovery (`application/internal/cli/cli.go:122-131`), so the nested project resolves its own
`neuron.config.yaml`. The coder must verify this by running it; if config discovery does not behave
as described, report it instead of inventing a workaround.

The YAML project declares only `neuron:core:http` (+ `neuron:core:set` if needed), so its build needs
no catalog and stays hermetic.

### B. The "shared catalog between examples" reasoning is wrong

Each example is its own project root with its own `catalog/`; `neuron build` never shares a catalog
across examples, and `collectLocalJobs`' `seen` map only deduplicates within one root set
(`application/internal/runtimectl/build.go:251-284`). Delete that reasoning.

What is actually true and must drive the scripts:

- `scripts/script.sh:60-77` auto-discovers every `examples/*` with a `package.json` and runs
  `typecheck`, then `test`, then `build`, per package. The flagship needs **no** `script.sh` change.
- The flagship's `build` script must therefore be self-sufficient:
  `bash runtimes/build.sh && neuron build && neuron build --root yaml`. `script.sh` already assumes a
  `neuron` binary on `PATH` because `examples/assembly_sdk_e2e` builds with `neuron build`
  (`examples/assembly_sdk_e2e/package.json`).
- CI (`.github/workflows/ci.yml:97-113`) does **not** run `script.sh` and does **not** build any
  example. Adding a `neuron build` step to CI requires building the CLI from source
  (`cd application && go build -o <dir>/neuron ./cmd/neuron`) plus a Go setup step. That is the only
  way CI can exercise local-runtime installation; decide it in T-207, not here.

### C. `detach` and assembly results

Per-capability `runtimeConfig.execution.mode: "detach"` is effective, not inert:
`nore/internal/planner/detach.go:61-68,171` and `nore/internal/execution/engine/invocation.go:83`
move the capability and everything downstream into a child scope and the parent continues without
waiting. Only the **project-level** `runtime.execution.mode` is inert (R-102).

Consequences the flagship must honour:

- A detached capability's result is not available to the parent assembly's remaining steps or to the
  assembly result. `release-publish` must not reference the deploy capability's result in
  `result.fields`.
- The honest result for a detached deploy is the input identity plus a literal such as
  `status: "dispatched"`. Claiming `"deployed"` would be a lie: the parent never observes completion.
- Durability remains at-least-once and is deployment configuration
  (`NEURON_EXECUTION_DURABILITY=durable`, `application/config/validate.go:56`), never project
  configuration.

### D. Citation corrections

- Durability is *not* in `application/config/builtins.go`. Use `application/config/validate.go:56`,
  `application/config/loader.go:115`, `docs/ARCHITECTURE.md:1049`.
- `runtime.workers.max` is wired in `application/internal/cli/cli.go:268` and enforced in
  `nore/cmd/nore/main.go:241,642` (R-102). It is not a builtins-policy concern.
- `builtins.http.allowedHosts` is mapped in `application/config/builtins.go:26-33,110-126`; do not
  cite a narrower unverified range.