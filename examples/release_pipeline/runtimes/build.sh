#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUNTIMES="$ROOT/runtimes"
CATALOG="$ROOT/catalog"
command -v go >/dev/null 2>&1 || { echo "Go is required to build local capability runtimes" >&2; exit 1; }
VERSION="${RUNTIME_VERSION:-1.0.0}"
if [[ ! "$VERSION" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-([0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*))?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
  echo "RUNTIME_VERSION must be a SemVer version" >&2
  exit 1
fi
GOOS_VALUE="$(go env GOOS)"
GOARCH_VALUE="$(go env GOARCH)"
PLATFORM="${GOOS_VALUE}-${GOARCH_VALUE}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

export GOWORK=off

build_one() {
  local command_name="$1" owner="$2" capability="$3" description="$4"
  local artifact_name="$owner-$capability"
  local binary="$TMP/$command_name"
  local package_dir="$CATALOG/$owner/$capability/$VERSION"
  mkdir -p "$package_dir"
  (cd "$RUNTIMES" && go build -trimpath -ldflags="-s -w" -o "$binary" "./cmd/$command_name")
  install -m 0755 "$binary" "$package_dir/$artifact_name"
  local digest
  if command -v sha256sum >/dev/null 2>&1; then
    digest="$(sha256sum "$package_dir/$artifact_name" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    digest="$(shasum -a 256 "$package_dir/$artifact_name" | awk '{print $1}')"
  else
    echo "sha256sum or shasum is required to package runtime artifacts" >&2
    exit 1
  fi
  cat > "$package_dir/runtime.json" <<MANIFEST
{
  "apiVersion": "neuron/v1",
  "kind": "CapabilityRuntime",
  "metadata": {
    "name": "$owner:$capability",
    "version": "$VERSION",
    "description": "$description"
  },
  "runtime": {
    "type": "process",
    "entrypoint": "$artifact_name",
    "protocol": "neuron/capability-runtime-v1-json"
  },
  "capabilities": ["$owner:$capability"],
  "features": [],
  "platforms": {
    "$PLATFORM": {
      "artifact": "$artifact_name",
      "sha256": "sha256:$digest"
    }
  }
}
MANIFEST
  tar -C "$package_dir" -czf "$package_dir/$owner-$capability-$VERSION-capability-runtime.neuron.tar.gz" runtime.json "$artifact_name"
  echo "packaged $owner:$capability@$VERSION ($PLATFORM)"
}

rm -rf "$CATALOG"
build_one checks release validate validate "Validates release descriptors and artifact digest declarations"
build_one artifacts release artifacts "Calculates a canonical aggregate digest from supplied artifact SHA-256 values"
build_one deploy release deploy "Returns an idempotent deployment simulation receipt"
build_one upstream release project-config "Provides fixed descriptor and public read-only REST request configuration"
echo "local capability runtime catalog: $CATALOG"
