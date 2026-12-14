# R-107 — Validation and CI surface

Covers `scripts/script.sh`, `.github/workflows/*`, workspace config, and how examples are
exercised. Verified by direct reads on branch `feature/flagship-example-and-runtime-hardening`.

## (a) scripts/script.sh

`scripts/script.sh:9-58` runs per Go module in `./nore ./shared ./application
./packages/executor-sdks/golang`:

1. `GOWORK=off go mod tidy` (`:28`)
2. `git diff --exit-code -- go.mod go.sum` — tidy result must be committed (`:32`)
3. `gofmt -l .` must be empty (`:40-44`)
4. `go vet ./...` (`:46`)
5. `go test ./...` (`:47`) — **no `-race` here**; CI adds `-race` (`ci.yml:88`)
6. `go build ./...`, or `go build -o "$scratch" ./...` when the module has `package main`
   (`:48-51`)

`scripts/script.sh:60-77` then iterates `./packages/assembly-sdks/* ./packages/executor-sdks/*
./examples/*` and for each directory with a `package.json` runs:

```bash
pnpm run --if-present typecheck \
  && pnpm run --if-present test \
  && pnpm run --if-present build
```

Consequences for the flagship example:

- **No edit to `script.sh` is needed.** A new `examples/<name>/` with `package.json` and a
  `test` script is exercised automatically.
- Any failure aborts the whole script (`:72-75`).
- There is no per-package timeout. A hanging example test hangs `script.sh`; the example's
  test script must impose its own timeout.
- `--if-present` means a missing `test` script is silently skipped. The example must actually
  define `test`, or CI/script green would mean nothing.

## (b) CI

`.github/workflows/ci.yml`:

| Job | Lines | Commands |
|---|---|---|
| `go` | `:20-40` | gofmt over 4 trees, `go vet`, `go test -race`, `go build`; Go 1.26.5; 30 min |
| `module-integrity` | `:42-70` | `GOWORK=off go build ./...` and `go mod tidy` no-op per module; 15 min |
| `sdk` | `:80-113` | `pnpm install --frozen-lockfile`, SDK build/test/typecheck, then **hardcoded** example filters |
| `release-validation` | `:115-135` | `./scripts/release.sh`; 40 min |

The `sdk` job pins pnpm 10.33.0 (`ci.yml:90`) and Node 22 (`:94`). Its example coverage is two
hardcoded filters:

```
pnpm --filter durable_execution_ts typecheck   # ci.yml:110
pnpm --filter ecommerce-order-ts typecheck     # ci.yml:113
```

`hello` and `assembly_sdk_e2e` are not typechecked in CI today. Removing `ecommerce_order_ts`
breaks `ci.yml:113`; that line must be replaced as part of the example consolidation.

## (c) Example validation today

| Example | `typecheck` | `test` | `build` |
|---|---|---|---|
| `hello` | `tsc --noEmit` | none | none |
| `assembly_sdk_e2e` | `tsc --noEmit` | none | `neuron build` |
| `durable_execution_ts` | `tsc --noEmit` | none | none |
| `ecommerce_order_ts` | `tsc --noEmit` | none | none |
| `ecommerce_order` | none (no `package.json`, YAML) | none | none |
| `capability-runtimes` | none | none | `build.sh` (not a pnpm package) |

No example has a test runner or test file. Vitest exists only in
`packages/assembly-sdks/typescript`.

## (d) Wiring points

- Workspace: `pnpm-workspace.yaml` already includes `examples/*`; a new example needs no
  workspace edit, only `pnpm install` to add a lockfile importer.
- `script.sh`: automatic (`:60-77`).
- CI: add an explicit `pnpm --filter <name> test` (and typecheck) line to the `sdk` job, and
  replace the `ecommerce-order-ts` line. A loop over examples would be more robust than
  hardcoded filters.
- Root `package.json` pins `packageManager: pnpm@10.33.0`.

## (e) Toolchain and network

- Go 1.26.5, Node 22, pnpm 10.33.0, TypeScript 5.9.2.
- `pnpm install --frozen-lockfile` and Go workspace builds do not need network when the store
  and module cache are warm; CI populates them from cache.
- Nothing in CI requires the GitHub capability-runtime registry. The flagship example must stay
  local-registry only, with no outbound HTTP at test time.

## (f) Risks

1. A `test` script in the example runs in `script.sh` **and** must be added to CI explicitly;
   otherwise CI green does not cover it.
2. No timeout in `script.sh`; the example test must bound itself.
3. `--if-present` hides a missing `test` script; define it deliberately.
4. Deleting `ecommerce_order_ts` breaks `ci.yml:113`; the CI edit is mandatory, not optional.
5. Go modules run `go test ./...` without `-race` locally but with `-race` in CI; a race only
   fails in CI.
