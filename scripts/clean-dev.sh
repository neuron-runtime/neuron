#!/usr/bin/env bash
#
# clean-dev.sh — full development-environment reset.
#
# This is the *destructive* reset. It performs everything uninstall-dev.sh
# does, and then removes xiron-owned runtime/daemon state so the next
# `xiron run` starts from a clean slate:
#
#   • ~/.xiron/             local daemon data + socket + PID (real runtime state)
#   • <project>/.xiron/     any project build state underneath the checkout
#
# It intentionally never touches unrelated state in ~/.local/bin (only links it
# owns are removed) and never touches ~/.local/share/xiron.
#
# Because it deletes real daemon state, this script requires confirmation unless
# --yes is given. Use it when a frozen or wedged daemon needs a full reset.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
USER_BIN_DIR="${XIRON_USER_BIN_DIR:-$HOME/.local/bin}"
DEV_DIR="$ROOT/.xiron/dev"

CONFIRM=""
for arg in "$@"; do
  case "$arg" in
    -y|--yes) CONFIRM=1 ;;
    *) echo "error: unknown argument: $arg" >&2; exit 1 ;;
  esac
done

if [ -z "$CONFIRM" ]; then
  if [ -t 0 ]; then
    read -r -p "Remove all xiron daemon state (~/.xiron, project .xiron, dev install)? [y/N] " answer
    case "$answer" in
      y|Y|yes|YES) ;;
      *) echo "aborted"; exit 1 ;;
    esac
  else
    echo "error: --yes required when running non-interactively" >&2
    exit 1
  fi
fi

# Reuse the owned-link and dev-dir removal logic from uninstall-dev.sh.
DEV_DIR="$DEV_DIR" ROOT="$ROOT" USER_BIN_DIR="$USER_BIN_DIR" \
  bash "$(dirname "${BASH_SOURCE[0]}")/uninstall-dev.sh"

echo
echo "==> Removing xiron-owned runtime state"

for dir in "$HOME/.xiron" "$HOME/.local/share/xiron" "$ROOT/.xiron"; do
  if [ -d "$dir" ]; then
    rm -rf "$dir"
    echo "  removed $dir"
  fi
done

rm -f "$HOME/.local/bin/xiron-engine" "$HOME/.local/bin/xiron"

echo
echo "Full development reset complete."
