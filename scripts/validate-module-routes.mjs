import { readFileSync } from "node:fs";

const cases = [
  ["schemas/fixtures/module.source.valid.json", true],
  ["schemas/fixtures/module.packaged.valid.json", true],
  ["schemas/fixtures/module.invalid-missing-executor.json", false],
  ["schemas/fixtures/module.invalid-duplicate-operation.json", false],
  ["schemas/fixtures/module.invalid-remote-ref.json", false],
  ["schemas/fixtures/module.wasm.invalid-missing-abi.json", false],
];

function fail(message) {
  throw new Error(message);
}

function validateLocalReferences(value, context) {
  if (Array.isArray(value)) {
    value.forEach((item, index) => validateLocalReferences(item, `${context}[${index}]`));
    return;
  }
  if (!value || typeof value !== "object") return;

  for (const key of ["$ref", "$id"]) {
    if (typeof value[key] !== "string") continue;
    const reference = value[key];
    if (
      reference.startsWith("/") ||
      reference.startsWith(String.fromCharCode(92)) ||
      /^[A-Za-z][A-Za-z0-9+.-]*:/.test(reference) ||
      reference.includes(String.fromCharCode(92)) ||
      reference.split(/[/?#]/).includes("..")
    ) {
      fail(`${context}: ${key} must be a package-local reference; received "${reference}"`);
    }
  }

  for (const [key, child] of Object.entries(value)) {
    validateLocalReferences(child, `${context}.${key}`);
  }
}

function validateModule(document, path) {
  const executorIds = Object.keys(document.executors ?? {});
  const executorSet = new Set(executorIds);
  const defaultExecutor = document.defaultExecutor;

  if (defaultExecutor && !executorSet.has(defaultExecutor)) {
    fail(`${path}: defaultExecutor "${defaultExecutor}" is not declared in executors`);
  }
  if (executorIds.length > 1 && !defaultExecutor) {
    fail(`${path}: a multi-Executor Module must declare defaultExecutor`);
  }

  const operationsByExecutor = new Map();
  for (const [exportName, exported] of Object.entries(document.exports ?? {})) {
    const executor = exported.executor ?? defaultExecutor ?? (executorIds.length === 1 ? executorIds[0] : undefined);
    if (!executor || !executorSet.has(executor)) {
      fail(`${path}: Export "${exportName}" resolves to missing or ambiguous Executor "${executor ?? ""}"`);
    }

    const operation = exported.operation ?? exportName;
    const operations = operationsByExecutor.get(executor) ?? new Set();
    if (operations.has(operation)) {
      fail(`${path}: Executor "${executor}" has duplicate operation ID "${operation}"`);
    }
    operations.add(operation);
    operationsByExecutor.set(executor, operations);

    for (const field of ["input", "output"]) {
      const contract = exported[field];
      if (document.types) {
        if (typeof contract !== "string") {
          fail(`${path}: Export "${exportName}" field "${field}" must name an exported TypeScript type when "types" is declared`);
        }
      } else {
        if ((typeof contract !== "object" || contract === null) && typeof contract !== "boolean") {
          fail(`${path}: Export "${exportName}" field "${field}" must be a JSON Schema document when "types" is absent`);
        }
        validateLocalReferences(contract, `${path}:exports.${exportName}.${field}`);
      }
    }
  }

  for (const [executorId, executor] of Object.entries(document.executors ?? {})) {
    if (executor.runtime && !executor.artifacts) {
      fail(`${path}: packaged Executor "${executorId}" has runtime metadata but no verified artifacts`);
    }
    if (executor.runtime?.kind === "wasm") {
      for (const [target, artifact] of Object.entries(executor.artifacts ?? {})) {
        if (typeof artifact.wasiAbi !== "string" || artifact.wasiAbi.length === 0) {
          fail(`${path}: WASM artifact "${executorId}/${target}" must declare its WASI ABI`);
        }
      }
    }
  }
}

for (const [path, shouldBeValid] of cases) {
  const document = JSON.parse(readFileSync(path, "utf8"));
  try {
    validateModule(document, path);
    if (!shouldBeValid) fail(`${path}: expected semantic validation to fail`);
    console.log(`${path} passed semantic validation`);
  } catch (error) {
    if (shouldBeValid) throw error;
    console.log(`${path} rejected as expected: ${error.message}`);
  }
}
