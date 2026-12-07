#!/usr/bin/env bash
# Development helper: verifies every Go module and npm package in the
# workspace. Run via npm run script from the repository root.
#
# Go modules are tested and built with go test ./... / go build ./....
# npm packages are typechecked, tested, and built with pnpm.
set -u
repo_root="$(pwd)"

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
    GOWORK=off go mod tidy || {
      echo "FAILED: $mod go mod tidy" >&2
      exit 1
    }
    if ! git diff --exit-code -- go.mod go.sum >/dev/null; then
      echo "FAILED: $mod go.mod/go.sum not tidy; commit the tidy result" >&2
      exit 1
    fi

    unformatted="$(gofmt -l . 2>/dev/null)"
    # These unchanged files are known baseline formatting exceptions. Do not
    # alter them as part of the flagship example work.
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
        rm -rf "$scratch"
        exit 1
      }
    rm -rf "$scratch"
  ) || exit 1
done

# The flagship Go capability-runtime module is deliberately outside the root
# Go workspace. Validate it independently with GOWORK=off.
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
    pnpm run --if-present typecheck \
      && pnpm run --if-present test || {
        echo "FAILED: $pkg typecheck/test" >&2
        exit 1
      }
    # The dedicated Assembly E2E project's build needs the CLI/N.O.R.E.
    # binaries built below; its local runtime catalog is built in that
    # integration phase rather than by this pre-CLI package loop.
    if [ "$pkg" != "./examples/assembly_sdk_e2e" ]; then
      pnpm run --if-present build || {
        echo "FAILED: $pkg build" >&2
        exit 1
      }
    fi
  ) || exit 1
done

# Build the CLI from this checkout, register the flagship project against its
# generated local-only catalog without requiring a GitHub registry.
neuron_bin="$(mktemp)"
nore_bin="$(mktemp)"
neuron_sdk_bin="$(mktemp -d)"
cat > "$neuron_sdk_bin/neuron-sdk" <<EOF
#!/usr/bin/env bash
exec node "$repo_root/packages/assembly-sdks/typescript/dist/cli/command.js" "\$@"
EOF
chmod +x "$neuron_sdk_bin/neuron-sdk"
(
  cd nore || exit 1
  go build -o "$nore_bin" ./cmd/nore
) || exit 1
(
  cd application || exit 1
  go build -o "$neuron_bin" ./cmd/neuron
) || exit 1
(
  cd examples/release_pipeline || exit 1
  "$neuron_bin" provider build
  PATH="$neuron_sdk_bin:$repo_root/node_modules/.bin:$PATH" "$neuron_bin" --nore-path "$nore_bin" build
  "$neuron_bin" daemon stop
) || exit 1

# Run the dedicated SDK E2E project through the CLI built from this checkout.
# This also performs a forced-restart durability test against the same store.
(
  cd examples/assembly_sdk_e2e || exit 1
  pnpm run build:local-runtime &&
    PATH="$neuron_sdk_bin:$repo_root/node_modules/.bin:$PATH" "$neuron_bin" --nore-path "$nore_bin" build &&
    "$neuron_bin" daemon stop &&
    PATH="$neuron_sdk_bin:$repo_root/node_modules/.bin:$PATH" bash test/durable-restart.sh "$neuron_bin" "$nore_bin"
) || exit 1

rm -f "$neuron_bin" "$nore_bin"
rm -rf "$neuron_sdk_bin"

echo "All modules built and tested successfully."
