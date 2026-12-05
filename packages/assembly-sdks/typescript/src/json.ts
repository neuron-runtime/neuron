import { SdkError } from "./diagnostics.js";

/** The subset of JavaScript values a canonical JSON manifest can represent. */
export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue };

const MAX_JSON_DEPTH = 64;

/**
 * Clone a value into a detached JSON snapshot, reporting the exact path of any
 * value that cannot be written to a canonical manifest. Cycles are rejected
 * instead of recursing forever, and non-plain objects are rejected instead of
 * being silently flattened into `{}`.
 */
export function cloneJsonValue(
  value: unknown,
  path: string,
  ancestors: readonly object[] = [],
  ancestorPaths: readonly string[] = [],
  depth = 0
): JsonValue {
  if (depth > MAX_JSON_DEPTH) {
    throw new SdkError({
      code: "INVALID_LITERAL",
      message: `value at "${path}" exceeds the maximum JSON nesting depth of ${MAX_JSON_DEPTH}`,
      path,
      hint: "Flatten the value or reference it from a capability instead.",
    });
  }

  if (value === null) return null;

  switch (typeof value) {
    case "string":
    case "boolean":
      return value;
    case "number":
      if (Number.isFinite(value)) return value;
      throw invalidLiteral(path, "numbers must be finite");
    case "undefined":
      throw invalidLiteral(path, "undefined is not a JSON value");
    case "bigint":
      throw invalidLiteral(path, "bigint is not a JSON value");
    case "symbol":
      throw invalidLiteral(path, "symbol is not a JSON value");
    case "function":
      throw new SdkError({
        code: "INVALID_LITERAL",
        message: `expression references cannot be nested inside literal mapping values at path "${path}"`,
        path,
        hint: "Bind a capability result or an assembly param instead of nesting an expression in a literal.",
      });
  }

  const object = value as object;
  const cycleAt = ancestors.indexOf(object);
  if (cycleAt >= 0) {
    throw new SdkError({
      code: "INVALID_LITERAL",
      message: `value at "${path}" contains a cycle back to "${ancestorPaths[cycleAt]}"`,
      path,
      hint: "Remove the circular reference; mapping literals must be plain JSON values.",
    });
  }
  const nextAncestors = [...ancestors, object];
  const nextPaths = [...ancestorPaths, path];

  if (Array.isArray(value)) {
    const out: JsonValue[] = [];
    for (let i = 0; i < value.length; i++) {
      if (!(i in value)) throw invalidLiteral(`${path}[${i}]`, "sparse arrays are not JSON values");
      out.push(cloneJsonValue(value[i], `${path}[${i}]`, nextAncestors, nextPaths, depth + 1));
    }
    return out;
  }

  if (!isPlainObject(value)) {
    throw invalidLiteral(path, "only plain objects and arrays are JSON values");
  }

  const entries = Object.entries(value).map(([key, entry]) => [
    key,
    cloneJsonValue(entry, `${path}.${key}`, nextAncestors, nextPaths, depth + 1),
  ] as const);
  // Object.fromEntries uses CreateDataProperty, so an authored "__proto__"
  // field remains ordinary data instead of mutating the output prototype.
  return Object.fromEntries(entries);
}

export function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value) as object | null;
  return prototype === null || prototype === Object.prototype;
}

function invalidLiteral(path: string, detail: string): SdkError {
  return new SdkError({
    code: "INVALID_LITERAL",
    message: `literal value at "${path}" is not valid JSON: ${detail}`,
    path,
    hint: "Use a string, finite number, boolean, null, array, or plain object.",
  });
}
