import {
  Capability,
  Assembly,
  connect,
  list,
  number,
  string,
  type DataExpression,
  type Expression,
  type Expressionify,
  type FieldRules,
  type InferSchema,
  type ListField,
  type PortManifest,
  type Schema,
  type StringField,
} from "./index.js";
import { schemaToManifest } from "./schema.js";

interface GitHubReadParams {
    owner: string;
    repository: string;
    path: string;
    branch?: string;
}

interface GitHubReadResult {
    content: string;
    path: string;
    sha: string;
    metadata: {
        size: number;
    };
}

interface AnalyzeParams {
    content: string;
    path: string;
}

interface AnalyzeResult {
    summary: string;
}

const githubRead = Capability("github.read")
    .paramsSchema<GitHubReadParams>()
    .resultSchema<GitHubReadResult>();

const analyzeContent = Capability("analyze.content")
    .paramsSchema<AnalyzeParams>()
    .resultSchema<AnalyzeResult>();

githubRead.result.content satisfies Expression<string>;
githubRead.result.path satisfies Expression<string>;
githubRead.result.sha satisfies Expression<string>;
githubRead.result.metadata.size satisfies Expression<number>;

// @ts-expect-error unknown result fields must fail in the IDE.
githubRead.result.fileData;

githubRead.withParams({
    owner: "neuron-runtime",
    repository: "neuron",
    path: "README.md",
});

// @ts-expect-error required params field path is missing.
githubRead.withParams({
    owner: "neuron-runtime",
    repository: "neuron",
});

analyzeContent.withParams({
    content: githubRead.result.content,
    path: githubRead.result.path,
});

analyzeContent.withParams({
    // @ts-expect-error number expressions cannot bind to string params.
    content: githubRead.result.metadata.size,
    path: githubRead.result.path,
});

// @ts-expect-error sha is a string but the required params field path is missing.
analyzeContent.withParams({
    content: githubRead.result.sha,
});

analyzeContent.connect<GitHubReadResult>((source) => ({
    content: source.result.content,
    path: source.result.path,
}));

analyzeContent.connect<GitHubReadResult>((source) => ({
    // @ts-expect-error source result has no fileData field.
    content: source.result.fileData,
    path: source.result.path,
}));

connect<GitHubReadResult, AnalyzeParams>((source) => ({
    content: source.result.content,
    path: source.result.path,
}));

const fromRuntimeSchema = Capability("runtime")
    .paramsSchema({
        requiredName: string(),
        optionalName: string().optional(),
    });

fromRuntimeSchema.withParams({ requiredName: "ok" });

// @ts-expect-error runtime schema inference preserves required fields.
fromRuntimeSchema.withParams({ optionalName: "ok" });

Assembly()
    .paramsSchema<GitHubReadParams>()
    .withParams((data) =>
        githubRead.withParams({
            owner: data.owner,
            repository: data.repository,
            path: data.path,
        })
    );

const booleanCapability = Capability("boolean-result").resultSchema<{ active: boolean }>();
  booleanCapability.result.active.and(booleanCapability.result.active);
  // @ts-expect-error boolean expressions cannot be ordered.
  booleanCapability.result.active.greaterThan(true);
  // @ts-expect-error string expressions do not support ordered comparison.
  githubRead.result.content.greaterThan("abc");
  githubRead.result.metadata.size.greaterThan(10);

// ---------------------------------------------------------------------------
// Fan-in: multiple sources binding to the same target capability field
// ---------------------------------------------------------------------------

// Fan-in with different target paths (each source maps to a distinct field).
const targetDiff = Capability("target-diff").paramsSchema({ x: string(), y: string() });
const aDiff = Capability("a-diff").resultSchema({ x: string() });
const bDiff = Capability("b-diff").resultSchema({ y: string() });
// Each source maps to a different target path — this has always been supported.
githubRead.result.content satisfies Expression<string>;
githubRead.result.path satisfies Expression<string>;

// Fan-in with same target path: multiple sources contributing to one field.
// This is now allowed — R3-10 duplicate-target rejection removed.
// The withParams calls below should type-check successfully now that R3-10 is removed.
const targetSame = Capability("target-same").paramsSchema({ count: number() });
const aSame = Capability("a-same").resultSchema({ value: number() });
const bSame = Capability("b-same").resultSchema({ value: number() });
// Both a and b contribute to the same target field `count` — now permitted.
targetSame.withParams({ count: aSame.result.value });
targetSame.withParams({ count: bSame.result.value });

// ---------------------------------------------------------------------------
// Assembly result contract
// ---------------------------------------------------------------------------

interface AssemblyResult {
    summary: string;
    sha: string;
}

Assembly()
    .paramsSchema<GitHubReadParams>()
    .resultSchema<AssemblyResult>()
    .withParams((data) =>
        githubRead.withParams({
            owner: data.owner,
            repository: data.repository,
            path: data.path,
        })
    )
    .result({
        summary: analyzeContent.result.summary,
        sha: githubRead.result.sha,
    });

const noResultType = Assembly().resultSchema();

// @ts-expect-error type-only Assembly result schemas must declare their TypeScript result type.
noResultType.result({ summary: "ok", sha: "abc" });

const typedAssemblyResult = Assembly().resultSchema<AssemblyResult>();
typedAssemblyResult.result({ summary: "ok", sha: "abc" });

// @ts-expect-error required assembly result fields cannot be omitted.
typedAssemblyResult.result({ summary: "ok" });

// @ts-expect-error assembly result fields must use the declared value types.
typedAssemblyResult.result({ summary: 42, sha: "abc" });

// @ts-expect-error undeclared assembly result fields are rejected.
typedAssemblyResult.result({ summary: "ok", sha: "abc", extra: true });

type UndefinedValueResult = { requiredValue: string | undefined; optionalValue?: string };
const resultWithUndefined = Assembly().resultSchema<UndefinedValueResult>();
resultWithUndefined.result({ requiredValue: "present" });

// @ts-expect-error a required property remains required even if its value includes undefined.
resultWithUndefined.result({ optionalValue: "optional" });

// @ts-expect-error undefined is not a valid mapped result value.
resultWithUndefined.result({ requiredValue: undefined });

const paramsWithUndefined = Capability("params-with-undefined").paramsSchema<{
    requiredValue: string | undefined;
}>();

// @ts-expect-error a required capability parameter cannot be omitted.
paramsWithUndefined.withParams({});
paramsWithUndefined.withParams({ requiredValue: "present" });

// @ts-expect-error undefined is not a valid capability parameter binding.
paramsWithUndefined.withParams({ requiredValue: undefined });

const runtimeAssemblyResult = Assembly().resultSchema({
    name: string(),
    count: number(),
});
runtimeAssemblyResult.result({ name: "sample", count: 1 });

// @ts-expect-error runtime schema field values are type checked.
runtimeAssemblyResult.result({ name: "sample", count: "one" });

// @ts-expect-error an Assembly must declare resultSchema before result.
Assembly().result({ summary: "ok" });

// The type-only resultSchema form and the schema form both accept `.result()`.
Assembly().resultSchema({ summary: string(), sha: string() });
// ---------------------------------------------------------------------------
// Runtime declaration and runtime configuration
// ---------------------------------------------------------------------------

Capability("minimal").runtime({ name: "neuron:core:set" });

Capability("full").runtime({
    name: "acme:http",
    version: "^1.2.0",
    registry: "github",
    runtimeConfig: {
        execution: { mode: "wait", timeout: "5s" },
        retry: { policy: "exponential", maxAttempts: 3, initialBackoff: "100ms", maxBackoff: "2s" },
    },
});

// Every runtimeConfig group is optional; declaring none is the normal case.
Capability("no-groups").runtime({ name: "acme:http", runtimeConfig: {} });

// @ts-expect-error the runtime name is required.
Capability("no-name").runtime({ version: "1.0.0" });

// @ts-expect-error execution mode is a closed set of wait and detach.
Capability("bad-mode").runtime({ name: "acme:http", runtimeConfig: { execution: { mode: "detatch" } } });

// @ts-expect-error retry policy is a closed set.
Capability("bad-policy").runtime({ name: "acme:http", runtimeConfig: { retry: { policy: "linear" } } });

// @ts-expect-error runtimeConfig is grouped, not a flat config bag.
Capability("flat").runtime({ name: "acme:http", runtimeConfig: { timeout: "5s", retries: 2 } });

// @ts-expect-error the removed capability-level builder is gone.
Capability("legacy").runtimeConfig({ timeout: "5s" });

// @ts-expect-error the runtime declaration builder replaced capabilityRuntime().
Capability("legacy-decl").capabilityRuntime({ name: "acme:http" });

// Two capabilities may declare the same runtime with different configurations.
const sharedRuntime = { name: "acme:http", version: "1.2.0", registry: "github" } as const;

Capability("sync-call").runtime({ ...sharedRuntime, runtimeConfig: { execution: { mode: "wait" } } });
Capability("fire-and-forget").runtime({ ...sharedRuntime, runtimeConfig: { execution: { mode: "detach" } } });

// ---------------------------------------------------------------------------
// Built-in capability runtimes
// ---------------------------------------------------------------------------

import { set, http, command, filesystem } from "./core.js";

// The built-ins are declared with the name the author gives them, and they run
// through the built-in runtime.
const setValues = set("values");
const httpCall = http("call");
const commandRun = command("run");
const filesystemRead = filesystem("read");

setValues.withParams({ orderId: "o-1" });
httpCall.withParams({ url: "https://example.com/api" });
commandRun.withParams({ command: "git", args: ["status"] });
filesystemRead.withParams({ operation: "read", path: "data.json" });

// @ts-expect-error the http capability needs a url.
httpCall.withParams({ method: "GET" });

// @ts-expect-error the command capability needs the program to run.
commandRun.withParams({ args: ["status"] });

// @ts-expect-error the filesystem capability needs an operation and a path.
filesystemRead.withParams({ operation: "read" });

// The results are typed.
httpCall.result.status_code satisfies Expression<number>;
httpCall.result.content_type satisfies Expression<string>;
commandRun.result.exit_code satisfies Expression<number>;
commandRun.result.timed_out satisfies Expression<boolean>;
const maybeExists = filesystemRead.result.exists;
maybeExists satisfies Expression<boolean | undefined> | undefined;

// The body of a response can be narrowed by the author.
const typedCall = http<{ id: string }>("typed-call");
typedCall.result.body satisfies { readonly id: Expression<string> } | Expression<string>;

// ---------------------------------------------------------------------------
// T-018 hardening: mapping values, schema modes, optionality, and exports
// ---------------------------------------------------------------------------

const booleanSource = Capability("boolean-source").resultSchema<{ active: boolean }>();
const booleanTarget = Capability("boolean-target").paramsSchema<{ active: boolean }>();

booleanTarget.withParams({ active: booleanSource.result.active });

// @ts-expect-error computed predicates are conditions, not mapping values.
booleanTarget.withParams({ active: booleanSource.result.active.equals(true) });

const computedAssemblyResult = Assembly().resultSchema<{ active: boolean }>();
computedAssemblyResult.result({ active: booleanSource.result.active });

// @ts-expect-error computed predicates are conditions, not result mappings.
computedAssemblyResult.result({ active: booleanSource.result.active.equals(true) });

// @ts-expect-error a typed capability params schema cannot be declared twice.
Capability("twice-typed-params").paramsSchema<{ a: string }>().paramsSchema<{ b: string }>();

// @ts-expect-error a runtime schema cannot overwrite a typed capability params schema.
Capability("twice-mixed-params").paramsSchema<{ a: string }>().paramsSchema({ a: string() });

// @ts-expect-error a typed capability result schema cannot be declared twice.
Capability("twice-typed-result").resultSchema<{ a: string }>().resultSchema<{ b: string }>();

// @ts-expect-error an Assembly params schema cannot be declared twice.
Assembly().paramsSchema<{ a: string }>().paramsSchema<{ b: string }>();

interface OptionalShape {
  required: string;
  optional?: number;
}

declare const requiredExpression: DataExpression<string>;
const optionalExpression: Expressionify<OptionalShape> = { required: requiredExpression };
void optionalExpression;

// @ts-expect-error Expressionify preserves optionality; required fields remain required.
const missingRequiredExpression: Expressionify<OptionalShape> = {};

const optionalSchema: Schema<OptionalShape> = { required: string(), optional: number().optional() };
void optionalSchema;

// @ts-expect-error Schema preserves optionality; required fields remain required.
const missingRequiredSchema: Schema<OptionalShape> = {};

list().of(string()) satisfies ListField<string>;
list().optional().of(string()) satisfies ListField<string, false>;

// @ts-expect-error .of() preserves TRequired; a required field is not optional.
const widenedList: ListField<string, false> = list().of(string());
void widenedList;

import * as sdk from "./index.js";

// @ts-expect-error RuntimeResources is not exported from the TypeScript SDK.
sdk.RuntimeResources;

// ---------------------------------------------------------------------------
// T-111: required/non-null by default; optional and nullable are independent.
// ---------------------------------------------------------------------------

type Equal<A, B> = (<T>() => T extends A ? 1 : 2) extends (<T>() => T extends B ? 1 : 2) ? true : false;
type Expect<T extends true> = T;

type OptionalField = ReturnType<StringField["optional"]>;
type NullableField = ReturnType<StringField["nullable"]>;
type OptionalNullableField = ReturnType<OptionalField["nullable"]>;
type NullableOptionalField = ReturnType<NullableField["optional"]>;

type DefaultState = Expect<Equal<[StringField["__required"], StringField["__nullable"]], [true, false]>>;
type OptionalState = Expect<Equal<[OptionalField["__required"], OptionalField["__nullable"]], [false, false]>>;
type NullableState = Expect<Equal<[NullableField["__required"], NullableField["__nullable"]], [true, true]>>;
type BothState = Expect<Equal<[OptionalNullableField["__required"], OptionalNullableField["__nullable"]], [false, true]>>;
type BothOrderIndependent = Expect<Equal<OptionalNullableField, NullableOptionalField>>;
void (0 as unknown as DefaultState);
void (0 as unknown as OptionalState);
void (0 as unknown as NullableState);
void (0 as unknown as BothState);
void (0 as unknown as BothOrderIndependent);

declare const defaultInferred: InferSchema<{ value: StringField }>;
declare const optionalInferred: InferSchema<{ value: OptionalField }>;
declare const nullableInferred: InferSchema<{ value: NullableField }>;
declare const bothInferred: InferSchema<{ value: OptionalNullableField }>;

defaultInferred satisfies { value: string };
optionalInferred satisfies { value?: string | undefined };
nullableInferred satisfies { value: string | null };
bothInferred satisfies { value?: string | null | undefined };

// @ts-expect-error default fields are non-null.
const invalidDefault: InferSchema<{ value: StringField }> = { value: null };
void invalidDefault;

declare const port: PortManifest;
port.nullable satisfies boolean;
const ports = schemaToManifest({ value: string() }).ports;
ports[0]! satisfies { required: boolean; nullable: boolean; type: string; name: string };

declare const rules: FieldRules;
// @ts-expect-error presence flags are port-level, not schema rules.
rules.required;
// @ts-expect-error nullability is port-level, not a schema rule.
rules.nullable;


// ---------------------------------------------------------------------------
// T-112: recursive Expressionify and BindValue authoring surfaces.
// ---------------------------------------------------------------------------

interface RecursivePayload {
  ids: string[];
  metadata: { valid: boolean; count: number };
  batches: Array<{ id: string; accepted: boolean }>;
}

const recursiveSource = Capability("recursive-source").resultSchema<RecursivePayload>();
const recursiveTarget = Capability("recursive-target").paramsSchema<{ payload: RecursivePayload }>();

recursiveTarget.withParams({
  payload: {
    ids: [recursiveSource.result.ids[0]!, "fallback"],
    metadata: {
      valid: recursiveSource.result.metadata.valid,
      count: recursiveSource.result.metadata.count,
    },
    batches: [{
      id: recursiveSource.result.batches[0]!.id,
      accepted: recursiveSource.result.batches[0]!.accepted,
    }],
  },
});

// @ts-expect-error nested array items must match the declared item type.
recursiveTarget.withParams({ payload: { ids: [42], metadata: { valid: true, count: 1 }, batches: [] } });

recursiveTarget.withParams({
  payload: {
    ids: ["ok"],
    metadata: {
      // @ts-expect-error computed predicates are not valid mapping data.
      valid: recursiveSource.result.metadata.valid.equals(true),
      count: 1,
    },
    batches: [],
  },
});

// @ts-expect-error required nested object fields remain required.
recursiveTarget.withParams({ payload: { ids: ["ok"], metadata: { valid: true }, batches: [] } });

const recursiveRead: Expressionify<RecursivePayload> = {
  ids: [recursiveSource.result.ids[0]!],
  metadata: {
    valid: recursiveSource.result.metadata.valid,
    count: recursiveSource.result.metadata.count,
  },
  batches: [{
    id: recursiveSource.result.batches[0]!.id,
    accepted: recursiveSource.result.batches[0]!.accepted,
  }],
};
void recursiveRead;
