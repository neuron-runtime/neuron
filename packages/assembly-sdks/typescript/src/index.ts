export { Capability, CapabilityDefinition, CompositionNode, Composition, type CapabilityComposition } from "./capability.js";
export { Assembly, AssemblyDefinition } from "./assembly.js";
export type { AssemblyResultBindings } from "./assembly.js";
export { connect } from "./connection.js";

export {
  string,
  number,
  boolean,
  list,
  record,
} from "./schema.js";
export type {
  Schema,
  SchemaField,
  Infer,
  InferSchema,
  SchemaObject,
  StringField,
  NumberField,
  BooleanField,
  ListField,
  RecordField,
  FieldRules,
} from "./schema.js";

export type {
  Expression,
  Expressionify,
  ExpressionArray,
  SourceContext,
  ExecutionContext,
} from "./expression.js";

export type {
  Connection,
  ParamBindings,
  ParamValue,
  CapabilityReference,
  RuntimeConfig,
  RuntimeDeclaration,
  RuntimeExecution,
  RuntimeRetry,
  SchemaMode,
} from "./capability.js";

export {
  SdkError,
  formatDiagnostic,
  type SdkErrorCode,
  type SdkDiagnostic,
  type SdkErrorOptions,
  type DiagnosticFormat,
} from "./diagnostics.js";

export type {
  ComputedExpression,
  DataExpression,
} from "./expression.js";

export type {
  AssemblyManifest,
  AssemblyResultManifest,
  AssemblyResultFieldManifest,
  CapabilityManifest,
  CapabilityRuntimeManifest,
  BindingManifest,
  BindingMappingManifest,
  BindingValidationManifest,
  ValueRefManifest,
  PortManifest,
} from "./manifest.js";