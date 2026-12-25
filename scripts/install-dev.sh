#!/usr/bin/env bash
#
# install-dev.sh — make the current Xiron checkout feel installed.
#
# Builds the xiron CLI and the Xiron Engine daemon from the current checkout into
# a repo-owned, gitignored directory:
#
#     .xiron/dev/
#     ├── xiron          (application CLI binary)
#     ├── xiron-engine   (Xiron Engine daemon binary)
#     └── echo-executor  (reference executor, when built)
#
# then exposes them from ~/.local/bin via symlinks so the commands are usable
# from any directory without copying binaries into the system and without
# touching /usr/bin:
#
#     ~/.local/bin/
#     ├── xiron         -> <repo>/.xiron/dev/xiron
#     └── xiron-engine  -> <repo>/.xiron/dev/xiron-engine
#
# Symlinks, not copies: rebuilding the checkout (go build, then re-running this
# script) updates the installed commands in place)Skip stale copies.
#
# The installation is intentionally NON-destructive to user state: it never
# touches ~/.xiron/ (future executor store / execution state). Use
# clean-dev.sh for a full reset of user-owned Xiron state.
#
# Prerequisites: Go 1.26.5+, git. ~/.local/bin must be on PATH (a hint is
# printed if it is missing).

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
USER_BIN_DIR="${XIRON_USER_BIN_DIR:-$HOME/.local/bin}"
DEV_DIR="$ROOT/.xiron/dev"

# ---------------------------------------------------------------------------
# Preflight
# ---------------------------------------------------------------------------
for tool in go git; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "error: required tool not found: $tool" >&2
    echo "  xiron requires Go 1.26.5+ and git for development installs." >&2
    exit 1
  fi
done

if ! go version >/dev/null 2>&1; then
  echo "error: `go version` failed; is the Go toolchain installed correctly?" >&2
  exit 1
fi

# ---------------------------------------------------------------------------
# Regenerate the shared protocol buffers from their .proto source so the dev
# build never runs on a corrupted or stale generated file. Skipped with a
# warning when protoc is not installed.
# ---------------------------------------------------------------------------
if command -v protoc >/dev/null 2>&1; then
  "$ROOT/scripts/generate-proto.sh"
else
  echo "==> Skipped protoc regeneration (protoc not on PATH); using committed generated code"
fi

# ---------------------------------------------------------------------------
# Build binaries into the repo-owned dev directory
# ---------------------------------------------------------------------------
echo "==> Building xiron CLI"
mkdir -p "$DEV_DIR"
(
  cd "$ROOT" || exit 1
  go build -o "$DEV_DIR/xiron" ./application/cmd/xiron
)

echo "==> Building Xiron Engine daemon"
(
  cd "$ROOT" || exit 1
  go build -o "$DEV_DIR/xiron-engine" ./runtime/cmd/xiron-engine
)

# The reference echo executor is optional; build it when it compiles
# so the first e2e smoke test has a real executor to install.
if (cd "$ROOT/examples/executors/echo" && GOWORK=off go build -o "$DEV_DIR/echo-executor" .) 2>/dev/null; then
  echo "==> Built reference echo executor (examples/executors/echo)"
else
  echo "==> Skipped reference echo executor (does not compile; not required)"
fi

# ---------------------------------------------------------------------------
# Install symlinks into the user binary directory
# ---------------------------------------------------------------------------
echo "==> Installing development commands"
mkdir -p "$USER_BIN_DIR"

install_link() {
  local name="$1" target="$2"
  ln -sfn "$target" "$USER_BIN_DIR/$name"
  echo "  $USER_BIN_DIR/$name -> $target"
}

for name in xiron xiron-engine; do
  install_link "$name" "$DEV_DIR/$name"
done

# A stale `xiron`/`xiron-engine` file left in the checkout (e.g. from an old
# `go build -o xiron`) shadows the installed command whenever the current
# directory is on PATH — the shell prefers ./xiron over ~/.local/bin/xiron.
# Warn rather than delete: files outside .xiron/dev are not owned by this
# script.
for name in xiron xiron-engine; do
  if [ -f "$ROOT/$name" ] && [ -x "$ROOT/$name" ]; then
    echo
    echo "warning: $ROOT/$name exists and will shadow the installed command"
    echo "  whenever you run 'xiron'/'$name' from a directory on PATH containing it"
    echo "  (commonly the repo root when '.' is on PATH). Remove it:"
    echo
    echo "    rm $ROOT/$name"
  fi
done

# ---------------------------------------------------------------------------
# PATH hint
# ---------------------------------------------------------------------------
case ":$PATH:" in
  *":$USER_BIN_DIR:"*)
    echo
    echo "Development installation complete."
    echo
    echo "Verify from anywhere:"
    echo "  xiron version"
    echo "  xiron-engine version"
    ;;
  *)
    echo
    echo "Development installation complete, but $USER_BIN_DIR is not on PATH."
    echo "Add it (and re-source your shell), for example:"
    echo
    echo "  export PATH=\"$USER_BIN_DIR:\$PATH\""
    echo "  echo 'export PATH=\"$USER_BIN_DIR:\$PATH\"' >> ~/.bashrc   # or ~/.zshrc"
    echo
    echo "Then verify from anywhere:"
    echo "  xiron version"
    echo "  xiron-engine version"
    ;;
esac
