import { SdkError } from "../diagnostics.js";
import { cloneJsonValue, isPlainObject } from "../json.js";
import type { AssemblyManifest } from "../manifest.js";
import { validateFieldRules, type FieldRules } from "../schema.js";

const PORT_TYPES = new Set(["any", "string", "number", "boolean", "object", "array"]);
const VALUE_REF_KINDS = new Set([
  "capabilityResult",
  "capabilityParams",
  "assemblyParams",
  "variable",
  "literal",
  "array",
  "object",
]);
const MAX_VALUE_REF_DEPTH = 64;
const MAX_VALUE_REF_NODES = 4096;
const EXECUTION_MODES = new Set(["wait", "detach"]);
const RETRY_POLICIES = new Set(["none", "fixed", "exponential"]);

/**
 * Validates the shape of a manifest before the SDK CLI persists it. This is an
 * authoring-boundary check: the canonical Go compiler remains authoritative for
 * compiling and validating a manifest from every source language.
 */
export function validateManifestShape(value: unknown): AssemblyManifest {
  // Inspect recursive references before cloning the complete input manifest.
  // The ValueRef node/depth budget must bound this authoring boundary itself,
  // not only work performed after a potentially large snapshot allocation.
  validateManifestValueRefsBeforeClone(value);
  const snapshot = cloneJsonValue(value, "manifest") as unknown;
  if (!isPlainObject(snapshot)) throw invalidManifest("manifest", "expected an object");
  assertKeys(snapshot, [
    "apiVersion",
    "kind",
    "metadata",
    "variables",
    "capabilities",
    "bindings",
    "params",
    "result",
  ], "manifest");

  if (snapshot.apiVersion !== "neuron/v1") {
    throw invalidManifest("manifest.apiVersion", 'expected "neuron/v1"');
  }
  if (snapshot.kind !== "Assembly") {
    throw invalidManifest("manifest.kind", 'expected "Assembly"');
  }
  if (snapshot.metadata !== undefined) {
    if (!isPlainObject(snapshot.metadata)) {
      throw invalidManifest("manifest.metadata", "expected an object");
    }
    assertKeys(snapshot.metadata, ["name", "version"], "manifest.metadata");
    for (const key of ["name", "version"] as const) {
      if (snapshot.metadata[key] !== undefined && typeof snapshot.metadata[key] !== "string") {
        throw invalidManifest(`manifest.metadata.${key}`, "expected a string");
      }
    }
  }
  if (snapshot.variables !== undefined && !isPlainObject(snapshot.variables)) {
    throw invalidManifest("manifest.variables", "expected an object");
  }

  const capabilities = requireArray(snapshot.capabilities, "manifest.capabilities");
  if (capabilities.length === 0) {
    throw invalidManifest("manifest.capabilities", "expected at least one capability");
  }
  capabilities.forEach((capability, index) =>
    validateCapability(capability, `manifest.capabilities[${index}]`)
  );

  requireArray(snapshot.bindings, "manifest.bindings").forEach((binding, index) =>
    validateBinding(binding, `manifest.bindings[${index}]`)
  );
  if (snapshot.params !== undefined) {
    requireArray(snapshot.params, "manifest.params").forEach((port, index) =>
      validatePort(port, `manifest.params[${index}]`)
    );
  }
  if (snapshot.result !== undefined) validateResult(snapshot.result, "manifest.result");

  return snapshot as unknown as AssemblyManifest;
}

function validateCapability(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["name", "version", "description", "capabilityRuntime", "params", "results", "config"], path);
  requireNonEmptyString(value.name, `${path}.name`);
  for (const key of ["version", "description"] as const) {
    if (value[key] !== undefined && typeof value[key] !== "string") {
      throw invalidManifest(`${path}.${key}`, "expected a string");
    }
  }
  validateRuntime(value.capabilityRuntime, `${path}.capabilityRuntime`);
  requireArray(value.params, `${path}.params`).forEach((port, index) =>
    validatePort(port, `${path}.params[${index}]`)
  );
  requireArray(value.results, `${path}.results`).forEach((port, index) =>
    validatePort(port, `${path}.results[${index}]`)
  );
  if (value.config !== undefined && !isPlainObject(value.config)) {
    throw invalidManifest(`${path}.config`, "expected an object");
  }
}

function validateRuntime(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["name", "version", "registry", "runtimeConfig"], path);
  requireNonEmptyString(value.name, `${path}.name`);
  if (value.version !== undefined && typeof value.version !== "string") {
    throw invalidManifest(`${path}.version`, "expected a string");
  }
  if (value.registry !== undefined && typeof value.registry !== "string") {
    throw invalidManifest(`${path}.registry`, "expected a string");
  }
  if (value.runtimeConfig !== undefined) validateRuntimeConfig(value.runtimeConfig, `${path}.runtimeConfig`);
}

function validateRuntimeConfig(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["execution", "retry"], path);
  if (value.execution !== undefined) {
    if (!isPlainObject(value.execution)) throw invalidManifest(`${path}.execution`, "expected an object");
    assertKeys(value.execution, ["mode", "timeout"], `${path}.execution`);
    if (value.execution.mode !== undefined && !EXECUTION_MODES.has(value.execution.mode as string)) {
      throw invalidManifest(`${path}.execution.mode`, "expected wait or detach");
    }
    if (value.execution.timeout !== undefined && typeof value.execution.timeout !== "string") {
      throw invalidManifest(`${path}.execution.timeout`, "expected a string");
    }
  }
  if (value.retry !== undefined) {
    if (!isPlainObject(value.retry)) throw invalidManifest(`${path}.retry`, "expected an object");
    assertKeys(value.retry, ["policy", "maxAttempts", "initialBackoff", "maxBackoff"], `${path}.retry`);
    if (value.retry.policy !== undefined && !RETRY_POLICIES.has(value.retry.policy as string)) {
      throw invalidManifest(`${path}.retry.policy`, "expected none, fixed, or exponential");
    }
    if (value.retry.maxAttempts !== undefined && typeof value.retry.maxAttempts !== "number") {
      throw invalidManifest(`${path}.retry.maxAttempts`, "expected a number");
    }
    for (const key of ["initialBackoff", "maxBackoff"] as const) {
      if (value.retry[key] !== undefined && typeof value.retry[key] !== "string") {
        throw invalidManifest(`${path}.retry.${key}`, "expected a string");
      }
    }
  }
}

function validatePort(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["name", "type", "required", "nullable", "rules"], path);
  requireNonEmptyString(value.name, `${path}.name`);
  if (typeof value.type !== "string" || !PORT_TYPES.has(value.type)) {
    throw invalidManifest(`${path}.type`, "expected a supported port type");
  }
  if (typeof value.required !== "boolean") {
    throw invalidManifest(`${path}.required`, "expected a boolean");
  }
  if (typeof value.nullable !== "boolean") {
    throw invalidManifest(`${path}.nullable`, "expected a boolean");
  }
  if (value.rules !== undefined) {
    if (!isPlainObject(value.rules)) throw invalidManifest(`${path}.rules`, "expected an object");
    validateFieldRules(value.rules as unknown as FieldRules, `${path}.rules`);
  }
}

function validateBinding(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["from", "to", "joinPolicy", "mappings", "validations"], path);
  requireNonEmptyString(value.from, `${path}.from`);
  requireNonEmptyString(value.to, `${path}.to`);
  if (value.joinPolicy !== undefined && typeof value.joinPolicy !== "string") {
    throw invalidManifest(`${path}.joinPolicy`, "expected a string");
  }
  requireArray(value.mappings, `${path}.mappings`).forEach((mapping, index) => {
    const mappingPath = `${path}.mappings[${index}]`;
    if (!isPlainObject(mapping)) throw invalidManifest(mappingPath, "expected an object");
    assertKeys(mapping, ["target", "source", "expression"], mappingPath);
    requireNonEmptyString(mapping.target, `${mappingPath}.target`);
    if (mapping.source === undefined && mapping.expression === undefined) {
      throw invalidManifest(mappingPath, "expected a source or expression");
    }
    if (mapping.source !== undefined) validateValueRef(mapping.source, `${mappingPath}.source`);
    if (mapping.expression !== undefined && typeof mapping.expression !== "string") {
      throw invalidManifest(`${mappingPath}.expression`, "expected a string");
    }
  });
  requireArray(value.validations, `${path}.validations`).forEach((validation, index) => {
    const validationPath = `${path}.validations[${index}]`;
    if (!isPlainObject(validation)) throw invalidManifest(validationPath, "expected an object");
    assertKeys(validation, ["expression", "message"], validationPath);
    if (typeof validation.expression !== "string") {
      throw invalidManifest(`${validationPath}.expression`, "expected a string");
    }
    if (typeof validation.message !== "string") {
      throw invalidManifest(`${validationPath}.message`, "expected a string");
    }
  });
}

function validateResult(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["schema", "fields"], path);
  requireArray(value.schema, `${path}.schema`).forEach((port, index) =>
    validatePort(port, `${path}.schema[${index}]`)
  );
  requireArray(value.fields, `${path}.fields`).forEach((field, index) => {
    const fieldPath = `${path}.fields[${index}]`;
    if (!isPlainObject(field)) throw invalidManifest(fieldPath, "expected an object");
    assertKeys(field, ["name", "source"], fieldPath);
    requireNonEmptyString(field.name, `${fieldPath}.name`);
    validateValueRef(field.source, `${fieldPath}.source`);
  });
}


function validateManifestValueRefsBeforeClone(value: unknown): void {
  if (!isPlainObject(value)) return;

  if (Array.isArray(value.bindings)) {
    value.bindings.forEach((binding, bindingIndex) => {
      if (!isPlainObject(binding) || !Array.isArray(binding.mappings)) return;
      binding.mappings.forEach((mapping, mappingIndex) => {
        if (!isPlainObject(mapping) || mapping.source === undefined) return;
        validateValueRef(mapping.source, `manifest.bindings[${bindingIndex}].mappings[${mappingIndex}].source`);
      });
    });
  }

  if (isPlainObject(value.result) && Array.isArray(value.result.fields)) {
    value.result.fields.forEach((field, fieldIndex) => {
      if (!isPlainObject(field) || field.source === undefined) return;
      validateValueRef(field.source, `manifest.result.fields[${fieldIndex}].source`);
    });
  }
}

function validateValueRef(value: unknown, path: string): void {
  let nodes = 0;
  const ancestors = new Set<object>();

  const visit = (node: unknown, nodePath: string, depth: number): void => {
    if (depth > MAX_VALUE_REF_DEPTH) {
      throw invalidManifest(nodePath, `value reference exceeds maximum depth of ${MAX_VALUE_REF_DEPTH}`);
    }
    nodes += 1;
    if (nodes > MAX_VALUE_REF_NODES) {
      throw invalidManifest(nodePath, `value reference exceeds maximum node count of ${MAX_VALUE_REF_NODES}`);
    }
    if (!isPlainObject(node)) throw invalidManifest(nodePath, "expected an object");
    if (ancestors.has(node)) throw invalidManifest(nodePath, "value reference contains a cycle");
    ancestors.add(node);

    try {
      if (typeof node.kind !== "string" || !VALUE_REF_KINDS.has(node.kind)) {
        throw invalidManifest(`${nodePath}.kind`, "expected a supported value reference kind");
      }

      const validatePath = (): void => {
        if (node.path === undefined) return;
        const segments = requireArray(node.path, `${nodePath}.path`);
        if (
          segments.length > MAX_VALUE_REF_DEPTH ||
          !segments.every((segment) => typeof segment === "string" && segment.length > 0)
        ) {
          throw invalidManifest(`${nodePath}.path`, "expected at most 64 non-empty string segments");
        }
      };

      switch (node.kind) {
        case "capabilityResult":
        case "capabilityParams":
          assertKeys(node, ["kind", "capability", "path"], nodePath);
          requireNonEmptyString(node.capability, `${nodePath}.capability`);
          validatePath();
          return;
        case "assemblyParams":
        case "variable":
          assertKeys(node, ["kind", "path"], nodePath);
          validatePath();
          return;
        case "literal":
          assertKeys(node, ["kind", "value"], nodePath);
          if (!Object.prototype.hasOwnProperty.call(node, "value")) {
            throw invalidManifest(`${nodePath}.value`, "literal references require a value");
          }
          if (
            node.value !== null &&
            typeof node.value !== "string" &&
            typeof node.value !== "boolean" &&
            !(typeof node.value === "number" && Number.isFinite(node.value))
          ) {
            throw invalidManifest(`${nodePath}.value`, "literal values must be finite JSON scalars");
          }
          return;
        case "array": {
          assertKeys(node, ["kind", "items"], nodePath);
          const items = requireArray(node.items, `${nodePath}.items`);
          if (items.length > MAX_VALUE_REF_NODES - nodes) {
            throw invalidManifest(`${nodePath}.items`, `value reference exceeds maximum node count of ${MAX_VALUE_REF_NODES}`);
          }
          items.forEach((item, index) => visit(item, `${nodePath}.items[${index}]`, depth + 1));
          return;
        }
        case "object": {
          assertKeys(node, ["kind", "fields"], nodePath);
          if (!isPlainObject(node.fields)) {
            throw invalidManifest(`${nodePath}.fields`, "expected an object");
          }
          const keys = sortedValueRefKeys(node.fields, MAX_VALUE_REF_NODES - nodes, `${nodePath}.fields`);
          for (const key of keys) {
            if (key.trim().length === 0) throw invalidManifest(`${nodePath}.fields`, "object field names must be non-empty");
            visit(node.fields[key], `${nodePath}.fields.${key}`, depth + 1);
          }
          return;
        }
      }
    } finally {
      ancestors.delete(node);
    }
  };

  visit(value, path, 1);
}

function sortedValueRefKeys(value: Record<string, unknown>, remainingNodes: number, path: string): string[] {
  let count = 0;
  for (const key in value) {
    if (!Object.prototype.hasOwnProperty.call(value, key)) continue;
    count += 1;
    if (count > remainingNodes) {
      throw invalidManifest(path, `value reference exceeds maximum node count of ${MAX_VALUE_REF_NODES}`);
    }
  }
  return Object.keys(value).sort();
}

function requireArray(value: unknown, path: string): unknown[] {
  if (!Array.isArray(value)) throw invalidManifest(path, "expected an array");
  return value;
}

function requireNonEmptyString(value: unknown, path: string): string {
  if (typeof value !== "string" || value.length === 0) {
    throw invalidManifest(path, "expected a non-empty string");
  }
  return value;
}

function assertKeys(value: Record<string, unknown>, allowed: readonly string[], path: string): void {
  for (const key in value) {
    if (Object.prototype.hasOwnProperty.call(value, key) && !allowed.includes(key)) {
      throw invalidManifest(`${path}.${key}`, "unexpected field");
    }
  }
}

function invalidManifest(path: string, detail: string): SdkError {
  return new SdkError({
    code: "INVALID_MANIFEST",
    message: `manifest at "${path}" is invalid: ${detail}`,
    path,
    hint: "Build the manifest with Assembly(...).toManifest() or correct the default export.",
  });
}
