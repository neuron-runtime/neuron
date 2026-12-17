#!/usr/bin/env bash
set -euo pipefail

validator=(pnpm dlx ajv-cli@5.0.0 test --spec=draft2020 --strict=true --all-errors)

check() {
  local schema="$1" data="$2" expected="$3"
  echo "Validating $data against $schema (expected: $expected)"
  "${validator[@]}" -s "$schema" -d "$data" "$expected"
}

# Source and packaged manifests are two serializations/states of one Module
# document contract. They intentionally use the same schema and API version.
check schemas/neuron.module.schema.json schemas/fixtures/module.source.valid.json --valid
check schemas/neuron.module.schema.json schemas/fixtures/module.packaged.valid.json --valid
check schemas/neuron.module.schema.json schemas/fixtures/module.wasm.valid.json --valid
check schemas/neuron.module.schema.json schemas/fixtures/module.wasm.invalid-missing-abi.json --invalid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-kind.json --invalid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-path.json --invalid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-contract.json --invalid

check schemas/neuron.modules.lock.schema.json schemas/fixtures/modules-lock.valid.json --valid
check schemas/neuron.modules.lock.schema.json schemas/fixtures/modules-lock.invalid.json --invalid
check schemas/neuron.modules.lock.schema.json schemas/fixtures/modules-lock.invalid-executor-id.json --invalid

check schemas/neuron.executor.schema.json schemas/fixtures/executor-overlay.valid.json --valid
check schemas/neuron.executor.schema.json schemas/fixtures/executor-overlay.invalid-module-id.json --invalid

# JSON Schema covers document shape; semantic checks cover routes, operation
# uniqueness, default Executor resolution and local-only schema references.
node scripts/validate-module-routes.mjs
