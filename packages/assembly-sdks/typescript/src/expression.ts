declare const expressionBrand: unique symbol;
declare const computedExpressionBrand: unique symbol;

import { SdkError } from "./diagnostics.js";
import { cloneJsonValue, isPlainObject, type JsonValue } from "./json.js";
import type { ValueRefManifest } from "./manifest.js";

type OrderingOperators<T> = T extends number ? {
  greaterThan(value: T): ComputedExpression<boolean>;
  greaterThanOrEqualTo(value: T): ComputedExpression<boolean>;
  lessThan(value: T): ComputedExpression<boolean>;
  lessThanOrEqualTo(value: T): ComputedExpression<boolean>;
} : {};

type BooleanOperators<T> = T extends boolean ? {
  and(other: Expression<boolean>): ComputedExpression<boolean>;
  or(other: Expression<boolean>): ComputedExpression<boolean>;
} : {};

/**
 * A reference to data exposed by a capability or the assembly. Operators on a
 * reference produce a computed predicate, which is deliberately not a valid
 * mapping value.
 */
export type Expression<T = unknown> = {
  readonly [expressionBrand]: T;
  equals(value: T): ComputedExpression<boolean>;
  notEquals(value: T): ComputedExpression<boolean>;
  toString(): string;
  valueOf(): string;
} & OrderingOperators<T> & BooleanOperators<T>;

/** The result of a comparison or boolean operator. Useful in conditions only. */
export type ComputedExpression<T = boolean> = Expression<T> & { readonly [computedExpressionBrand]: true };

/** A plain data reference: accepts references, rejects computed predicates. */
export type DataExpression<T = unknown> = Expression<T> & { readonly [computedExpressionBrand]?: never };

type Primitive = string | number | boolean | bigint | null | undefined;

/**
 * Expressionify models a source value as pure references. Every leaf is a
 * {@link DataExpression}, and arrays and objects recurse so a nested field can
 * be read and compared exactly like a top-level one.
 */
export type Expressionify<T> =
  [T] extends [Primitive]
    ? DataExpression<T>
    : T extends readonly (infer U)[]
      ? ExpressionArray<U>
      : T extends object
        ? { readonly [K in keyof T]: Expressionify<T[K]> }
        : DataExpression<T>;

/**
 * The recursive expression surface of an array. Each element is itself an
 * expression. There is no synthetic `length` member: the canonical array
 * reference carries only `items`, so a computed array length is not part of
 * the mapping contract.
 */
export type ExpressionArray<T> = { readonly [index: number]: Expressionify<T> };

/**
 * BindValue is the recursive authoring surface of a mapping value. Every leaf
 * may be a literal or a {@link DataExpression}, and arrays and objects compose
 * recursively, so a container can mix literals with references at any depth.
 *
 * It is deliberately separate from {@link Expressionify}: reading a source
 * field must always yield an expression, while authoring a mapping value may
 * use a literal wherever a reference is not required.
 */
export type BindValue<T> =
  [T] extends [Primitive]
    ? T | DataExpression<T>
    : T extends readonly (infer U)[]
      ? ReadonlyArray<BindValue<U>>
      : T extends object
        ? { [K in keyof T]: BindValue<T[K]> }
        : T | DataExpression<T>;

export interface SourceContext<TResult extends object> {
  readonly result: Expressionify<TResult>;
}

export interface ExecutionContext<TParams extends object> {
  readonly params: Expressionify<TParams>;
}

interface ExpressionRecord {
  ref?: string;
  segments: string[];
  computed?: boolean;
}

const expressionRecords = new WeakMap<object, ExpressionRecord>();

/**
 * createExpressionProxy builds a lazily-evaluated expression proxy.
 *
 * `path` is the CEL expression the proxy compiles to. `ref`, when provided,
 * is the identity of the capability whose result/params the expression
 * references; it lets the compiler derive execution edges from data
 * references instead of an explicit composition tree. Proxies created from a
 * generic source/execution context carry no ref. `segments` records the
 * semantic segments the path is made of (for example ["source", "result"] as
 * the root) so that mappings can be emitted structurally.
 */
export function createExpressionProxy<T>(
  path: string,
  ref?: string,
  segments: string[] = [],
  computed = false
): Expressionify<T> {
  const handler: ProxyHandler<(...args: unknown[]) => string> = {
    get(_target, prop) {
      if (prop === Symbol.toPrimitive || prop === "toString" || prop === "valueOf") {
        return () => path;
      }
      if (prop === "then") return undefined;
      if (typeof prop === "string" && METHOD_OPERATORS.has(prop)) {
        return (value: unknown) => comparison(`${path} ${METHOD_OPERATORS.get(prop)} ${serialize(value)}`, ref);
      }
      if (prop === "and") {
        return (other: Expression<boolean>) => comparison(`(${path}) && (${String(other)})`, ref);
      }
      if (prop === "or") {
        return (other: Expression<boolean>) => comparison(`(${path}) || (${String(other)})`, ref);
      }
      return createExpressionProxy<unknown>(`${path}.${String(prop)}`, ref, [
        ...segments,
        String(prop),
      ]);
    },
    apply() {
      return path;
    },
  };

  const proxy = new Proxy(() => path, handler) as unknown as Expressionify<T>;
  expressionRecords.set(proxy as unknown as object, { ref, segments, computed });
  return proxy;
}

/**
 * expressionRef returns the capability identity a bound expression references,
 * or undefined when the expression is execution-scoped or literal.
 */
export function expressionRef(value: unknown): string | undefined {
  if (typeof value !== "function") return undefined;
  return expressionRecords.get(value as unknown as object)?.ref;
}

/**
 * referencedCapabilities returns every distinct capability identity a
 * structured reference reads from, recursing through `array` items and
 * `object` fields. Order is first encounter order, so it is deterministic for
 * a given reference. It returns an empty list for a pure literal or
 * assembly-param reference, and ignores capability-scoped refs that do not yet
 * carry an identity (the binding qualifies those against its own source).
 */
export function referencedCapabilities(reference: ValueRefManifest): string[] {
  const refs = new Set<string>();
  const visit = (node: ValueRefManifest): void => {
    if (
      (node.kind === "capabilityResult" || node.kind === "capabilityParams") &&
      node.capability
    ) {
      refs.add(node.capability);
    }
    if (node.kind === "array") {
      for (const item of node.items ?? []) visit(item);
    } else if (node.kind === "object") {
      for (const field of Object.values(node.fields ?? {})) visit(field);
    }
  };
  visit(reference);
  return [...refs];
}

const MAX_VALUE_REF_DEPTH = 64;
const MAX_VALUE_REF_NODES = 4096;

/**
 * toValueRef converts a mapping value into the canonical structured value
 * reference the canonical manifest expects. Expression proxies resolve to
 * capabilityResult / capabilityParams / assemblyParams references; arrays and
 * plain objects become recursive `array`/`object` references; every remaining
 * scalar becomes a literal.
 *
 * The conversion is bounded and safe for author-supplied values: recursion is
 * capped at {@link MAX_VALUE_REF_DEPTH} and {@link MAX_VALUE_REF_NODES}, cycles
 * are rejected with the path that closes the loop, sparse arrays and non-JSON
 * leaves are rejected, and expression operator results are never accepted as
 * mapping values.
 *
 * capabilityResult and capabilityParams references may or may not carry a
 * capability identity. When it is absent the caller must qualify the reference
 * with the binding's source capability before emitting the mapping.
 */
export function toValueRef(value: unknown, path = "mapping"): ValueRefManifest {
  return toValueRefAt(value, path, [], [], 0, { nodes: 0 });
}

interface ConversionState {
  nodes: number;
}

function toValueRefAt(
  value: unknown,
  path: string,
  ancestors: readonly object[],
  ancestorPaths: readonly string[],
  depth: number,
  state: ConversionState
): ValueRefManifest {
  if (depth > MAX_VALUE_REF_DEPTH) {
    throw new SdkError({
      code: "INVALID_MAPPING",
      message: `mapping value at "${path}" exceeds the maximum reference depth of ${MAX_VALUE_REF_DEPTH}`,
      path,
      hint: "Flatten the value or split it across multiple mappings.",
    });
  }
  state.nodes += 1;
  if (state.nodes > MAX_VALUE_REF_NODES) {
    throw new SdkError({
      code: "INVALID_MAPPING",
      message: `mapping value at "${path}" exceeds the maximum reference node count of ${MAX_VALUE_REF_NODES}`,
      path,
      hint: "Split the value across mappings or reference a capability field instead.",
    });
  }

  if (typeof value === "function") {
    const record = expressionRecords.get(value as unknown as object);
    if (!record || record.segments.length < 2 || record.computed) {
      throw new SdkError({
        code: "INVALID_MAPPING",
        message: `mapping value "${String(value)}" is an expression operator result; mapping values must be plain references or literals`,
        path,
        hint: "Use a condition for predicates and a capability field or literal for mapping values.",
      });
    }
    const [root, scope] = record.segments;
    const refPath = record.segments.slice(2);
    if (root === "source" && scope === "result") {
      return { kind: "capabilityResult", capability: record.ref, path: refPath };
    }
    if (root === "source" && scope === "params") {
      return { kind: "capabilityParams", capability: record.ref, path: refPath };
    }
    if (root === "execution" && scope === "params") {
      return { kind: "assemblyParams", path: refPath };
    }
    throw new SdkError({
      code: "INVALID_MAPPING",
      message: `mapping value "${String(value)}" is not a supported reference; use a capability result/params field or an assembly param`,
      path,
    });
  }

  if (Array.isArray(value) || isPlainObject(value)) {
    const cycleAt = ancestors.indexOf(value);
    if (cycleAt >= 0) {
      throw new SdkError({
        code: "INVALID_MAPPING",
        message: `mapping value at "${path}" contains a cycle back to "${ancestorPaths[cycleAt]}"`,
        path,
        hint: "Remove the circular reference; mapping values must be acyclic.",
      });
    }
    const nextAncestors = [...ancestors, value];
    const nextPaths = [...ancestorPaths, path];

    if (Array.isArray(value)) {
      const items: ValueRefManifest[] = [];
      for (let index = 0; index < value.length; index++) {
        if (!(index in value)) {
          throw new SdkError({
            code: "INVALID_MAPPING",
            message: `array at "${path}" is sparse; mapping arrays must be dense JSON arrays`,
            path: `${path}[${index}]`,
            hint: "Fill every index or reference the array from a capability.",
          });
        }
        items.push(
          toValueRefAt(value[index], `${path}[${index}]`, nextAncestors, nextPaths, depth + 1, state)
        );
      }
      return { kind: "array", items };
    }

    const fields: Record<string, ValueRefManifest> = {};
    for (const [key, entry] of Object.entries(value)) {
      if (key.length === 0) {
        throw new SdkError({
          code: "INVALID_MAPPING",
          message: `object at "${path}" has an empty field name; mapping object keys must be non-empty`,
          path,
        });
      }
      fields[key] = toValueRefAt(entry, `${path}.${key}`, nextAncestors, nextPaths, depth + 1, state);
    }
    return { kind: "object", fields };
  }

  return { kind: "literal", value: cloneJsonValue(value, `${path}.value`) };
}

/**
 * Detaches a value reference and its literal payload from a composition,
 * copying composite `items`/`fields` recursively so a caller-owned container
 * can never mutate an emitted reference.
 */
export function cloneValueRef(source: ValueRefManifest, path = "mapping"): ValueRefManifest {
  const cloned: ValueRefManifest = { kind: source.kind };
  if (source.capability !== undefined) cloned.capability = source.capability;
  if (source.path !== undefined) cloned.path = [...source.path];
  if (source.value !== undefined) {
    cloned.value = cloneJsonValue(source.value, `${path}.value`) as JsonValue;
  }
  if (source.items !== undefined) {
    cloned.items = source.items.map((item, index) =>
      cloneValueRef(item, `${path}.items[${index}]`)
    );
  }
  if (source.fields !== undefined) {
    const fields: Record<string, ValueRefManifest> = {};
    for (const [key, field] of Object.entries(source.fields)) {
      fields[key] = cloneValueRef(field, `${path}.fields.${key}`);
    }
    cloned.fields = fields;
  }
  return cloned;
}

export function createSourceContext<TResult extends object>(): SourceContext<TResult> {
  return {
    get result() {
      return createExpressionProxy<TResult>("source.result", undefined, ["source", "result"]);
    },
  };
}

export function createExecutionContext<TParams extends object>(): ExecutionContext<TParams> {
  return {
    get params() {
      return createExpressionProxy<TParams>("execution.params", undefined, ["execution", "params"]);
    },
  };
}

function comparison(path: string, ref?: string): ComputedExpression<boolean> {
  return createExpressionProxy<boolean>(path, ref, [], true) as unknown as ComputedExpression<boolean>;
}

function serialize(value: unknown): string {
  if (isExpression(value)) return String(value);
  if (typeof value === "string") return `'${value.replaceAll("'", "\\'")}'`;
  if (typeof value === "boolean" || typeof value === "number" || typeof value === "bigint") {
    return String(value);
  }
  if (value === null || value === undefined) return "null";
  return JSON.stringify(value);
}

function isExpression(value: unknown): value is Expression<unknown> {
  return typeof value === "function";
}

const METHOD_OPERATORS = new Map<string, string>([
  ["equals", "=="],
  ["notEquals", "!="],
  ["greaterThan", ">"],
  ["greaterThanOrEqualTo", ">="],
  ["lessThan", "<"],
  ["lessThanOrEqualTo", "<="],
]);
