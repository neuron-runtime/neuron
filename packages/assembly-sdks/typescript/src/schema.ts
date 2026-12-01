declare const schemaBrand: unique symbol;

import { SdkError } from "./diagnostics.js";
import { cloneJsonValue, isPlainObject } from "./json.js";

/** JSON values allowed in an `enum` rule. */
export type RuleEnumValue = string | number | boolean | null;

/** A detached, JSON-serializable rule map in a canonical manifest port. */
export type RuleManifest = Record<string, unknown>;

/**
 * The complete authoring rule subset. Any other key is rejected locally so an
 * unsupported rule cannot reach the canonical manifest silently. The compiler
 * remains authoritative for validating rules from every source language.
 */
export interface FieldRules {
  type: string;
  required?: boolean;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  format?: string;
  minimum?: number;
  maximum?: number;
  exclusiveMinimum?: number;
  exclusiveMaximum?: number;
  multipleOf?: number;
  minItems?: number;
  maxItems?: number;
  uniqueItems?: boolean;
  enum?: RuleEnumValue[];
  nullable?: boolean;
  properties?: Record<string, FieldRules>;
  items?: FieldRules;
}

export interface SchemaField<T = unknown, TRequired extends boolean = false> {
  readonly [schemaBrand]: T;
  readonly __type: T;
  readonly __required: TRequired;
  readonly __rules: FieldRules;
  /** Allows null in addition to the declared type. */
  nullable(): this;
  /** Restricts the field to the listed JSON values of this field's type. */
  enum<V extends T & RuleEnumValue>(values: readonly V[]): this;
}

export type SchemaObject = Record<string, SchemaField<unknown, boolean>>;

type RequiredSchemaKeys<S extends SchemaObject> = {
  [K in keyof S]-?: S[K] extends SchemaField<unknown, true> ? K : never;
}[keyof S];

type OptionalSchemaKeys<S extends SchemaObject> = Exclude<keyof S, RequiredSchemaKeys<S>>;

export type InferSchema<S extends SchemaObject> = {
  [K in RequiredSchemaKeys<S>]: S[K] extends SchemaField<infer T, boolean> ? T : never;
} & {
  [K in OptionalSchemaKeys<S>]?: S[K] extends SchemaField<infer T, boolean> ? T : never;
};

/** Mirrors an author's object type as schema fields, keeping optional keys optional. */
export type Schema<T extends object> = {
  [K in keyof T]: SchemaField<Exclude<T[K], undefined>, undefined extends T[K] ? false : true>;
};

export type Infer<S extends SchemaObject> = InferSchema<S>;

function makeField<T, TRequired extends boolean>(rules: FieldRules): SchemaField<T, TRequired> {
  return {
    __type: undefined as T,
    __required: Boolean(rules.required) as TRequired,
    __rules: rules,
    nullable() {
      rules.nullable = true;
      return this;
    },
    enum<V extends T & RuleEnumValue>(values: readonly V[]) {
      rules.enum = [...values] as RuleEnumValue[];
      return this;
    },
  } as SchemaField<T, TRequired>;
}

export interface StringField<TRequired extends boolean = false> extends SchemaField<string, TRequired> {
  minimumLength(length: number): StringField<TRequired>;
  maximumLength(length: number): StringField<TRequired>;
  matches(regex: string | RegExp): StringField<TRequired>;
  email(): StringField<TRequired>;
  uuid(): StringField<TRequired>;
  required(): StringField<true>;
  min(length: number): StringField<TRequired>;
  max(length: number): StringField<TRequired>;
  pattern(regex: string | RegExp): StringField<TRequired>;
}

export function string(): StringField {
  const rules: FieldRules = { type: "string" };
  const field = {
    ...makeField<string, false>(rules),
    minimumLength(length: number) {
      rules.minLength = length;
      return field;
    },
    maximumLength(length: number) {
      rules.maxLength = length;
      return field;
    },
    matches(regex: string | RegExp) {
      rules.pattern = regex instanceof RegExp ? regex.source : regex;
      return field;
    },
    email() {
      rules.format = "email";
      return field;
    },
    uuid() {
      rules.format = "uuid";
      return field;
    },
    required() {
      rules.required = true;
      return field as unknown as StringField<true>;
    },
    min(length: number) {
      return field.minimumLength(length);
    },
    max(length: number) {
      return field.maximumLength(length);
    },
    pattern(regex: string | RegExp) {
      return field.matches(regex);
    },
  } as StringField;
  return field;
}

export interface NumberField<TRequired extends boolean = false> extends SchemaField<number, TRequired> {
  minimum(value: number): NumberField<TRequired>;
  maximum(value: number): NumberField<TRequired>;
  exclusiveMinimum(value: number): NumberField<TRequired>;
  exclusiveMaximum(value: number): NumberField<TRequired>;
  integer(): NumberField<TRequired>;
  required(): NumberField<true>;
  min(value: number): NumberField<TRequired>;
  max(value: number): NumberField<TRequired>;
  exclusiveMin(value: number): NumberField<TRequired>;
  exclusiveMax(value: number): NumberField<TRequired>;
}

export function number(): NumberField {
  const rules: FieldRules = { type: "number" };
  const field = {
    ...makeField<number, false>(rules),
    minimum(value: number) {
      rules.minimum = value;
      return field;
    },
    maximum(value: number) {
      rules.maximum = value;
      return field;
    },
    exclusiveMinimum(value: number) {
      rules.exclusiveMinimum = value;
      return field;
    },
    exclusiveMaximum(value: number) {
      rules.exclusiveMaximum = value;
      return field;
    },
    integer() {
      rules.multipleOf = 1;
      return field;
    },
    required() {
      rules.required = true;
      return field as unknown as NumberField<true>;
    },
    min(value: number) {
      return field.minimum(value);
    },
    max(value: number) {
      return field.maximum(value);
    },
    exclusiveMin(value: number) {
      return field.exclusiveMinimum(value);
    },
    exclusiveMax(value: number) {
      return field.exclusiveMaximum(value);
    },
  } as NumberField;
  return field;
}

export interface BooleanField<TRequired extends boolean = false> extends SchemaField<boolean, TRequired> {
  required(): BooleanField<true>;
}

export function boolean(): BooleanField {
  const rules: FieldRules = { type: "boolean" };
  const field = {
    ...makeField<boolean, false>(rules),
    required() {
      rules.required = true;
      return field as unknown as BooleanField<true>;
    },
  } as BooleanField;
  return field;
}

export interface ListField<T = unknown, TRequired extends boolean = false> extends SchemaField<T[], TRequired> {
  minimumItems(count: number): ListField<T, TRequired>;
  maximumItems(count: number): ListField<T, TRequired>;
  uniqueItems(): ListField<T, TRequired>;
  of<U>(item: SchemaField<U, boolean>): ListField<U, TRequired>;
  required(): ListField<T, true>;
  minItems(count: number): ListField<T, TRequired>;
  maxItems(count: number): ListField<T, TRequired>;
}

export function list<T = unknown, TRequired extends boolean = false>(
  item?: SchemaField<T, boolean>
): ListField<T, TRequired> {
  const rules: FieldRules = { type: "array" };
  if (item) rules.items = item.__rules;
  const field = {
    ...makeField<T[], false>(rules),
    minimumItems(count: number) {
      rules.minItems = count;
      return field;
    },
    maximumItems(count: number) {
      rules.maxItems = count;
      return field;
    },
    uniqueItems() {
      rules.uniqueItems = true;
      return field;
    },
    of<U>(nextItem: SchemaField<U, boolean>) {
      rules.items = nextItem.__rules;
      return field as unknown as ListField<U, TRequired>;
    },
    required() {
      rules.required = true;
      return field as unknown as ListField<T, true>;
    },
    minItems(count: number) {
      return field.minimumItems(count);
    },
    maxItems(count: number) {
      return field.maximumItems(count);
    },
  } as ListField<T, TRequired>;
  return field;
}

export interface RecordField<T extends object = Record<string, unknown>, TRequired extends boolean = false>
  extends SchemaField<T, TRequired> {
  required(): RecordField<T, true>;
  properties(properties: SchemaObject): RecordField<T, TRequired>;
}

export function record<S extends SchemaObject>(properties: S): RecordField<InferSchema<S>>;
export function record<T extends object = Record<string, unknown>>(): RecordField<T>;
export function record<T extends object = Record<string, unknown>>(properties?: SchemaObject): RecordField<T> {
  const rules: FieldRules = { type: "object" };
  if (properties) rules.properties = propertyRules(properties);
  const field = {
    ...makeField<T, false>(rules),
    required() {
      rules.required = true;
      return field as unknown as RecordField<T, true>;
    },
    properties(nextProperties: SchemaObject) {
      rules.properties = propertyRules(nextProperties);
      return field;
    },
  } as RecordField<T>;
  return field;
}

function propertyRules(properties: SchemaObject): Record<string, FieldRules> {
  const out: Record<string, FieldRules> = {};
  for (const [name, field] of Object.entries(properties)) {
    out[name] = field.__rules;
  }
  return out;
}

/**
 * Deep-copies schema rules at the manifest boundary. Schema fields are mutable
 * builders; a manifest must be a snapshot and must not change when a builder is
 * reused or modified after schema declaration.
 */
export function cloneFieldRules<T extends FieldRules>(rules: T): T {
  return cloneJsonValue(rules, "rules") as unknown as T;
}

/** Deep-copies an already-validated rule map at the manifest boundary. */
export function cloneRuleManifest(rules: RuleManifest): RuleManifest {
  return cloneJsonValue(rules, "rules") as unknown as RuleManifest;
}

export function schemaToManifest(schema: SchemaObject): {
  ports: Array<{
    name: string;
    type: "any" | "string" | "number" | "boolean" | "object" | "array";
    required: boolean;
    rules?: RuleManifest;
  }>;
  rules: Record<string, RuleManifest>;
} {
  if (!isPlainObject(schema)) {
    throw new SdkError({
      code: "INVALID_RULE",
      message: "schema must be an object mapping field names to schema fields",
      path: "schema",
    });
  }

  const ports: Array<{
    name: string;
    type: "any" | "string" | "number" | "boolean" | "object" | "array";
    required: boolean;
    rules?: RuleManifest;
  }> = [];
  const rules: Record<string, RuleManifest> = {};

  for (const [name, field] of Object.entries(schema)) {
    const path = `schema.${name}`;
    if (!field || typeof field !== "object" || !("__rules" in field)) {
      throw new SdkError({
        code: "INVALID_RULE",
        message: `${path} must be a schema field created by string(), number(), boolean(), list(), or record()`,
        path,
      });
    }
    const fieldRules = cloneFieldRules(field.__rules);
    validateFieldRules(fieldRules, `${path}.rules`);
    const manifestRules = fieldRules as unknown as RuleManifest;
    ports.push({
      name,
      type: normalizeType(fieldRules.type),
      required: Boolean(fieldRules.required),
      rules: manifestRules,
    });
    rules[name] = manifestRules;
  }

  return { ports, rules };
}

/** Rejects any rule outside the supported subset, with the offending rule path. */
export function validateFieldRules(rules: FieldRules, path: string, ancestors: readonly object[] = [], depth = 0): void {
  if (depth > 64) {
    throw new SdkError({
      code: "INVALID_RULE",
      message: `${path} exceeds the maximum schema rule nesting depth of 64`,
      path,
    });
  }
  const cycleAt = ancestors.indexOf(rules);
  if (cycleAt >= 0) {
    throw new SdkError({
      code: "INVALID_RULE",
      message: `${path} contains a cycle in schema rules`,
      path,
      hint: "Remove the circular reference between nested property or item rules.",
    });
  }
  const nextAncestors = [...ancestors, rules];

  for (const [key, value] of Object.entries(rules).sort(([a], [b]) => a.localeCompare(b))) {
    const rulePath = `${path}.${key}`;
    switch (key) {
      case "type":
        requireType(value, "string", rulePath);
        if (!SUPPORTED_RULE_TYPES.has(value as string)) {
          throw new SdkError({
            code: "UNSUPPORTED_RULE",
            message: `unsupported schema type "${String(value)}" at ${path}`,
            path: rulePath,
            hint: "Supported types are any, string, number, boolean, object, and array.",
          });
        }
        break;
      case "format":
      case "pattern":
        requireType(value, "string", rulePath);
        break;
      case "required":
      case "uniqueItems":
      case "nullable":
        requireType(value, "boolean", rulePath);
        break;
      case "minLength":
      case "maxLength":
      case "minimum":
      case "maximum":
      case "exclusiveMinimum":
      case "exclusiveMaximum":
      case "multipleOf":
      case "minItems":
      case "maxItems":
        requireType(value, "number", rulePath);
        break;
      case "enum":
        if (!Array.isArray(value)) {
          throw invalidRule(rulePath, "expected an array of JSON values");
        }
        for (const [index, entry] of value.entries()) {
          if (entry !== null && !["string", "number", "boolean"].includes(typeof entry)) {
            throw invalidRule(`${rulePath}[${index}]`, "expected a string, number, boolean, or null");
          }
          if (typeof entry === "number" && !Number.isFinite(entry)) {
            throw invalidRule(`${rulePath}[${index}]`, "numbers must be finite");
          }
        }
        break;
      case "properties":
        if (!isPlainObject(value)) throw invalidRule(rulePath, "expected an object of property rules");
        for (const [name, child] of Object.entries(value)) {
          if (!isPlainObject(child)) throw invalidRule(`${rulePath}.${name}`, "expected an object of rules");
          validateFieldRules(child as unknown as FieldRules, `${rulePath}.${name}`, nextAncestors, depth + 1);
        }
        break;
      case "items":
        if (!isPlainObject(value)) throw invalidRule(rulePath, "expected an object of rules");
        validateFieldRules(value as unknown as FieldRules, rulePath, nextAncestors, depth + 1);
        break;
      default:
        throw new SdkError({
          code: "UNSUPPORTED_RULE",
          message: `unsupported schema rule "${key}" at ${path}`,
          path: rulePath,
          hint: "Supported rules are basics, nested properties, enum, nullable, and array-item rules.",
        });
    }
  }
}

function requireType(value: unknown, expected: string, path: string): void {
  if (typeof value !== expected || (expected === "number" && !Number.isFinite(value as number))) {
    throw invalidRule(path, `expected ${expected}`);
  }
}

function invalidRule(path: string, detail: string): SdkError {
  return new SdkError({ code: "INVALID_RULE", message: `${path}: ${detail}`, path });
}

const SUPPORTED_RULE_TYPES = new Set(["any", "string", "number", "boolean", "object", "array"]);

function normalizeType(type: string): "any" | "string" | "number" | "boolean" | "object" | "array" {
  if (type === "string" || type === "number" || type === "boolean" || type === "object" || type === "array") {
    return type;
  }
  return "any";
}
