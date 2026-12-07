import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { Assembly } from "../src/assembly.js";
import { Capability } from "../src/capability.js";
import { SdkError } from "../src/diagnostics.js";
import { buildCmdHandler } from "../src/cli/build.js";
import { parseCliArgs, readSdkVersion, runCli, type CliIO } from "../src/cli/run.js";
import { validateManifestShape } from "../src/cli/validate-manifest.js";

function createIO(): { io: CliIO; out: string[]; err: string[]; codes: number[] } {
  const out: string[] = [];
  const err: string[] = [];
  const codes: number[] = [];
  const io: CliIO = {
    out: (message) => out.push(message),
    err: (message) => err.push(message),
    fail: (code) => codes.push(code),
  };
  return { io, out, err, codes };
}

function sampleManifest(): Record<string, unknown> {
  return Assembly().run(Capability("a").withParams({})).toManifest() as unknown as Record<string, unknown>;
}

async function withProject(run: (root: string) => Promise<void>): Promise<void> {
  const root = await mkdtemp(join(tmpdir(), "neuron-sdk-cli-"));
  try {
    await run(root);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}

describe("parseCliArgs", () => {
  it("parses flags with both space and equals forms", () => {
    expect(parseCliArgs(["build", "--path", "/project", "--entry", "src/main.ts", "--format", "json"])).toEqual({
      command: "build",
      path: "/project",
      entry: "src/main.ts",
      format: "json",
      version: false,
      help: false,
    });
    expect(parseCliArgs(["--format=text", "-v"]).version).toBe(true);
    expect(parseCliArgs(["-h"]).help).toBe(true);
  });

  it("defaults to text format", () => {
    expect(parseCliArgs(["build"]).format).toBe("text");
  });

  it("rejects unknown options, missing values, extra positionals, and bad formats", () => {
    for (const argv of [
      ["build", "--unknown"],
      ["build", "--path"],
      ["build", "extra"],
      ["build", "--format", "yaml"],
    ]) {
      try {
        parseCliArgs(argv);
        throw new Error(`expected ${argv.join(" ")} to be rejected`);
      } catch (error) {
        expect(error).toBeInstanceOf(SdkError);
        expect((error as SdkError).code).toBe("INVALID_ARGUMENT");
      }
    }
  });
});

describe("runCli", () => {
  it("prints the package.json version in text and JSON formats", async () => {
    const version = await readSdkVersion();
    expect(version).toBe("0.1.0");

    const text = createIO();
    await runCli(["version"], text.io);
    expect(text.out).toEqual([version]);
    expect(text.err).toEqual([]);
    expect(text.codes).toEqual([]);

    const json = createIO();
    await runCli(["--version", "--format", "json"], json.io);
    expect(JSON.parse(json.out[0]!)).toEqual({ version });
    expect(json.codes).toEqual([]);
  });

  it("prints help for help, -h, and no command", async () => {
    for (const argv of [["help"], ["-h"], []]) {
      const { io, out, err, codes } = createIO();
      await runCli(argv, io);
      expect(out.join("\n")).toContain("Neuron SDK");
      expect(out.join("\n")).toContain("--format");
      expect(err).toEqual([]);
      expect(codes).toEqual([]);
    }
  });

  it("emits one JSON diagnostic on stderr for an unknown command", async () => {
    const { io, out, err, codes } = createIO();
    await runCli(["bogus", "--format", "json"], io);

    expect(out).toEqual([]);
    expect(err).toHaveLength(1);
    expect(JSON.parse(err[0]!).error.code).toBe("INVALID_ARGUMENT");
    expect(JSON.parse(err[0]!).error.message).toContain("Unknown command");
    expect(codes).toEqual([1]);
  });

  it("keeps the existing text error prefix and cause formatting", async () => {
    const { io, err, codes } = createIO();
    await runCli(["bogus"], io);

    expect(err[0]).toBe("Neuron SDK error");
    expect(err[1]).toContain("Unknown command");
    expect(codes).toEqual([1]);
  });

  it("preserves text progress output and writes a validated manifest", async () => {
    await withProject(async (root) => {
      const manifest = sampleManifest();
      const entry = join(root, "index.ts");
      const output = join(root, ".neuron", "manifest.json");
      await writeFile(entry, `export default ${JSON.stringify(manifest)};\n`);

      const { io, out, err, codes } = createIO();
      await runCli(["build", "--path", root], io);

      expect(out).toEqual([
        "Building...",
        `Entry:  ${entry}`,
        `Manifest written to: ${output}`,
      ]);
      expect(err).toEqual([]);
      expect(codes).toEqual([]);
      expect(JSON.parse(await readFile(output, "utf8"))).toEqual(manifest);
    });
  });

  it("sends progress off stdout in JSON build mode", async () => {
    await withProject(async (root) => {
      const entry = join(root, "index.ts");
      await writeFile(entry, `export default ${JSON.stringify(sampleManifest())};\n`);

      const { io, out, err, codes } = createIO();
      await runCli(["build", "--path", root, "--format", "json"], io);

      expect(out).toEqual([]);
      expect(err.join("\n")).toContain("Building...");
      expect(err.join("\n")).toContain("Manifest written to:");
      expect(codes).toEqual([]);
    });
  });

  it("rejects an entry file with no default manifest export", async () => {
    await withProject(async (root) => {
      await writeFile(join(root, "index.ts"), "export const notDefault = 1;\n");
      const { io, out, err, codes } = createIO();

      await expect(buildCmdHandler(root, undefined, { io })).rejects.toMatchObject({
        code: "INVALID_ENTRY",
        message: expect.stringContaining("returned no default manifest export"),
      });
      expect(out.join("\n")).toContain("Building...");
      expect(err).toEqual([]);
      expect(codes).toEqual([]);
    });
  });

  it("does not write an invalid manifest over an existing one", async () => {
    await withProject(async (root) => {
      const output = join(root, ".neuron", "manifest.json");
      await mkdir(join(root, ".neuron"), { recursive: true });
      await writeFile(output, "previous valid manifest");
      const invalid = { ...sampleManifest(), kind: "NotAssembly" };
      const entry = join(root, "index.ts");
      await writeFile(entry, `export default ${JSON.stringify(invalid)};\n`);

      await expect(buildCmdHandler(root, undefined, { io: createIO().io })).rejects.toMatchObject({
        code: "INVALID_MANIFEST",
        path: "manifest.kind",
      });
      expect(await readFile(output, "utf8")).toBe("previous valid manifest");
    });
  });
});

describe("validateManifestShape", () => {
  it("accepts canonical metadata and capability identity fields", () => {
    const manifest = {
      ...sampleManifest(),
      metadata: { name: "sample", version: "1.0.0" },
      capabilities: [
        {
          ...(sampleManifest().capabilities as Record<string, unknown>[])[0]!,
          version: "1.2.3",
          description: "sample capability",
        },
      ],
    };

    expect(() => validateManifestShape(manifest)).not.toThrow();
  });

  it("rejects unsupported rule types and missing capability arrays", () => {
    const manifest = sampleManifest();
    const invalid = {
      ...manifest,
      capabilities: [
        {
          ...(manifest.capabilities as Record<string, unknown>[])[0]!,
          params: [{ name: "value", type: "integer", required: true }],
        },
      ],
    };

    expect(() => validateManifestShape(invalid)).toThrow(/manifest\.capabilities\[0\]\.params\[0\]\.type/);
  });
});


describe("recursive ValueRef manifest validation", () => {
  const nestedReference = {
    kind: "object",
    fields: {
      ids: {
        kind: "array",
        items: [
          { kind: "capabilityResult", capability: "a", path: ["id"] },
          { kind: "literal", value: "fallback" },
        ],
      },
      metadata: {
        kind: "object",
        fields: {
          valid: { kind: "capabilityResult", capability: "a", path: ["valid"] },
        },
      },
    },
  };

  it("accepts nested arrays and objects emitted by the SDK converter", () => {
    const manifest = {
      ...sampleManifest(),
      bindings: [{
        from: "a",
        to: "a",
        mappings: [{ target: "payload", source: nestedReference }],
        validations: [],
      }],
    };
    expect(validateManifestShape(manifest).bindings[0]?.mappings[0]?.source).toEqual(nestedReference);
  });

  it("rejects malformed recursive variants and non-scalar literals", () => {
    const cases = [
      { kind: "array", fields: {}, items: [] },
      { kind: "array", items: "not-an-array" },
      { kind: "object", items: [] },
      { kind: "object", fields: { "": { kind: "literal", value: 1 } } },
      { kind: "object", fields: { "   ": { kind: "literal", value: 1 } } },
      { kind: "literal", value: ["not", "scalar"] },
      { kind: "literal", value: Number.POSITIVE_INFINITY },
      { kind: "capabilityResult", capability: "", path: ["id"] },
    ];
    for (const source of cases) {
      const manifest = {
        ...sampleManifest(),
        bindings: [{ from: "a", to: "a", mappings: [{ target: "payload", source }], validations: [] }],
      };
      expect(() => validateManifestShape(manifest)).toThrow(SdkError);
    }
  });

  it("rejects a recursive reference whose node budget is exceeded", () => {
    const manifest = {
      ...sampleManifest(),
      bindings: [{
        from: "a",
        to: "a",
        mappings: [{
          target: "payload",
          source: {
            kind: "array",
            items: Array.from({ length: 4096 }, () => ({ kind: "literal", value: 1 })),
          },
        }],
        validations: [],
      }],
    };
    expect(() => validateManifestShape(manifest)).toThrow(/maximum node count/);
  });
});


it("validates recursive ValueRefs with '__proto__' fields without prototype mutation", () => {
  const fields = JSON.parse(
    '{"__proto__":{"kind":"literal","value":"data"}}'
  ) as Record<string, unknown>;
  const manifest = {
    ...sampleManifest(),
    bindings: [{
      from: "a",
      to: "a",
      mappings: [{ target: "payload", source: { kind: "object", fields } }],
      validations: [],
    }],
  };
  const validated = validateManifestShape(manifest);
  const source = validated.bindings[0]!.mappings[0]!.source;
  expect(Object.keys(source.fields ?? {})).toEqual(["__proto__"]);
  expect(source.fields?.["__proto__"]).toEqual({ kind: "literal", value: "data" });
});
