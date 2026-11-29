import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { formatDiagnostic, SdkError, type DiagnosticFormat } from "../diagnostics.js";
import { isPlainObject } from "../json.js";
import { buildCmdHandler, type BuildIO } from "./build.js";

const HELP_TEXT = `
Neuron SDK

Usage:
  neuron-sdk <command> [options]

Commands:
  build     Compile the project into a manifest (.neuron/manifest.json)
            Options:
              --path <path>   Specify the target project directory
              --entry <file>  Assembly entry file (defaults to index.ts)
              --format <fmt>  Diagnostics format: json or text (default: text)
  version   Print the SDK version
  help      Show this help message
`;

export interface CliIO extends BuildIO {
  /** Signals process failure without terminating in-process callers. */
  fail(code: number): void;
}

export interface ParsedCliArgs {
  command: string | undefined;
  path: string | undefined;
  entry: string | undefined;
  format: DiagnosticFormat;
  version: boolean;
  help: boolean;
}

const defaultIO: CliIO = {
  out: (message) => console.log(message),
  err: (message) => console.error(message),
  fail: (code) => {
    process.exitCode = code;
  },
};

/**
 * parseCliArgs is the single boundary between raw argv and SDK CLI behavior.
 * It rejects malformed arguments with structured diagnostics instead of
 * falling back to positional flag scanning, which silently accepted typos.
 */
export function parseCliArgs(argv: readonly string[]): ParsedCliArgs {
  let parsed: ReturnType<typeof parseArgs>;
  try {
    parsed = parseArgs({
      args: [...argv],
      options: {
        path: { type: "string" },
        entry: { type: "string" },
        format: { type: "string", default: "text" },
        version: { type: "boolean", short: "v" },
        help: { type: "boolean", short: "h" },
      },
      allowPositionals: true,
      strict: true,
    });
  } catch (error) {
    throw new SdkError({
      code: "INVALID_ARGUMENT",
      message: error instanceof Error ? error.message : String(error),
      path: "arguments",
      cause: error,
    });
  }

  const values = parsed.values as {
    path?: string;
    entry?: string;
    format?: string;
    version?: boolean;
    help?: boolean;
  };
  const formatValue = values.format ?? "text";
  if (formatValue !== "json" && formatValue !== "text") {
    throw new SdkError({
      code: "INVALID_ARGUMENT",
      message: `Invalid --format "${String(formatValue)}"; expected "json" or "text".`,
      path: "--format",
    });
  }

  const [command, ...rest] = parsed.positionals;
  if (rest.length > 0) {
    throw new SdkError({
      code: "INVALID_ARGUMENT",
      message: `Unexpected argument "${rest[0]}".`,
      path: "arguments",
    });
  }

  return {
    command,
    path: values.path,
    entry: values.entry,
    format: formatValue,
    version: values.version ?? false,
    help: values.help ?? false,
  };
}

/** Reads the SDK version from its own package.json at runtime. */
export async function readSdkVersion(): Promise<string> {
  let directory = dirname(fileURLToPath(import.meta.url));
  // The CLI is either run from src/cli or bundled under dist; a bounded walk
  // finds the SDK manifest without depending on either exact layout.
  for (let depth = 0; depth < 4; depth++) {
    const candidate = join(directory, "package.json");
    try {
      const parsed: unknown = JSON.parse(await readFile(candidate, "utf8"));
      if (
        isPlainObject(parsed) &&
        parsed.name === "@neuronruntime/sdk" &&
        typeof parsed.version === "string" &&
        parsed.version.length > 0
      ) {
        return parsed.version;
      }
    } catch {
      // Try the next directory; the final failure below reports the cause.
    }
    const parent = dirname(directory);
    if (parent === directory) break;
    directory = parent;
  }

  throw new SdkError({
    code: "VERSION_READ_FAILED",
    message: "Could not read the SDK version from package.json.",
    path: "package.json",
    hint: "Reinstall @neuronruntime/sdk so its package.json is present beside the CLI build.",
  });
}

/** Executes one SDK CLI invocation without terminating the process. */
export async function runCli(argv: readonly string[], io: CliIO = defaultIO): Promise<void> {
  let format: DiagnosticFormat = "text";
  try {
    const args = parseCliArgs(argv);
    format = args.format;

    const command = args.version ? "version" : args.help ? "help" : args.command;
    switch (command) {
      case "build":
        await buildCmdHandler(args.path, args.entry, { format, io });
        return;
      case "version": {
        const version = await readSdkVersion();
        io.out(format === "json" ? JSON.stringify({ version }) : version);
        return;
      }
      case "help":
      case undefined:
        io.out(HELP_TEXT);
        return;
      default:
        throw new SdkError({
          code: "INVALID_ARGUMENT",
          message: `Unknown command: "${command}"`,
          path: "command",
          hint: "Run neuron-sdk help for the supported commands.",
        });
    }
  } catch (error) {
    if (format === "json") {
      io.err(formatDiagnostic(error, "json"));
    } else {
      io.err("Neuron SDK error");
      io.err(formatDiagnostic(error, "text"));
    }
    io.fail(1);
  }
}
