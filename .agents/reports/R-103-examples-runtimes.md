# R-103 — Examples, references, local runtime packaging

Agent: explore (read-only).

## Examples inventory

- `examples/hello` — minimal TS, one `neuron:core:set`; referenced by README quick start and
  `docs/GETTING_STARTED.md`.
- `examples/ecommerce_order` — only complete YAML project; referenced by
  `docs/ARCHITECTURE.md:168,237`, `docs/INSTALLATION.md:162`,
  `application/README.md:753`, `examples/README.md:19`.
- `examples/ecommerce_order_ts` — TS order pipeline with fan-out/conditional bind;
  referenced by `examples/README.md:18` and `pnpm-lock.yaml:11`.
- `examples/durable_execution_ts` — durable restart demo; referenced by CI typecheck
  (`.github/workflows/ci.yml:110`).
- `examples/assembly_sdk_e2e` — 3-assembly TS E2E with local catalog; not a removal target.
- `examples/capability-runtimes/echo` — Go stdlib JSON-stdio runtime, native + WASI, builds a
  local catalog with checksummed `runtime.json` and canonical archives (`build.sh`).

## Removal reference list (must update)

- `README.md:59`
- `docs/GETTING_STARTED.md:35,38,52,61,87` (whole walkthrough depends on `hello`)
- `docs/ARCHITECTURE.md:168,237`
- `docs/INSTALLATION.md:162`
- `application/README.md:753`
- `examples/README.md:16,18,19`
- `pnpm-lock.yaml:11,24` importer entries
- No `.github`, `scripts`, root `package.json`, `go.work`, or `pnpm-workspace.yaml` references
  to the three targets.

## Local runtime lifecycle (evidence)

- Source: Go stdlib JSON-over-stdio (`examples/capability-runtimes/echo/main.go`), protocol
  `neuron/capability-runtime-v1-json`.
- Build: `examples/capability-runtimes/build.sh` native + WASI, computes SHA-256, writes
  `runtime.json`, removes old exact-name archives, creates root-level canonical
  `.neuron.tar.gz`.
- Consumption: project sets `providers.localRoots` + `defaultRegistries:["local"]`; assembly
  declares `.runtime({name,version,registry:"local"})`
  (`examples/assembly_sdk_e2e/neuron.config.json:20-23`,
  `assemblies/local-echo.ts:5-7`).
- Canonical runtime template: `neuron new capability-runtime` generates a Go executor-SDK
  gRPC runtime (`application/internal/cli/newcmd/templates/go/*`), distinct from echo's JSON
  stdio.
- Installer verifies archive bytes against selected archive digest and extracts with hardened
  reader; local registry uses archive digest when an archive is selected
  (`application/capabilityruntime/source/local/registry.go:278-295`).

## Risks

- Removing `hello` breaks the Getting Started tutorial; removing `ecommerce_order` removes the
  only YAML example and several doc anchors.
- `pnpm-lock.yaml` importers must be regenerated, not hand-edited.
- A flagship example can absorb the teaching roles of hello/ecommerce, but it must be
  documented as both a starter path and a feature tour.
