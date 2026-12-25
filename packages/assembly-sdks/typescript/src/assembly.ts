import type {
  BindingManifest,
  AssemblyManifest,
  AssemblyResultFieldManifest,
  ValueRefManifest,
  PortManifest,
} from "./manifest.js";
import { SdkError } from "./diagnostics.js";
import {
  cloneValueRef,
  createExecutionContext,
  referencedCapabilities,
  toValueRef,
  type Expressionify,
} from "./expression.js";
import {
  Composition,
  CompositionNode,
  CapabilityDefinition,
  type CapabilityComposition,
  type ParamValue,
  type SchemaMode,
} from "./capability.js";
import { cloneRuleManifest, schemaToManifest, type InferSchema, type SchemaObject } from "./schema.js";

// A value that produces one or more flat capability invocations. Edges between
// them are derived at compilation time from the data each node references;
// composition carries no ordering of its own.
export type Runnable<TParams extends object = object> =
  | Composition<TParams>
  | CompositionNode<object, TParams>
  | CapabilityDefinition<object, TParams>
  | CapabilityComposition
  | Runnable<TParams>[];

type RequiredResultKeys<T extends object> = {
  [K in keyof T]-?: {} extends Pick<T, K> ? never : K;
}[keyof T];

type OptionalResultKeys<T extends object> = Exclude<keyof T, RequiredResultKeys<T>>;

/**
 * Result mappings follow the declared result object: required fields must be
 * mapped, optional fields may be omitted, and every value must match its field.
 */
export type AssemblyResultBindings<T extends object> =
  keyof T extends never ? never : {
    [K in RequiredResultKeys<T>]: ParamValue<Exclude<T[K], undefined>>;
  } & {
    [K in OptionalResultKeys<T>]?: ParamValue<Exclude<T[K], undefined>>;
  };

type MissingResultSchema = {
  readonly __resultSchemaRequired:
    "Call .resultSchema<ResultType>() or .resultSchema({...}) before .result({...}).";
};

type ResultArgument<T extends object> =
  [T] extends [never] ? MissingResultSchema : AssemblyResultBindings<T>;

interface AssemblyState {
  nodes: CapabilityComposition[];
  paramPorts: PortManifest[];
  paramSchemaMode: SchemaMode;
  resultPorts: PortManifest[];
  resultFields: AssemblyResultFieldManifest[];
  resultSchemaMode: SchemaMode;
}

export class AssemblyDefinition<
  TParams extends object = object,
  TResult extends object = never,
  TParamMode extends SchemaMode = "none",
  TResultMode extends SchemaMode = "none"
> {
  private _nodes: CapabilityComposition[] = [];
  private _paramPorts: PortManifest[] = [];
  private _paramSchemaMode: SchemaMode = "none";
  private _resultPorts: PortManifest[] = [];
  private _resultFields: AssemblyResultFieldManifest[] = [];
  private _resultSchemaMode: SchemaMode = "none";
  // Compile-time-only brands keeping declaration modes in the public type.
  private readonly __paramSchemaMode!: TParamMode;
  private readonly __resultSchemaMode!: TResultMode;

  paramsSchema<T extends object>(
    this: AssemblyDefinition<object, TResult, "none", TResultMode>
  ): AssemblyDefinition<T, TResult, "typed", TResultMode>;
  paramsSchema<S extends SchemaObject>(
    this: AssemblyDefinition<object, TResult, "none", TResultMode>,
    schema: S
  ): AssemblyDefinition<InferSchema<S>, TResult, "runtime", TResultMode>;
  paramsSchema(this: any, schema?: SchemaObject): any {
    if (this._paramSchemaMode !== "none") {
      throw new SdkError({
        code: "SCHEMA_DECLARATION_CONFLICT",
        message: "Assembly params schema is already declared. Declare it once before .run(...).",
      });
    }
    const next = this.clone();
    next._paramPorts = schema ? schemaToManifest(schema).ports : [...this._paramPorts];
    next._paramSchemaMode = schema ? "runtime" : "typed";
    return next;
  }

  private clone<
    TNextParams extends object = TParams,
    TNextResult extends object = TResult,
    TNextParamMode extends SchemaMode = TParamMode,
    TNextResultMode extends SchemaMode = TResultMode
  >(patch: Partial<AssemblyState> = {}): AssemblyDefinition<
    TNextParams,
    TNextResult,
    TNextParamMode,
    TNextResultMode
  > {
    const next = new AssemblyDefinition<TNextParams, TNextResult, TNextParamMode, TNextResultMode>();
    next._nodes = patch.nodes ?? [...this._nodes];
    next._paramPorts = patch.paramPorts ?? [...this._paramPorts];
    next._paramSchemaMode = patch.paramSchemaMode ?? this._paramSchemaMode;
    next._resultPorts = patch.resultPorts ?? [...this._resultPorts];
    next._resultFields = patch.resultFields ?? [...this._resultFields];
    next._resultSchemaMode = patch.resultSchemaMode ?? this._resultSchemaMode;
    return next;
  }

  /**
   * Declares the Assembly's public result schema. The type-only form carries
   * no runtime rules and is for authoring ergonomics; the schema form records
   * the typed result ports that every `.result({...})` field must be declared
   * against.
   */
  resultSchema<T extends object = never>(
    this: AssemblyDefinition<TParams, never, TParamMode, "none">
  ): AssemblyDefinition<TParams, T, TParamMode, "typed">;
  resultSchema<S extends SchemaObject>(
    this: AssemblyDefinition<TParams, never, TParamMode, "none">,
    schema: S
  ): AssemblyDefinition<TParams, InferSchema<S>, TParamMode, "runtime">;
  resultSchema(this: any, schema?: SchemaObject): any {
    if (this._resultSchemaMode !== "none") {
      throw new SdkError({
        code: "SCHEMA_DECLARATION_CONFLICT",
        message: "Assembly result schema is already declared. Declare it once, then provide its mapping with .result({...}).",
      });
    }
    const next = this.clone();
    next._resultPorts = schema ? schemaToManifest(schema).ports : [...this._resultPorts];
    next._resultSchemaMode = schema ? "runtime" : "typed";
    return next;
  }

  /**
   * Declares the Assembly's public result contract: one structured source per
   * declared field. Field order is the author's contract and is preserved
   * verbatim. Each value is the same structured reference surface as
   * `.withParams()`: a capability `.result`/`.params` field, an assembly
   * `.params` field, or a literal.
   */
  result(fields: ResultArgument<TResult>): AssemblyDefinition<TParams, TResult, TParamMode, TResultMode> {
    const invalidAssembly = (message: string, path?: string) =>
      new SdkError({ code: "INVALID_ASSEMBLY", message, path });

    if (this._resultSchemaMode === "none") {
      throw invalidAssembly(
        "Cannot declare Assembly result mappings before a result schema. " +
        "Call .resultSchema<ResultType>() or .resultSchema({...}) first."
      );
    }
    if (this._resultFields.length > 0) {
      throw invalidAssembly(
        "Assembly result mappings are already defined. Combine all output fields into one .result({...}) call."
      );
    }
    if (fields === null || typeof fields !== "object" || Array.isArray(fields)) {
      throw invalidAssembly("Assembly .result(...) expects an object mapping result field names to references or literal values.");
    }

    const entries = Object.entries(fields as Record<string, unknown>);
    if (entries.length === 0) {
      throw invalidAssembly("Assembly .result(...) must map at least one result field.");
    }

    if (this._resultSchemaMode === "runtime") {
      const schemaNames = new Set(this._resultPorts.map((port) => port.name));
      const suppliedNames = new Set(entries.map(([name]) => name));
      for (const [name] of entries) {
        if (!schemaNames.has(name)) {
          const declared = this._resultPorts.map((port) => port.name);
          throw invalidAssembly(
            `Assembly result field "${name}" is not declared by .resultSchema(...). ` +
            `Declared fields: ${declared.length ? declared.join(", ") : "(none)"}.`,
            `assembly.result.fields.${name}`
          );
        }
      }
      for (const port of this._resultPorts) {
        if (port.required && !suppliedNames.has(port.name)) {
          throw invalidAssembly(
            `Assembly result schema marks "${port.name}" as required, but .result({...}) does not map it. ` +
            `Add "${port.name}" to the result mapping or make the schema field optional.`,
            `assembly.result.fields.${port.name}`
          );
        }
      }
    }

    // Build all mappings off to the side. If one reference is invalid, leave
    // the Assembly untouched so the author can correct and retry the call.
    const typeOnlyPorts = this._resultSchemaMode === "typed"
      ? entries.map(([name]) => ({ name, type: "any" as const, required: true, nullable: false }))
      : undefined;
    const mappedFields: AssemblyResultFieldManifest[] = [];

    for (const [name, value] of entries) {
      const fieldPath = `assembly.result.fields.${name}`;
      if (value === undefined) {
        throw invalidAssembly(
          `Assembly result field "${name}" is undefined. Provide a capability reference or a literal value.`,
          fieldPath
        );
      }
      let source: ValueRefManifest;
      try {
        source = toResultSource(name, value);
      } catch (error) {
        const detail = error instanceof Error ? error.message : String(error);
        throw new SdkError({
          code: "INVALID_ASSEMBLY",
          message: `Assembly result field "${name}" could not be mapped: ${detail}`,
          path: fieldPath,
          cause: error,
        });
      }
      mappedFields.push({ name, source });
    }

    return this.clone({
      resultPorts: typeOnlyPorts ?? this._resultPorts,
      resultFields: mappedFields,
    });
  }

  get params(): Expressionify<TParams> {
    return createExecutionContext<TParams>().params;
  }

  /**
   * Declares the assembly's first capability or composition using typed
   * assembly input. Access input fields through the supplied `data` proxy.
   *
   * @example
   * ```ts
   * Assembly().paramsSchema<{ orderId: string }>().withParams((data) =>
   *   loadOrder.withParams({ orderId: data.orderId })
   * );
   * ```
   */
  withParams(define: (data: Expressionify<TParams>) => Runnable): AssemblyDefinition<TParams, TResult, TParamMode, TResultMode> {
    return this.run(define(this.params));
  }

  /**
   * Adds a capability invocation, composition, or array of runnable entries.
   * Array entries are independent assembly roots unless their bindings refer
   * to one another; independent roots are eligible to execute concurrently.
   *
   * @example
   * ```ts
   * Assembly().run([
   *   writeAuditRecord.withParams({ event: "order.created" }),
   *   publishMetric.withParams({ name: "orders.created" }),
   * ]);
   * ```
   */
  run(node: Runnable): AssemblyDefinition<TParams, TResult, TParamMode, TResultMode> {
    return this.clone({ nodes: [...this._nodes, ...toNodeList(node)] });
  }

  toManifest(): AssemblyManifest {
    if (this._nodes.length === 0) {
      throw new SdkError({
        code: "INVALID_ASSEMBLY",
        message: "Assembly has no capability definitions. Add at least one capability with .run(...) or .withParams(...).",
        path: "assembly",
      });
    }
    if (this._resultSchemaMode !== "none" && this._resultFields.length === 0) {
      throw new SdkError({
        code: "INVALID_ASSEMBLY",
        message: "Assembly result schema was declared but no result mapping was provided. Add .result({...}) after .resultSchema(...).",
        path: "assembly.result",
      });
    }

    const capabilityDefs = new Map<string, CapabilityDefinition<object, object>>();
    collectCapabilityDefs(this._nodes, capabilityDefs);

    collectMissingRefs(this._nodes, capabilityDefs, this._resultFields);

    const capabilities: AssemblyManifest["capabilities"] = [];
    for (const [ref, def] of capabilityDefs) {
      capabilities.push(def.toManifest());
    }

    const bindings = collectBindings(this._nodes, capabilityDefs);

    const manifest: AssemblyManifest = {
      apiVersion: "xiron/v1",
      kind: "Assembly",
      capabilities,
      bindings,
    };

    if (this._paramPorts.length > 0) {
      manifest.params = this._paramPorts.map(clonePortManifest);
    }

    if (this._resultFields.length > 0) {
      this.validateResultFields(capabilityDefs);
      manifest.result = {
        schema: this._resultPorts.map(clonePortManifest),
        fields: this._resultFields.map((f) => ({
          name: f.name,
          source: cloneValueRef(f.source, `assembly.result.fields.${f.name}`),
        })),
      };
    }

    return manifest;
  }

  /**
   * Validates every declared result mapping against the result schema and the
   * referenced capability ports, mirroring the canonical compiler's checks:
   * the field name must be declared by the schema, a capability-scoped source
   * must name an existing capability with a matching declared port, and the
   * source must otherwise be structurally valid. Field names are the public
   * contract and are matched exactly.
   */
  private validateResultFields(capabilityDefs: Map<string, CapabilityDefinition<object, object>>): void {
    const invalidField = (path: string, message: string) =>
      new SdkError({ code: "INVALID_ASSEMBLY", message, path });

    // Recursively validates every leaf of a result source. An assembly result
    // may compose several capabilities at different depths; each leaf is
    // checked against its own capability's declared port.
    const validateSource = (source: ValueRefManifest, path: string, prefix: string): void => {
      if (source.kind === "array") {
        if (!source.items) {
          throw invalidField(path, `${prefix}: array source has no items`);
        }
        source.items.forEach((item, index) =>
          validateSource(item, `${path}.items[${index}]`, `${prefix} item ${index}`)
        );
        return;
      }
      if (source.kind === "object") {
        if (!source.fields) {
          throw invalidField(path, `${prefix}: object source has no fields`);
        }
        for (const [key, field] of Object.entries(source.fields)) {
          validateSource(field, `${path}.fields.${key}`, `${prefix} field "${key}"`);
        }
        return;
      }
      if (source.kind === "capabilityResult" || source.kind === "capabilityParams") {
        const capability = source.capability;
        if (!capability) {
          throw invalidField(path, `${prefix}: ${source.kind} reference has no capability identity`);
        }
        const def = capabilityDefs.get(capability);
        if (!def) {
          throw invalidField(path, `${prefix}: references unknown capability "${capability}"`);
        }
        if (!source.path || source.path.length === 0) {
          throw invalidField(
            path,
            `${prefix}: ${source.kind} reference to capability "${capability}" has an empty path; it must name one declared port`
          );
        }
        const ports = source.kind === "capabilityResult" ? def.toManifest().results : def.toManifest().params;
        const root = camelToSnake(source.path[0]!);
        // An empty port list means the capability uses a type-only/untyped
        // contract (for example a built-in whose result shape is owned by Xiron Engine).
        // There is no runtime port metadata to validate against; TypeScript's
        // declared result type remains the authoring-time check.
        if (ports.length > 0 && !ports.some((p) => camelToSnake(p.name) === root)) {
          throw invalidField(
            path,
            `${prefix}: capability "${capability}" declares no ${
              source.kind === "capabilityResult" ? "result" : "param"
            } port matching "${source.path[0]}" (snake_case: "${root}")`
          );
        }
        return;
      }
      if (source.kind === "assemblyParams" || source.kind === "literal") return;
      throw invalidField(path, `${prefix}: source kind "${source.kind}" is not supported for assembly result fields`);
    };

    const schemaNames = new Set(this._resultPorts.map((p) => p.name));
    for (const field of this._resultFields) {
      const prefix = `assembly result field "${field.name}"`;
      const path = `assembly.result.fields.${field.name}`;
      if (!schemaNames.has(field.name)) {
        throw invalidField(path, `${prefix}: the assembly result schema declares no field named "${field.name}"`);
      }
      validateSource(field.source, path, prefix);
    }
  }
}

function clonePortManifest(port: PortManifest): PortManifest {
  const clone: PortManifest = {
    name: port.name,
    type: port.type,
    required: port.required,
    nullable: port.nullable,
  };
  if (port.rules) clone.rules = cloneRuleManifest(port.rules);
  return clone;
}

// ---------------------------------------------------------------------------
// Factory
// ---------------------------------------------------------------------------

/**
 * Creates an empty Assembly builder.
 *
 * @example
 * ```ts
 * const assembly = Assembly()
 *   .paramsSchema<{ orderId: string }>()
 *   .withParams((data) => loadOrder.withParams({ orderId: data.orderId }));
 * ```
 */
export function Assembly(): AssemblyDefinition {
  return new AssemblyDefinition();
}

// ---------------------------------------------------------------------------
// Input normalization
// ---------------------------------------------------------------------------

function toNodeList(value: Runnable): CapabilityComposition[] {
  if (Array.isArray(value)) {
    const out: CapabilityComposition[] = [];
    for (const item of value) {
      out.push(...toNodeList(item));
    }
    return out;
  }
  if (value instanceof Composition) {
    return value._nodes.map(normalizeNode);
  }
  if (value instanceof CompositionNode) {
    return [normalizeNode(value._composition)];
  }
  if (value instanceof CapabilityDefinition) {
    return [normalizeNode({
      kind: "capability",
      capabilityRef: value.ref,
      capabilityDef: value as unknown as CapabilityDefinition<object, object>,
      bindings: {},
      incomingConditions: [],
      sources: [],
    })];
  }
  if (isCapabilityComposition(value)) {
    return [normalizeNode(value)];
  }
  throw new SdkError({
    code: "INVALID_COMPOSITION",
    message: "Invalid node provided to Assembly.run(...)",
    path: "assembly.nodes",
    hint: "Pass a capability, composition, connection, or composition node.",
  });
}

function normalizeNode(node: CapabilityComposition): CapabilityComposition {
  return {
    kind: "capability",
    capabilityRef: node.capabilityRef,
    capabilityDef: node.capabilityDef,
    bindings: Object.fromEntries(
      Object.entries(node.bindings ?? {}).map(([name, source]) => [name, cloneValueRef(source, `binding "${name}"`)])
    ),
    incomingConditions: (node.incomingConditions ?? []).map((c) => ({ ...c })),
    sources: [...(node.sources ?? [])],
    anchor: node.anchor,
  };
}

function isCapabilityComposition(value: unknown): value is CapabilityComposition {
  return Boolean(
    value && typeof value === "object" &&
    "kind" in value && (value as { kind?: unknown }).kind === "capability" &&
    "capabilityRef" in value
  );
}

// ---------------------------------------------------------------------------
// Flat traversal — collect CapabilityDefinition instances
// ---------------------------------------------------------------------------

function collectCapabilityDefs(
  nodes: CapabilityComposition[],
  out: Map<string, CapabilityDefinition<object, object>>
): void {
  for (const node of nodes) {
    if (node.capabilityDef && !out.has(node.capabilityRef)) {
      out.set(node.capabilityRef, node.capabilityDef);
    }
  }
}

function collectMissingRefs(
  nodes: CapabilityComposition[],
  capabilityDefs: Map<string, CapabilityDefinition<object, object>>,
  resultFields: AssemblyResultFieldManifest[] = []
): void {
  const referenced = new Set<string>();
  for (const node of nodes) {
    for (const source of node.sources) {
      if (source) referenced.add(source);
    }
    if (node.anchor) referenced.add(node.anchor);
    referenced.add(node.capabilityRef);
  }
  for (const field of resultFields) {
    for (const ref of referencedCapabilities(field.source)) referenced.add(ref);
  }
  for (const ref of referenced) {
    if (!capabilityDefs.has(ref)) {
      throw new SdkError({
        code: "INVALID_ASSEMBLY",
        message: `Capability "${ref}" is referenced in the assembly definition but not defined. ` +
          `Ensure the capability was created with Capability("${ref}") and used via .withParams(), .connect(), .bind(), or .result().`,
        path: "assembly.capabilities",
      });
    }
  }
}

// ---------------------------------------------------------------------------
// Binding generation from data references
//
// Each node's incoming edge is derived from its `sources`: the distinct
// capability refs its bindings and conditions reference. A single source
// produces one incoming binding; zero sources fall back to the positional
// anchor from `.bind()` when present (otherwise the node is an entry point and
// runs from the assembly's execution params, in parallel with other entries);
// more than one source is execution fan-in: each source emits one binding
    // with its own mappings. The target implicitly becomes an "all-required join":
    // all sources must provide their data before the target can execute. An
    // explicit join declaration is only added when the implicit form is ambiguous
    // (e.g. when some sources are optional or when a join capability is needed).
// ---------------------------------------------------------------------------

function collectBindings(
  nodes: CapabilityComposition[],
  capabilities: Map<string, CapabilityDefinition<object, object>>
): BindingManifest[] {
  const bindings: BindingManifest[] = [];
  const seen = new Set<string>();

  for (const node of nodes) {
    const uniqueSources = Array.from(new Set(node.sources.filter(Boolean)));
    const sourceRefs = uniqueSources.length > 0 ? uniqueSources : node.anchor ? [node.anchor] : [];
    if (sourceRefs.length === 0) continue;

    for (const from of sourceRefs) {
      const key = `${from}->${node.capabilityRef}`;
      if (seen.has(key)) continue;
      seen.add(key);

      const mappings = bindingMappings(from, node, capabilities);
      const validations = node.incomingConditions.map((c) => ({
        expression: c.expression,
        message: c.message ?? "",
      }));
      bindings.push({ from, to: node.capabilityRef, mappings, validations });
    }
  }

  return bindings;
}

function bindingMappings(
  fromRef: string,
  target: CapabilityTarget,
  capabilities: Map<string, CapabilityDefinition<object, object>>
): BindingManifest["mappings"] {
  const explicit = Object.entries(target.bindings).flatMap(([name, source]) => {
    const refs = referencedCapabilities(source);
    if (refs.length > 1) {
      throw new SdkError({
        code: "INVALID_MAPPING",
        message: `binding "${name}" combines references from capabilities ${refs
          .map((ref) => `"${ref}"`)
          .join(", ")}; a binding mapping may reference at most one capability`,
        path: `binding "${name}"`,
        hint: "Split the value into separate mappings or compose the values in an assembly result.",
      });
    }
    // A nested capability reference decides which source binding owns the
    // mapping. Mappings that only use assembly params or literals are relative
    // and belong to every source of a fan-in.
    if (refs.length === 1 && refs[0] !== fromRef) return [];
    const mapped = qualifySource(source, refs.length === 1 ? refs[0]! : fromRef, name, target.capabilityRef);
    return [{ target: name, source: cloneValueRef(mapped, `binding "${name}"`) }];
  });
  if (explicit.length > 0) return explicit;

  const from = capabilities.get(fromRef)?.toManifest();
  const to = capabilities.get(target.capabilityRef)?.toManifest();
  if (!from || !to) return [];

  const results = new Map(from.results.map((port) => [port.name, port]));
  return to.params.flatMap((param) => {
    const result = results.get(param.name);
    if (!result || !compatiblePortTypes(result.type, param.type)) return [];
    return [
      {
        target: param.name,
        source: { kind: "capabilityResult", capability: fromRef, path: [param.name] },
      },
    ];
  });
}

/**
 * qualifySource gives a capability-scoped reference its source capability
 * identity. References that originate from a named capability (`.result`,
 * `.params`) already carry it; references from a generic source context do not,
 * and are resolved against the binding's `from` capability — exactly how the
 * canonical compiler qualifies `source.*` references.
 */
function qualifySource(
  source: ValueRefManifest,
  fromRef: string,
  target: string,
  toRef: string
): ValueRefManifest {
  if (source.kind === "capabilityResult" || source.kind === "capabilityParams") {
    if (source.capability) return source;
    if (!fromRef) {
      throw new SdkError({
        code: "INVALID_MAPPING",
        message: `Capability "${toRef}" maps target "${target}" from "source.*" but no source capability is known for the binding`,
        path: `binding "${target}"`,
      });
    }
    return { ...source, capability: fromRef };
  }
  if (source.kind === "array") {
    return {
      ...source,
      items: (source.items ?? []).map((item, index) =>
        qualifySource(item, fromRef, `${target}[${index}]`, toRef)
      ),
    };
  }
  if (source.kind === "object") {
    const entries = Object.keys(source.fields ?? {}).sort().map((key) => [
      key,
      qualifySource(source.fields![key]!, fromRef, `${target}.${key}`, toRef),
    ] as const);
    return { ...source, fields: Object.fromEntries(entries) };
  }
  return source;
}

function compatiblePortTypes(from: string, to: string): boolean {
  return from === to || from === "any" || to === "any";
}

interface CapabilityTarget {
  capabilityRef: string;
  bindings: Record<string, ValueRefManifest>;
  incomingConditions: Array<{ expression: string; message?: string }>;
}

/**
 * toResultSource converts a declared result-field value into its structured
 * source. A capability-scoped reference must be written as a named
 * capability `.result`/`.params` reference — unlike bindings there is no
 * source capability to qualify an unqualified `source.*` reference against.
 */
function toResultSource(name: string, value: unknown): ValueRefManifest {
  const path = `assembly.result.fields.${name}`;
  const source = toValueRef(value, path);
  if (hasUnqualifiedCapabilityRef(source)) {
    throw new SdkError({
      code: "INVALID_MAPPING",
      message: `assembly result field "${name}" references source.* but no capability is known; ` +
        `reference a capability's .result or .params directly`,
      path,
    });
  }
  return cloneValueRef(source, path);
}

/** Reports whether any leaf of a result source lacks a capability identity. */
function hasUnqualifiedCapabilityRef(source: ValueRefManifest): boolean {
  if (
    (source.kind === "capabilityResult" || source.kind === "capabilityParams") &&
    !source.capability
  ) {
    return true;
  }
  if (source.kind === "array") return (source.items ?? []).some(hasUnqualifiedCapabilityRef);
  if (source.kind === "object") return Object.values(source.fields ?? {}).some(hasUnqualifiedCapabilityRef);
  return false;
}

/**
 * camelToSnake ports the canonical snake_case convention (shared/types/core
 * `CamelToSnake`) so the SDK validates result-field sources against the exact
 * matching the canonical compiler applies: port names may be authored in any
 * casing and both sides resolve on the snake_cased form.
 */
function camelToSnake(value: string): string {
  const runes = Array.from(value);
  const out: string[] = [];
  for (let i = 0; i < runes.length; i++) {
    const r = runes[i]!;
    if (r === "_" || isDigit(r)) {
      out.push(r);
      continue;
    }
    if (isUpper(r)) {
      if (i > 0) {
        const prev = runes[i - 1]!;
        const boundary = isLowerOrDigit(prev) ||
          (isUpper(prev) && i + 1 < runes.length && isLower(runes[i + 1]!));
        if (boundary) out.push("_");
      }
      out.push(r.toLowerCase());
      continue;
    }
    out.push(r);
  }
  return out.join("");
}

function isLower(r: string): boolean {
  return r !== r.toUpperCase() && r === r.toLowerCase();
}

function isUpper(r: string): boolean {
  return r === r.toUpperCase() && r !== r.toLowerCase();
}

function isDigit(r: string): boolean {
  return r >= "0" && r <= "9";
}

function isLowerOrDigit(r: string): boolean {
  return isLower(r) || isDigit(r);
}