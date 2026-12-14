import type {
  PortManifest,
  CapabilityManifest,
  CapabilityRuntimeManifest,
  ValueRefManifest,
} from "./manifest.js";
import { SdkError } from "./diagnostics.js";
import {
  cloneValueRef,
  createExpressionProxy,
  createSourceContext,
  expressionRef,
  referencedCapabilities,
  toValueRef,
  type BindValue,
  type Expression,
  type Expressionify,
  type SourceContext,
} from "./expression.js";
import { cloneRuleManifest, schemaToManifest, type InferSchema, type RuleManifest, type SchemaObject } from "./schema.js";

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

/**
 * RuntimeConfig declares how N.O.R.E. executes a capability through its
 * Capability Runtime. It instructs the runtime engine; it is never the
 * capability's input data and is never passed to the runtime as params.
 *
 * It is scoped to the runtime declaration of a single capability. Two
 * capabilities may use the same runtime with different runtimeConfigs and
 * execute with them at the same time: the runtime artifact is still resolved
 * and installed once, while each invocation keeps its own configuration.
 *
 * Every field is optional. Anything left unset is supplied by N.O.R.E.'s own
 * defaults, so a runtimeConfig never has to be declared at all.
 */
export interface RuntimeConfig {
  /** How a single invocation is driven. Defaults to `wait`. */
  execution?: RuntimeExecution;
  /** Whether and how a failed invocation is retried. Defaults to no retry. */
  retry?: RuntimeRetry;
}

export interface RuntimeExecution {
  /**
   * `wait` blocks until the runtime returns a result; `detach` hands the
   * capability and everything downstream of it to a separately tracked child
   * execution that may outlive the caller, and the parent continues without
   * waiting. Detach keeps the capability's bindings, contracts, and failure
   * semantics; it moves where the work runs, not what it means.
   */
  mode?: "wait" | "detach";
  /**
   * Bounds a single invocation, e.g. `"5s"` or `"30m"`. It bounds the whole
   * invocation, including every retry attempt and the backoff between them.
   * Omitted means no capability-level deadline was declared and the selected
   * runtime backend applies its own invocation bound.
   */
  timeout?: string;
}

export interface RuntimeRetry {
  /** Backoff strategy between attempts. Defaults to `none`. */
  policy?: "none" | "fixed" | "exponential";
  /**
   * Total number of invocations to attempt, not additional retries. `1` means
   * the capability is invoked exactly once and never retried.
   */
  maxAttempts?: number;
  /** Delay before the first retry. Only meaningful for `fixed`/`exponential`. */
  initialBackoff?: string;
  /** Caps the growing delay. Only meaningful for `exponential`. */
  maxBackoff?: string;
}

/**
 * RuntimeDeclaration is the runtime a capability is executed through, plus the
 * configuration N.O.R.E. uses to drive it.
 */
export interface RuntimeDeclaration {
  name: string;
  version?: string;
  registry?: string;
  runtimeConfig?: RuntimeConfig;
}

/**
 * The core namespace holds the capability runtimes N.O.R.E. provides
 * in-process. They are never resolved and never installed, so they have no
 * version and no registry: a declaration that names one carries the name
 * alone.
 */
const CORE_RUNTIME_NAMESPACE = "neuron:core:";

/**
 * The bare names of the built-in capability runtimes. They are the legacy
 * form of the core namespace and the runtime still accepts them.
 */
const CORE_RUNTIME_NAMES = new Set(["set", "http", "command", "filesystem"]);

/**
 * Reports whether a runtime name refers to a built-in capability runtime.
 *
 * A built-in runs inside the runtime process. It is not a package, so it is
 * never resolved against a registry and it has no version to resolve.
 */
function isCoreRuntime(name: string): boolean {
  return name.startsWith(CORE_RUNTIME_NAMESPACE) || CORE_RUNTIME_NAMES.has(name);
}

export type Condition = {
  when: Expression<boolean>;
  message?: string;
};

/**
 * A mapping value is a recursive literal-or-reference container, never a
 * predicate. {@link BindValue} lets each leaf be a literal or a plain data
 * reference; {@link Expressionify} additionally accepts a whole source value
 * (for example an entire array or object field read from a capability result)
 * as a single reference.
 */
export type ParamValue<T> = BindValue<T> | Expressionify<Exclude<T, undefined>>;

type RequiredKeys<T extends object> = {
  [K in keyof T]-?: {} extends Pick<T, K> ? never : K;
}[keyof T];

type OptionalKeys<T extends object> = Exclude<keyof T, RequiredKeys<T>>;

export type ParamBindings<T extends object> = {
  [K in RequiredKeys<T>]: ParamValue<Exclude<T[K], undefined>>;
} & {
  [K in OptionalKeys<T>]?: ParamValue<Exclude<T[K], undefined>>;
};

export interface Connection<TSource extends object = object, TTarget extends object = object> {
  readonly __kind: "connection";
  readonly __capabilityRef?: string;
  readonly __bindings: Array<{ target: string; source: ValueRefManifest }>;
  readonly __conditions: Array<{ expression: string; message: string }>;
  when(condition: Expression<boolean>, message: string): Connection<TSource, TTarget>;
}

export interface CapabilityReference<TParams extends object, TResult extends object> {
  readonly ref: string;
  readonly result: Expressionify<TResult>;
  withParams(bindings: ParamBindings<TParams>): CompositionNode<TParams, TResult>;
  withParams<TSource extends object>(connection: Connection<TSource, TParams>): CompositionNode<TParams, TResult>;
  connect<TSource extends object>(
    define: (source: SourceContext<TSource>) => ParamBindings<TParams>
  ): Connection<TSource, TParams>;
}

// ---------------------------------------------------------------------------
// Internal composition types
// ---------------------------------------------------------------------------

export interface CapabilityComposition {
  kind: "capability";
  capabilityRef: string;
  capabilityDef?: CapabilityDefinition<object, object>;
  bindings: Record<string, ValueRefManifest>;
  incomingConditions: Array<{ expression: string; message?: string }>;
  /**
   * Capability refs this node's bindings/conditions reference. Each distinct
   * entry becomes an incoming binding's `from` (the reference supplies the
   * source identity the runtime evaluates `source.result` through). Multiple
   * entries are execution fan-in and lower to separate incoming bindings.
   * Each individual target mapping may still reference only one source.
   */
  sources: string[];
  /**
   * Positional fallback: when a node references no capability directly, the
   * `.bind()` receiver it was chained after provides its source identity so
   * chains written without result references still produce an ordering.
   */
  anchor?: string;
}

// ---------------------------------------------------------------------------
// Capability state
// ---------------------------------------------------------------------------

type CapabilityState = {
  runtime: CapabilityRuntimeManifest;
  paramPorts: PortManifest[];
  resultPorts: PortManifest[];
  paramRules: Record<string, RuleManifest>;
  paramSchemaMode: SchemaMode;
  resultSchemaMode: SchemaMode;
};

// ---------------------------------------------------------------------------
// CompositionNode — a single capability invocation with bindings
// ---------------------------------------------------------------------------

export class CompositionNode<TParams extends object = object, TResult extends object = object> {
  readonly __paramsMarker?: TParams;
  readonly __resultMarker?: TResult;
  readonly _composition: CapabilityComposition;

  constructor(capabilityRef: string, compositionOverride?: Partial<CapabilityComposition>) {
    this._composition = {
      kind: "capability",
      capabilityRef,
      capabilityDef: compositionOverride?.capabilityDef,
      bindings: compositionOverride?.bindings ?? {},
      incomingConditions: compositionOverride?.incomingConditions ?? [],
      sources: compositionOverride?.sources ?? [],
      anchor: compositionOverride?.anchor,
    };
  }

  get capabilityRef(): string {
    return this._composition.capabilityRef;
  }

  get bindings(): Record<string, ValueRefManifest> {
    return this._composition.bindings;
  }

  get result(): Expressionify<TResult> {
    return createExpressionProxy<TResult>("source.result", this._composition.capabilityRef, [
      "source",
      "result",
    ]);
  }

  /**
   * Adds one or more downstream targets to this capability invocation.
   *
   * Pass an array to declare sibling branches: every entry is attached to this
   * same source, rather than being chained after the preceding array entry.
   * References in each target's `.withParams()` still determine its actual
   * dependency. A supplied condition is applied to every array entry.
   *
   * @example Fan out two independent branches from the same result:
   * ```ts
   * validateOrder.bind([
   *   calculateTotals.withParams({ order: validateOrder.result.order }),
   *   enrichCustomer.withParams({ customerId: validateOrder.result.customerId }),
   * ]);
   * ```
   */
  bind<const TTargets extends readonly BindTarget<TResult, any, any>[]>(
    targets: TTargets,
    condition?: Condition
  ): Composition<BindTargetResult<LastTupleElement<TTargets>>>;
  /**
   * Adds one downstream target. A target with no explicit source reference
   * uses this capability as its positional predecessor.
   *
   * @example `validateOrder.bind(calculateTotals.withParams({ order: validateOrder.result.order }))`
   */
  bind<TNextParams extends object, TNextResult extends object>(
    target: BindTarget<TResult, TNextParams, TNextResult>,
    condition?: Condition
  ): Composition<TNextResult>;
  bind(
    target: BindTarget<TResult, any, any> | readonly BindTarget<TResult, any, any>[],
    condition?: Condition
  ): Composition<any> {
    const targets = toNodes(target, condition).map((node) =>
      node.sources.length === 0 && !node.anchor
        ? { ...node, anchor: this._composition.capabilityRef }
        : node
    );
    return new Composition([this._composition, ...targets]);
  }
}

// ---------------------------------------------------------------------------
// Composition — a flat set of capability invocations
//
// Composition carries no ordering of its own. Bindings are derived from the
// data each node references: nodes referencing the same source run in
// parallel, chains are implied by reference order, and the `.bind()` receiver
// supplies a positional anchor only when a target references no capability
// directly.
// ---------------------------------------------------------------------------

export class Composition<TResult extends object = object> {
  readonly __resultMarker?: TResult;
  readonly _nodes: CapabilityComposition[];

  constructor(nodes: CapabilityComposition[]) {
    this._nodes = nodes;
  }

  get nodes(): CapabilityComposition[] {
    return this._nodes;
  }

  get result(): Expressionify<TResult> {
    const last = this._nodes[this._nodes.length - 1];
    return createExpressionProxy<TResult>("source.result", last?.capabilityRef, ["source", "result"]);
  }

  /**
   * Appends one or more targets to this composition.
   *
   * When `targets` is an array, every entry is a sibling of the other entries
   * and resolves its fallback dependency against the composition's final node.
   * Explicit result references always take precedence. A supplied condition is
   * applied to each array entry.
   *
   * @example Add two parallel branches after `parseOrder`:
   * ```ts
   * orderFlow.bind([
   *   calculateTotals.withParams({ order: parseOrder.result.order }),
   *   authorizePayment.withParams({ order: parseOrder.result.order }),
   * ]);
   * ```
   */
  bind<const TTargets extends readonly BindTarget<TResult, any, any>[]>(
    targets: TTargets,
    condition?: Condition
  ): Composition<BindTargetResult<LastTupleElement<TTargets>>>;
  /**
   * Appends one target. With no explicit source reference, the final node in
   * this composition is used as the positional predecessor.
   */
  bind<TNextParams extends object, TNextResult extends object>(
    target: BindTarget<TResult, TNextParams, TNextResult>,
    condition?: Condition
  ): Composition<TNextResult>;
  bind(
    target: BindTarget<TResult, any, any> | readonly BindTarget<TResult, any, any>[],
    condition?: Condition
  ): Composition<any> {
    const last = this._nodes[this._nodes.length - 1];
    const anchor = last?.capabilityRef;
    const targets = toNodes(target, condition).map((node) =>
      node.sources.length === 0 && !node.anchor && anchor
        ? { ...node, anchor }
        : node
    );
    return new Composition([...this._nodes, ...targets]);
  }
}

// ---------------------------------------------------------------------------
// CapabilityDefinition — immutable capability blueprint
// ---------------------------------------------------------------------------

/** Tracks which schema form declared a contract so conflicting forms cannot be combined. */
export type SchemaMode = "none" | "typed" | "runtime";

export class CapabilityDefinition<
  TParams extends object = object,
  TResult extends object = object,
  TParamMode extends SchemaMode = "none",
  TResultMode extends SchemaMode = "none"
> implements CapabilityReference<TParams, TResult> {
  readonly ref: string;
  private readonly _state: CapabilityState;
  // Compile-time-only brands. They carry schema declaration modes through the
  // type system so conflicting schema forms are rejected before any build.
  private readonly __paramSchemaMode!: TParamMode;
  private readonly __resultSchemaMode!: TResultMode;

  constructor(ref: string, state?: Partial<CapabilityState>) {
    this.ref = ref;
    this._state = {
      runtime: state?.runtime ?? { name: "neuron:core:set" },
      paramPorts: state?.paramPorts ?? [],
      resultPorts: state?.resultPorts ?? [],
      paramRules: state?.paramRules ?? {},
      paramSchemaMode: state?.paramSchemaMode ?? "none",
      resultSchemaMode: state?.resultSchemaMode ?? "none",
    };
  }

  /**
   * Declares the Capability Runtime this capability is executed through, and
   * optionally how N.O.R.E. should drive it.
   *
   * `runtimeConfig` is an instruction to the runtime engine, not input to the
   * capability. It is never sent to the runtime as params, and it is scoped to
   * this capability even when several capabilities share the same runtime.
   *
   * A capability with no `.runtime()` call defaults to the in-process
   * `neuron:core:set` runtime.
   */
  runtime(declaration: RuntimeDeclaration): this {
    return this.clone({ runtime: resolveRuntimeDeclaration(declaration) }) as this;
  }

  /**
   * Declares the input contract for this capability.
   *
   * Use the type-only form for compile-time checking, or pass a schema to emit
   * runtime ports and validation metadata into the assembly manifest.
   *
   * @example `Capability("users.get").paramsSchema({ userId: string() })`
   */
  paramsSchema<T extends object>(
    this: CapabilityDefinition<object, object, "none", TResultMode>
  ): CapabilityDefinition<T, TResult, "typed", TResultMode>;
  paramsSchema<S extends SchemaObject>(
    this: CapabilityDefinition<object, object, "none", TResultMode>,
    schema: S
  ): CapabilityDefinition<InferSchema<S>, TResult, "runtime", TResultMode>;
  paramsSchema(this: any, schema?: SchemaObject): any {
    if (this._state.paramSchemaMode !== "none") {
      throw new SdkError({
        code: "SCHEMA_DECLARATION_CONFLICT",
        message: "Capability params schema is already declared. Declare it once before .withParams(...).",
      });
    }
    const next = this.clone();
    next._state.paramSchemaMode = schema ? "runtime" : "typed";
    if (!schema) return next;
    const { ports, rules } = schemaToManifest(schema);
    next._state.paramPorts = ports;
    next._state.paramRules = rules;
    return next;
  }

  /**
   * Declares the result contract produced by this capability.
   *
   * Result fields are available through `.result` references and are checked
   * against downstream parameter bindings when the manifest is built.
   *
   * @example `Capability("users.get").resultSchema({ email: string() })`
   */
  resultSchema<T extends object>(
    this: CapabilityDefinition<TParams, object, TParamMode, "none">
  ): CapabilityDefinition<TParams, T, TParamMode, "typed">;
  resultSchema<S extends SchemaObject>(
    this: CapabilityDefinition<TParams, object, TParamMode, "none">,
    schema: S
  ): CapabilityDefinition<TParams, InferSchema<S>, TParamMode, "runtime">;
  resultSchema(this: any, schema?: SchemaObject): any {
    if (this._state.resultSchemaMode !== "none") {
      throw new SdkError({
        code: "SCHEMA_DECLARATION_CONFLICT",
        message: "Capability result schema is already declared. Declare it once before .withParams(...).",
      });
    }
    const next = this.clone();
    next._state.resultSchemaMode = schema ? "runtime" : "typed";
    if (!schema) return next;
    next._state.resultPorts = schemaToManifest(schema).ports;
    return next;
  }

  get result(): Expressionify<TResult> {
    return createExpressionProxy<TResult>("source.result", this.ref, ["source", "result"]);
  }

  get params(): Expressionify<TParams> {
    return createExpressionProxy<TParams>("source.params", this.ref, ["source", "params"]);
  }

  /**
   * Creates an invocation of this capability and maps its params from literals
   * or upstream result references.
   *
   * @example `sendEmail.withParams({ to: validateOrder.result.customerEmail })`
   */
  withParams(bindings: ParamBindings<TParams>): CompositionNode<TParams, TResult>;
  withParams<TSource extends object>(connection: Connection<TSource, TParams>): CompositionNode<TParams, TResult>;
  withParams(bindingsOrConnection: ParamBindings<TParams> | Connection<object, TParams>): CompositionNode<TParams, TResult> {
    if (isConnection(bindingsOrConnection)) {
      const bindings = bindingsFromConnection(bindingsOrConnection);
      return new CompositionNode<TParams, TResult>(this.ref, {
        capabilityDef: this as unknown as CapabilityDefinition<object, object>,
        bindings,
        incomingConditions: bindingsOrConnection.__conditions.map((c) => ({
          expression: c.expression,
          message: c.message,
        })),
        sources: sourcesFromBindings(bindings),
      });
    }
    const { bindings, sources } = bindingsFromObject(bindingsOrConnection, this.ref);
    return new CompositionNode<TParams, TResult>(this.ref, {
      capabilityDef: this as unknown as CapabilityDefinition<object, object>,
      bindings,
      sources,
    });
  }

  /**
   * Creates a reusable, explicitly typed mapping from a source result into
   * this capability's params.
   *
   * @example
   * ```ts
   * const mapping = charge.connect<PaymentResult>((source) => ({
   *   amountCents: source.result.totalCents,
   * }));
   * ```
   */
  connect<TSource extends object>(
    define: (source: SourceContext<TSource>) => ParamBindings<TParams>
  ): Connection<TSource, TParams> {
    return makeConnection(this.ref, define(createSourceContext<TSource>()));
  }

  /**
   * Starts a composition from this capability and attaches one or more targets.
   *
   * An array declares sibling branches that all follow this capability; array
   * order does not create dependencies between those branches. Use result
   * references in `.withParams()` to declare dependencies explicitly. A
   * condition passed as the second argument is applied to each array entry.
   *
   * @example Fan out work after validating an order:
   * ```ts
   * validateOrder.bind([
   *   calculateTotals.withParams({ order: validateOrder.result.order }),
   *   authorizePayment.withParams({ order: validateOrder.result.order }),
   * ]);
   * ```
   */
  bind<const TTargets extends readonly BindTarget<TResult, any, any>[]>(
    targets: TTargets,
    condition?: Condition
  ): Composition<BindTargetResult<LastTupleElement<TTargets>>>;
  /**
   * Starts a composition with one downstream target. If the target contains no
   * capability reference, this capability supplies its positional dependency.
   */
  bind<TNextParams extends object, TNextResult extends object>(
    target: BindTarget<TResult, TNextParams, TNextResult>,
    condition?: Condition
  ): Composition<TNextResult>;
  bind(
    target: BindTarget<TResult, any, any> | readonly BindTarget<TResult, any, any>[],
    condition?: Condition
  ): Composition<any> {
    const sourceComp: CapabilityComposition = {
      kind: "capability",
      capabilityRef: this.ref,
      capabilityDef: this as unknown as CapabilityDefinition<object, object>,
      bindings: {},
      incomingConditions: [],
      sources: [],
    };
    const targets = toNodes(target, condition).map((node) =>
      node.sources.length === 0 && !node.anchor ? { ...node, anchor: this.ref } : node
    );
    return new Composition([sourceComp, ...targets]);
  }

  toManifest(): CapabilityManifest {
    return {
      name: this.ref,
      capabilityRuntime: this.manifestRuntime(),
      params: this._state.paramPorts.map(clonePortManifest),
      results: this._state.resultPorts.map(clonePortManifest),
    };
  }

  /**
   * Projects the resolved runtime declaration onto the manifest shape,
   * omitting `runtimeConfig` entirely when none was declared. An author who
   * declares no runtimeConfig produces no key at all, so N.O.R.E. supplies
   * every default rather than the SDK manufacturing an empty one.
   */
  private manifestRuntime(): CapabilityRuntimeManifest {
    return resolveRuntimeDeclaration(this._state.runtime);
  }

  private clone<
    TNextParams extends object = TParams,
    TNextResult extends object = TResult,
    TNextParamMode extends SchemaMode = TParamMode,
    TNextResultMode extends SchemaMode = TResultMode
  >(patch: Partial<CapabilityState> = {}): CapabilityDefinition<
    TNextParams,
    TNextResult,
    TNextParamMode,
    TNextResultMode
  > {
    return new CapabilityDefinition<TNextParams, TNextResult, TNextParamMode, TNextResultMode>(this.ref, {
      ...this._state,
      runtime: this.manifestRuntime(),
      paramPorts: [...this._state.paramPorts],
      resultPorts: [...this._state.resultPorts],
      paramRules: { ...this._state.paramRules },
      ...patch,
    });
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

/**
 * Deep-copies a declared runtimeConfig. A capability definition owns its own
 * copy, so a runtimeConfig object an author reuses between capabilities can
 * never be mutated through one of them, and the object handed out with the
 * manifest cannot be mutated back into the definition. Groups are copied by
 * value; none of them nest further.
 */
function cloneRuntimeConfig(config: RuntimeConfig): RuntimeConfig {
  const clone: RuntimeConfig = {};
  if (config.execution) clone.execution = { ...config.execution };
  if (config.retry) clone.retry = { ...config.retry };
  return clone;
}

/**
 * Projects an authored runtime declaration onto the manifest shape, applying
 * the version/registry defaults and snapshotting any declared runtimeConfig.
 *
 * `runtimeConfig` is omitted entirely when the author declared none, so the
 * manifest carries no empty group for N.O.R.E. to interpret.
 */
function resolveRuntimeDeclaration(declaration: RuntimeDeclaration): CapabilityRuntimeManifest {
  const runtime: CapabilityRuntimeManifest = {
    name: declaration.name,
  };
  // A built-in capability runtime runs in-process. It is never resolved and
  // never installed, so it carries no version and no registry: writing them
  // would state that a package that does not exist has a version.
  if (!isCoreRuntime(declaration.name)) {
    runtime.version = declaration.version ?? "latest";
    runtime.registry = declaration.registry ?? "local";
  }
  if (declaration.runtimeConfig !== undefined) {
    runtime.runtimeConfig = cloneRuntimeConfig(declaration.runtimeConfig);
  }
  return runtime;
}

// ---------------------------------------------------------------------------
// Factory
// ---------------------------------------------------------------------------

/**
 * Defines a named capability. The name is its stable logical identity inside
 * an assembly; the selected runtime implementation is declared separately
 * with `.runtime(...)`.
 *
 * @example
 * ```ts
 * const lookupUser = Capability("users.lookup")
 *   .paramsSchema({ userId: string() })
 *   .resultSchema({ email: string() });
 * ```
 */
export function Capability<TParams extends object = object, TResult extends object = object>(
  name: string
): CapabilityDefinition<TParams, TResult> {
  return new CapabilityDefinition<TParams, TResult>(name, {
    runtime: { name: "neuron:core:set" },
  });
}

// ---------------------------------------------------------------------------
// Connection
// ---------------------------------------------------------------------------

export function makeConnection<TSource extends object, TTarget extends object>(
  capabilityRef: string | undefined,
  bindings: ParamBindings<TTarget>,
  conditions: Array<{ expression: string; message: string }> = []
): Connection<TSource, TTarget> {
  const entries = Object.entries(bindings).flatMap(([target, value]) =>
    value === undefined ? [] : [{ target, source: toValueRef(value, `connection binding "${target}"`) }]
  );
  return {
    __kind: "connection",
    __capabilityRef: capabilityRef,
    __bindings: entries,
    __conditions: conditions,
    when(condition: Expression<boolean>, message: string) {
      return makeConnection<TSource, TTarget>(capabilityRef, bindings, [
        ...conditions,
        { expression: String(condition), message },
      ]);
    },
  };
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

type BindTarget<TSource extends object, TParams extends object, TResult extends object> =
  | CapabilityDefinition<TParams, TResult>
  | CapabilityReference<TParams, TResult>
  | CompositionNode<TParams, TResult>
  | Composition<TResult>
  | Connection<TSource, TParams>;

// Array binding is a tuple when authored inline. Preserve the result contract
// of its final entry because Composition.result represents the final node.
type LastTupleElement<T extends readonly unknown[]> =
  T extends readonly [...unknown[], infer TLast] ? TLast : T[number];

type BindTargetResult<TTarget> =
  TTarget extends CompositionNode<any, infer TResult> ? TResult
    : TTarget extends Composition<infer TResult> ? TResult
      : TTarget extends CapabilityReference<any, infer TResult> ? TResult
        : object;

function toNodes(
  value: BindTarget<any, any, any> | readonly BindTarget<any, any, any>[],
  condition?: Condition
): CapabilityComposition[] {
  if (Array.isArray(value)) {
    if (value.length === 0) {
      throw new SdkError({
        code: "INVALID_COMPOSITION",
        message: "A .bind([...]) call must include at least one target.",
        hint: "Pass one or more capability definitions, invocations, connections, or compositions.",
      });
    }
    // Flatten every target independently so all entries remain siblings of the
    // same receiver; the caller applies the receiver's fallback anchor below.
    return value.flatMap((target) => toNodes(target, condition));
  }
  if (value instanceof CompositionNode) {
    return [applyCondition(value._composition, condition)];
  }
  if (value instanceof Composition) {
    const nodes = value._nodes.map(cloneComposition);
    if (condition) {
      return [applyCondition(nodes[0]!, condition), ...nodes.slice(1)];
    }
    return nodes;
  }
  if (isConnection(value)) {
    const bindings = bindingsFromConnection(value);
    const comp: CapabilityComposition = {
      kind: "capability",
      capabilityRef: value.__capabilityRef ?? "",
      bindings,
      incomingConditions: value.__conditions.map((c) => ({
        expression: c.expression,
        message: c.message,
      })),
      sources: sourcesFromBindings(bindings),
    };
    return [applyCondition(comp, condition)];
  }
  if (isCapabilityReference(value)) {
    const comp: CapabilityComposition = {
      kind: "capability",
      capabilityRef: value.ref,
      capabilityDef:
        value instanceof CapabilityDefinition ? (value as unknown as CapabilityDefinition<object, object>) : undefined,
      bindings: {},
      incomingConditions: [],
      sources: [],
    };
    return [applyCondition(comp, condition)];
  }
  throw new SdkError({
    code: "INVALID_COMPOSITION",
    message: "Invalid node provided to a `.bind()` chain",
    hint: "Pass a capability, composition, connection, or composition node.",
  });
}

function applyCondition(comp: CapabilityComposition, condition?: Condition): CapabilityComposition {
  if (!condition) return comp;
  const ref = expressionRef(condition.when);
  return {
    ...comp,
    incomingConditions: [
      ...comp.incomingConditions,
      { expression: String(condition.when), message: condition.message },
    ],
    sources: ref && !comp.sources.includes(ref) ? [...comp.sources, ref] : comp.sources,
  };
}

function bindingsFromObject<T extends object>(bindings: ParamBindings<T>, capabilityRef: string): {
  bindings: Record<string, ValueRefManifest>;
  sources: string[];
} {
  const map: Record<string, ValueRefManifest> = {};
  const sources = new Set<string>();
  for (const [name, value] of Object.entries(bindings)) {
    if (value === undefined) continue;
    const path = `capability "${capabilityRef}" binding "${name}"`;
    const source = toValueRef(value, path);
    const refs = referencedCapabilities(source);
    if (refs.length > 1) throw crossSourceError(path, refs);
    if (refs.length === 1) sources.add(refs[0]!);
    map[name] = source;
  }
  return { bindings: map, sources: [...sources] };
}

function bindingsFromConnection(connection: Connection<object, object>): Record<string, ValueRefManifest> {
  const map: Record<string, ValueRefManifest> = {};
  for (const binding of connection.__bindings) {
    const path = `connection binding "${binding.target}"`;
    const refs = referencedCapabilities(binding.source);
    if (refs.length > 1) throw crossSourceError(path, refs);
    map[binding.target] = cloneValueRef(binding.source, path);
  }
  return map;
}

/**
 * sourcesFromBindings collects the distinct capability identities a node's
 * bindings reference, so dependency edges come from the actual nested
 * references rather than only top-level ones.
 */
function sourcesFromBindings(bindings: Record<string, ValueRefManifest>): string[] {
  const sources = new Set<string>();
  for (const source of Object.values(bindings)) {
    for (const ref of referencedCapabilities(source)) sources.add(ref);
  }
  return [...sources];
}

/**
 * crossSourceError reports a mapping that reads from more than one capability.
 * A binding mapping is evaluated against exactly one source capability; a
 * hidden join would be ambiguous, so it is rejected instead.
 */
function crossSourceError(path: string, refs: string[]): SdkError {
  return new SdkError({
    code: "INVALID_MAPPING",
    message: `mapping value at "${path}" combines references from capabilities ${refs
      .map((ref) => `"${ref}"`)
      .join(", ")}; a binding mapping may reference at most one capability`,
    path,
    hint: "Split the value into separate mappings or compose the values in an assembly result.",
  });
}

function cloneComposition(node: CapabilityComposition): CapabilityComposition {
  return {
    kind: "capability",
    capabilityRef: node.capabilityRef,
    capabilityDef: node.capabilityDef,
    bindings: Object.fromEntries(
      Object.entries(node.bindings).map(([name, source]) => [name, cloneValueRef(source, `binding "${name}"`)])
    ),
    incomingConditions: node.incomingConditions.map((c) => ({ ...c })),
    sources: [...node.sources],
    anchor: node.anchor,
  };
}

function isConnection(value: unknown): value is Connection<object, object> {
  return Boolean(value && typeof value === "object" && "__kind" in value && value.__kind === "connection");
}

function isCapabilityReference(value: unknown): value is CapabilityReference<object, object> {
  return Boolean(value && typeof value === "object" && "ref" in value && "result" in value);
}