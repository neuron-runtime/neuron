#!/usr/bin/env bash
set -euo pipefail

validator=(pnpm dlx ajv-cli@5.0.0 test --spec=draft2020 --strict=true --all-errors)

check() {
  local schema="$1" data="$2" expected="$3"
  echo "Validating $data against $schema (expected: $expected)"
  "${validator[@]}" -s "$schema" -d "$data" "$expected"
}

check schemas/neuron.module.schema.json schemas/fixtures/module.valid.json --valid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-missing-executor.json --valid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid.json --invalid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-path.json --invalid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-build-directory.json --invalid
check schemas/neuron.module.schema.json schemas/fixtures/module.invalid-entrypoint.json --invalid
check schemas/neuron.module.package.schema.json schemas/fixtures/module-package.valid.json --valid
check schemas/neuron.module.package.schema.json schemas/fixtures/module-package.invalid-missing-executor.json --valid
check schemas/neuron.module.package.schema.json schemas/fixtures/module-package.invalid.json --invalid
check schemas/neuron.module.package.schema.json schemas/fixtures/module-package.invalid-path.json --invalid
check schemas/neuron.module.package.schema.json schemas/fixtures/module-package.invalid-entrypoint.json --invalid
check schemas/neuron.modules.lock.schema.json schemas/fixtures/modules-lock.valid.json --valid
check schemas/neuron.modules.lock.schema.json schemas/fixtures/modules-lock.invalid.json --invalid
check schemas/neuron.modules.lock.schema.json schemas/fixtures/modules-lock.invalid-executor-id.json --invalid

node scripts/validate-module-routes.mjs
