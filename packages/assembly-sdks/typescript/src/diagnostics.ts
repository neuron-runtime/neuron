/**
 * Stable machine-readable codes for SDK authoring and CLI diagnostics.
 *
 * The codes are part of the CLI JSON contract; renaming one is a breaking
 * change even when the human-readable message is unchanged.
 */
export type SdkErrorCode =
  | "INVALID_ARGUMENT"
  | "INVALID_LITERAL"
  | "UNSUPPORTED_RULE"
  | "INVALID_RULE"
  | "INVALID_MANIFEST"
  | "SCHEMA_DECLARATION_CONFLICT"
  | "INVALID_MAPPING"
  | "INVALID_ASSEMBLY"
  | "INVALID_COMPOSITION"
  | "INVALID_ENTRY"
  | "VERSION_READ_FAILED";

export type DiagnosticFormat = "json" | "text";

/** A JSON-serializable view of an SDK diagnostic. */
export interface SdkDiagnostic {
  code: SdkErrorCode;
  message: string;
  file: string | null;
  line: number | null;
  column: number | null;
  path: string | null;
  hint: string | null;
  cause: SdkDiagnostic | null;
}

export interface SdkErrorOptions {
  code: SdkErrorCode;
  message: string;
  file?: string;
  line?: number;
  column?: number;
  path?: string;
  hint?: string;
  cause?: unknown;
}

/**
 * SdkError carries structured authoring context without replacing the normal
 * Error contract. Its message, stack and cause chain stay intact so existing
 * text diagnostics and callers that inspect `cause` continue to work.
 */
export class SdkError extends Error {
  readonly code: SdkErrorCode;
  readonly file?: string;
  readonly line?: number;
  readonly column?: number;
  readonly path?: string;
  readonly hint?: string;

  constructor(options: SdkErrorOptions) {
    super(options.message, options.cause === undefined ? undefined : { cause: options.cause });
    this.code = options.code;
    if (options.file !== undefined) this.file = options.file;
    if (options.line !== undefined) this.line = options.line;
    if (options.column !== undefined) this.column = options.column;
    if (options.path !== undefined) this.path = options.path;
    if (options.hint !== undefined) this.hint = options.hint;
  }

  /** Returns the stable JSON shape emitted by `--format json`. */
  toDiagnostic(): SdkDiagnostic {
    return {
      code: this.code,
      message: this.message,
      file: this.file ?? null,
      line: this.line ?? null,
      column: this.column ?? null,
      path: this.path ?? null,
      hint: this.hint ?? null,
      cause: diagnosticCause(this.cause),
    };
  }
}

/** Wraps an unknown thrown value without losing its message or cause chain. */
export function toSdkError(error: unknown, code: SdkErrorCode, path?: string): SdkError {
  if (error instanceof SdkError) return error;
  if (error instanceof Error) {
    return new SdkError({
      code,
      message: error.message,
      path: (error as Error & { path?: string }).path ?? path,
      cause: error.cause,
    });
  }
  return new SdkError({ code, message: String(error), path, cause: error });
}

/** Renders a diagnostic in the requested CLI format. */
export function formatDiagnostic(error: unknown, format: DiagnosticFormat = "text"): string {
  const sdkError = error instanceof SdkError ? error : toSdkError(error, "INVALID_ASSEMBLY");
  if (format === "json") {
    return JSON.stringify({ error: sdkError.toDiagnostic() }, null, 2);
  }
  return textDiagnostic(sdkError);
}

function textDiagnostic(error: Error, seen = new Set<unknown>()): string {
  if (seen.has(error)) return "[cyclic error cause]";
  seen.add(error);

  // The stack includes the Assembly entry file and source line for errors
  // thrown while evaluating a project. Printing only message used to hide it.
  const lines = [error.stack ?? `${error.name}: ${error.message}`];
  const cause = (error as Error & { cause?: unknown }).cause;
  if (cause !== undefined) {
    lines.push("Caused by:");
    lines.push(cause instanceof Error ? textDiagnostic(cause, seen) : String(cause));
  }
  return lines.join("\n");
}

function diagnosticCause(cause: unknown, seen = new Set<unknown>()): SdkDiagnostic | null {
  if (cause === undefined || cause === null) return null;
  if (seen.has(cause)) return null;
  seen.add(cause);
  if (cause instanceof SdkError) return cause.toDiagnostic();
  if (cause instanceof Error) {
    return {
      code: "INVALID_ASSEMBLY",
      message: cause.message,
      file: null,
      line: null,
      column: null,
      path: null,
      hint: null,
      cause: diagnosticCause(cause.cause, seen),
    };
  }
  return {
    code: "INVALID_ASSEMBLY",
    message: String(cause),
    file: null,
    line: null,
    column: null,
    path: null,
    hint: null,
    cause: null,
  };
}
