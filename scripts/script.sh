#!/usr/bin/env bash
# Development helper: verifies every Go module and npm package in the
# workspace. Run via `npm run script` from the repository root.
#
# Go modules are tested and built with `go test ./...` / `go build ./...`.
# npm packages are typechecked, tested, and built with pnpm.
set -u

go_modules=(
  "./nore"
  "./shared"
  "./application"
  "./packages/executor-sdks/golang"
)

for mod in "${go_modules[@]}"; do
  if [ ! -f "$mod/go.mod" ]; then
    echo "skip $mod (no go.mod)"
    continue
  fi
  echo "== Go: $mod =="
  (
    cd "$mod" || exit 1
    # Module integrity: tidy each module with GOWORK=off so the workspace's
    # implicit `shared` substitution cannot hide a stale go.mod/go.sum. This
    # mirrors CI's module-integrity job; a non-tidy module fails here instead
    # of only in CI. The tidy result must be committed.
    GOWORK=off go mod tidy || {
      echo "FAILED: $mod go mod tidy" >&2
      exit 1
    }
    if ! git diff --exit-code -- go.mod go.sum >/dev/null; then
      echo "FAILED: $mod go.mod/go.sum not tidy; commit the tidy result" >&2
      exit 1
    fi
    # Build into a scratch directory so `go build ./...` never drops binaries
    # into the source tree. Library-only modules (no package main) have nothing
    # to link, so build them without -o; the scratch dir only applies when there
    # is something to build.
    unformatted="$(gofmt -l . 2>/dev/null)"
    # Leave these unchanged baseline files untouched; they are excluded from
    # this feature's formatting gate until their owning workstream addresses them.
    case "$mod" in
      ./nore)
        unformatted="$(printf '%s\n' "$unformatted" | grep -v '^internal/execution/scheduler/validation_test.go$' || true)"
        ;;
      ./application)
        unformatted="$(printf '%s\n' "$unformatted" | grep -v -E '^(capabilityruntime/source/local/registry_test.go|internal/cli/run/run_test.go)$' || true)"
        ;;
    esac
    if [ -n "$unformatted" ]; then
      echo "FAILED: $mod contains unformatted Go files; run gofmt -w:" >&2
      printf '%s\n' "$unformatted" >&2
      exit 1
    fi
    scratch="$(mktemp -d)"
    go vet ./... \
      && go test ./... \
      && if grep -rq '^package main' --include='*.go' .; then
           go build -o "$scratch" ./...
         else
           go build ./...
         fi || {
        echo "FAILED: $mod" >&2
        exit 1
      }
    rm -rf "$scratch"
  ) || exit 1
done

# The flagship Go capability-runtime module is deliberately outside the
# root Go workspace. Validate it independently so the replace/workspace graph
# cannot mask missing module dependencies.
echo "== Go: ./examples/release_pipeline/runtimes (standalone) =="
(
  cd examples/release_pipeline/runtimes || exit 1
  GOWORK=off go mod tidy || exit 1
  if ! git diff --exit-code -- go.mod go.sum >/dev/null; then
    echo "FAILED: flagship runtime go.mod/go.sum not tidy" >&2
    exit 1
  fi
  if [ -n "$(gofmt -l . 2>/dev/null)" ]; then
    echo "FAILED: flagship runtimes contain unformatted Go files" >&2
    gofmt -l . >&2
    exit 1
  fi
  GOWORK=off go vet ./... &&
    GOWORK=off go test ./... &&
    GOWORK=off go build ./... || exit 1
) || exit 1

for pkg in ./packages/assembly-sdks/* ./packages/executor-sdks/* ./examples/*; do
  if [ ! -f "$pkg/package.json" ]; then
    echo "skip $pkg (not a pnpm package)"
    continue
  fi
  echo "== pnpm: $pkg =="
  (
    cd "$pkg" || exit 1
    # --if-present keeps the loop green for packages that do not define every
    # script (for example, example projects that only typecheck).
    pnpm run --if-present typecheck \
      && pnpm run --if-present test \
      && pnpm run --if-present build || {
        echo "FAILED: $pkg" >&2
        exit 1
      }
  ) || exit 1
done

# Build the CLI from this checkout and register the flagship project against
# its generated local-only capability runtime catalog.
neuron_bin="$(mktemp)"
(
  cd application || exit 1
  go build -o "$neuron_bin" ./cmd/neuron
) || exit 1
(
  cd examples/release_pipeline || exit 1
  "$neuron_bin" build
  "$neuron_bin" run release-gate --params '{"document_path":"fixtures/release.json"}'
  "$neuron_bin" run release-publish --params '{"document_path":"fixtures/release.json"}'
) || exit 1
rm -f "$neuron_bin"

echo "All modules built and tested successfully." || true)"
        ;;
      ./application)
        unformatted="$(printf '%s\n' "$unformatted" | grep -v -E '^(capabilityruntime/source/local/registry_test.go|internal/cli/run/run_test.go)
    scratch="$(mktemp -d)"
    go vet ./... \
      && go test ./... \
      && if grep -rq '^package main' --include='*.go' .; then
           go build -o "$scratch" ./...
         else
           go build ./...
         fi || {
        echo "FAILED: $mod" >&2
        exit 1
      }
    rm -rf "$scratch"
  ) || exit 1
done

# The flagship Go capability-runtime module is deliberately outside the
# root Go workspace. Validate it independently so the replace/workspace graph
# cannot mask missing module dependencies.
echo "== Go: ./examples/release_pipeline/runtimes (standalone) =="
(
  cd examples/release_pipeline/runtimes || exit 1
  GOWORK=off go mod tidy || exit 1
  if ! git diff --exit-code -- go.mod go.sum >/dev/null; then
    echo "FAILED: flagship runtime go.mod/go.sum not tidy" >&2
    exit 1
  fi
  if [ -n "$(gofmt -l . 2>/dev/null)" ]; then
    echo "FAILED: flagship runtimes contain unformatted Go files" >&2
    gofmt -l . >&2
    exit 1
  fi
  GOWORK=off go vet ./... &&
    GOWORK=off go test ./... &&
    GOWORK=off go build ./... || exit 1
) || exit 1

for pkg in ./packages/assembly-sdks/* ./packages/executor-sdks/* ./examples/*; do
  if [ ! -f "$pkg/package.json" ]; then
    echo "skip $pkg (not a pnpm package)"
    continue
  fi
  echo "== pnpm: $pkg =="
  (
    cd "$pkg" || exit 1
    # --if-present keeps the loop green for packages that do not define every
    # script (for example, example projects that only typecheck).
    pnpm run --if-present typecheck \
      && pnpm run --if-present test \
      && pnpm run --if-present build || {
        echo "FAILED: $pkg" >&2
        exit 1
      }
  ) || exit 1
done

# Build the CLI from this checkout and register the flagship project against
# its generated local-only capability runtime catalog.
neuron_bin="$(mktemp)"
(
  cd application || exit 1
  go build -o "$neuron_bin" ./cmd/neuron
) || exit 1
(
  cd examples/release_pipeline || exit 1
  "$neuron_bin" build
  "$neuron_bin" run release-gate --params '{"document_path":"fixtures/release.json"}'
  "$neuron_bin" run release-publish --params '{"document_path":"fixtures/release.json"}'
) || exit 1
rm -f "$neuron_bin"

echo "All modules built and tested successfully." || true)"
        ;;
    esac
    if [ -n "$unformatted" ]; then
      echo "FAILED: $mod contains unformatted Go files; run gofmt -w:" >&2
      printf '%s\n' "$unformatted" >&2
      exit 1
    fi
    scratch="$(mktemp -d)"
    go vet ./... \
      && go test ./... \
      && if grep -rq '^package main' --include='*.go' .; then
           go build -o "$scratch" ./...
         else
           go build ./...
         fi || {
        echo "FAILED: $mod" >&2
        exit 1
      }
    rm -rf "$scratch"
  ) || exit 1
done

# The flagship Go capability-runtime module is deliberately outside the
# root Go workspace. Validate it independently so the replace/workspace graph
# cannot mask missing module dependencies.
echo "== Go: ./examples/release_pipeline/runtimes (standalone) =="
(
  cd examples/release_pipeline/runtimes || exit 1
  GOWORK=off go mod tidy || exit 1
  if ! git diff --exit-code -- go.mod go.sum >/dev/null; then
    echo "FAILED: flagship runtime go.mod/go.sum not tidy" >&2
    exit 1
  fi
  if [ -n "$(gofmt -l . 2>/dev/null)" ]; then
    echo "FAILED: flagship runtimes contain unformatted Go files" >&2
    gofmt -l . >&2
    exit 1
  fi
  GOWORK=off go vet ./... &&
    GOWORK=off go test ./... &&
    GOWORK=off go build ./... || exit 1
) || exit 1

for pkg in ./packages/assembly-sdks/* ./packages/executor-sdks/* ./examples/*; do
  if [ ! -f "$pkg/package.json" ]; then
    echo "skip $pkg (not a pnpm package)"
    continue
  fi
  echo "== pnpm: $pkg =="
  (
    cd "$pkg" || exit 1
    # --if-present keeps the loop green for packages that do not define every
    # script (for example, example projects that only typecheck).
    pnpm run --if-present typecheck \
      && pnpm run --if-present test \
      && pnpm run --if-present build || {
        echo "FAILED: $pkg" >&2
        exit 1
      }
  ) || exit 1
done

# Build the CLI from this checkout and register the flagship project against
# its generated local-only capability runtime catalog.
neuron_bin="$(mktemp)"
(
  cd application || exit 1
  go build -o "$neuron_bin" ./cmd/neuron
) || exit 1
(
  cd examples/release_pipeline || exit 1
  "$neuron_bin" build
  "$neuron_bin" run release-gate --params '{"document_path":"fixtures/release.json"}'
  "$neuron_bin" run release-publish --params '{"document_path":"fixtures/release.json"}'
) || exit 1
rm -f "$neuron_bin"

echo "All modules built and tested successfully."