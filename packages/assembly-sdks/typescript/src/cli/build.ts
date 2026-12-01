import { mkdir, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import * as process from "node:process";
import { createJiti } from "jiti";
import type { DiagnosticFormat } from "../diagnostics.js";
import { SdkError } from "../diagnostics.js";
import { isPlainObject } from "../json.js";
import type { AssemblyManifest } from "../manifest.js";
import { discoverProject } from "./project.js";
import { validateManifestShape } from "./validate-manifest.js";

export interface BuildIO {
  out(message: string): void;
  err(message: string): void;
}

export interface BuildOptions {
  /** Diagnostics format. JSON build failures go to stderr; text output stays on stdout. */
  format?: DiagnosticFormat;
  /** Injectable output callbacks used by tests and alternate frontends. */
  io?: BuildIO;
}

const defaultIO: BuildIO = {
  out: (message) => console.log(message),
  err: (message) => console.error(message),
};

/**
 * buildCmdHandler produces .neuron/manifest.json from the assembly entry file.
 * The entry is provided by the neuron CLI (build --entry), which owns the
 * project configuration; when omitted it defaults to <root>/index.ts.
 */
export async function buildCmdHandler(
  projectDir: string = process.cwd(),
  entryFile?: string,
  options: BuildOptions = {}
): Promise<void> {
  const format = options.format ?? "text";
  const io = options.io ?? defaultIO;
  // JSON consumers read one JSON document from stderr. Progress is diagnostic
  // text, so it moves off stdout in JSON mode; text mode keeps the historical
  // stdout lines verbatim.
  const progress = format === "json" ? io.err : io.out;

  const project = discoverProject(projectDir);
  const entryFilePath = entryFile
    ? resolve(project.root, entryFile)
    : resolve(project.root, "index.ts");

  progress("Building...");
  progress(`Entry:  ${entryFilePath}`);

  const manifest = await loadManifest(entryFilePath);
  await saveManifest(project.outputFile, manifest);
  progress(`Manifest written to: ${project.outputFile}`);
}

/** Evaluates an assembly entry file and returns its default export. */
export async function loadManifest(filePath: string): Promise<unknown> {
  const jiti = createJiti(import.meta.url);
  const module = await jiti.import<{ default?: unknown }>(filePath);
  const exported = module.default;
  // jiti's CommonJS interop synthesizes `default` as the module namespace when
  // an entry has no default export. Manifest markers identify a deliberate
  // default export before shape validation so a missing export is not reported
  // as a malformed manifest.
  if (!hasManifestMarkers(exported)) {
    throw new SdkError({
      code: "INVALID_ENTRY",
      message: `Entry file ${filePath} returned no default manifest export`,
      file: filePath,
      path: "default",
      hint: "Export the Assembly manifest with `export default Assembly()...toManifest()`.",
    });
  }
  return exported;
}

function hasManifestMarkers(value: unknown): value is Record<string, unknown> {
  if (!isPlainObject(value)) return false;
  return "apiVersion" in value && "kind" in value;
}

/**
 * Persists a validated JSON snapshot. Validation happens before any write so a
 * malformed authoring result cannot replace a previously valid manifest.
 */
export async function saveManifest(outputPath: string, manifest: unknown): Promise<void> {
  if (!outputPath) {
    throw new SdkError({
      code: "INVALID_ARGUMENT",
      message: "output path is missing.",
      path: "outputPath",
    });
  }

  const snapshot: AssemblyManifest = validateManifestShape(manifest);
  await mkdir(dirname(outputPath), { recursive: true });
  await writeFile(outputPath, JSON.stringify(snapshot, null, 2), "utf8");
}
