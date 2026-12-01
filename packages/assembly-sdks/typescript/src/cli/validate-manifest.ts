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
]);
const EXECUTION_MODES = new Set(["wait", "detach"]);
const RETRY_POLICIES = new Set(["none", "fixed", "exponential"]);

/**
 * Validates the shape of a manifest before the SDK CLI persists it. This is an
 * authoring-boundary check: the canonical Go compiler remains authoritative for
 * compiling and validating a manifest from every source language.
 */
export function validateManifestShape(value: unknown): AssemblyManifest {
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

function validateValueRef(value: unknown, path: string): void {
  if (!isPlainObject(value)) throw invalidManifest(path, "expected an object");
  assertKeys(value, ["kind", "capability", "path", "value"], path);
  if (typeof value.kind !== "string" || !VALUE_REF_KINDS.has(value.kind)) {
    throw invalidManifest(`${path}.kind`, "expected a supported value reference kind");
  }
  if (value.capability !== undefined && typeof value.capability !== "string") {
    throw invalidManifest(`${path}.capability`, "expected a string");
  }
  if (value.path !== undefined) {
    const segments = requireArray(value.path, `${path}.path`);
    if (!segments.every((segment) => typeof segment === "string")) {
      throw invalidManifest(`${path}.path`, "expected an array of strings");
    }
  }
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
  for (const key of Object.keys(value)) {
    if (!allowed.includes(key)) throw invalidManifest(`${path}.${key}`, "unexpected field");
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
