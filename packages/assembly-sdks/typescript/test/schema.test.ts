import { describe, it, expect } from "vitest";
import {
  string,
  number,
  boolean,
  list,
  record,
  validateFieldRules,
  type Infer,
} from "../src/schema.js";
import { schemaToManifest } from "../src/schema.js";
import { Capability } from "../src/capability.js";

describe("schema → manifest conversion", () => {
  it("converts a schema object into port manifests", () => {
    const schema = {
      name: string().required(),
      age: number().min(18),
      tags: list(),
      profile: record(),
      active: boolean(),
    };

    const { ports } = schemaToManifest(schema);
    expect(ports).toEqual([
      {
        name: "name",
        type: "string",
        required: true,
        rules: { type: "string", required: true },
      },
      {
        name: "age",
        type: "number",
        required: false,
        rules: { type: "number", minimum: 18 },
      },
      {
        name: "tags",
        type: "array",
        required: false,
        rules: { type: "array" },
      },
      {
        name: "profile",
        type: "object",
        required: false,
        rules: { type: "object" },
      },
      {
        name: "active",
        type: "boolean",
        required: false,
        rules: { type: "boolean" },
      },
    ]);
  });

  it("snapshots mutable schema builder rules", () => {
    const field = string().min(3);
    const manifest = schemaToManifest({ name: field });

    field.max(12);

    expect(manifest.ports[0]?.rules).toEqual({
      type: "string",
      minLength: 3,
    });
    expect(manifest.rules.name).toEqual({
      type: "string",
      minLength: 3,
    });
  });
});

describe("Infer type utility", () => {
  it("extracts field types from a schema object", () => {
    const User = {
      name: string(),
      age: number(),
      active: boolean(),
      tags: list(),
      meta: record(),
    };

    type UserType = Infer<typeof User>;
    const user: UserType = {
      name: "Ada",
      age: 36,
      active: true,
      tags: ["a"],
      meta: { x: 1 },
    };
    expect(user.name).toBe("Ada");
    expect(user.age).toBe(36);
  });
});

describe("typed capability with schema", () => {
  it("carries the schema in the manifest via toManifest", () => {
    const svc = Capability("user.create").paramsSchema({
      email: string().email().required(),
    });

    const manifest = svc.toManifest();
    expect(manifest.params[0]).toMatchObject({
      name: "email",
      type: "string",
      required: true,
    });
  });
});

describe("schema rule validation", () => {
  it("rejects unsupported rule types and keys", () => {
    expect(() =>
      validateFieldRules({ type: "integer" } as never, "manifest.rules.age")
    ).toThrow(/unsupported schema type "integer"/);
    expect(() =>
      validateFieldRules({ type: "string", unsupported: true } as never, "manifest.rules.name")
    ).toThrow(/unsupported schema rule "unsupported"/);
  });

  it("accepts nested properties, item rules, enum, and nullable rules", () => {
    expect(() =>
      validateFieldRules(
        {
          type: "object",
          properties: {
            tier: { type: "string", enum: ["gold", "silver"] },
            count: { type: "number", nullable: true },
          },
        },
        "manifest.rules.payload"
      )
    ).not.toThrow();
    expect(() =>
      validateFieldRules(
        { type: "array", items: { type: "string", minLength: 1 } },
        "manifest.rules.tags"
      )
    ).not.toThrow();
  });

  it("rejects cyclic rule graphs", () => {
    const rules: Record<string, unknown> = { type: "object" };
    rules.properties = { self: rules };
    expect(() => validateFieldRules(rules as never, "manifest.rules")).toThrow(/cycle/);
  });

  it("preserves required and optional field ports in a nested schema", () => {
    const schema = {
      payload: record({ tier: string().enum(["gold"]).required() }).required(),
      tags: list().of(string()).required(),
      note: string(),
    };

    const { ports, rules } = schemaToManifest(schema);
    expect(ports).toMatchObject([
      { name: "payload", type: "object", required: true },
      { name: "tags", type: "array", required: true },
      { name: "note", type: "string", required: false },
    ]);
    expect(rules.payload).toMatchObject({
      type: "object",
      required: true,
      properties: { tier: { type: "string", required: true } },
    });
    expect(rules.tags).toMatchObject({
      type: "array",
      required: true,
      items: { type: "string" },
    });
  });
});
