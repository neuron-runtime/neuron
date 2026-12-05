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
      name: string(),
      age: number().min(18).optional(),
      tags: list().optional(),
      profile: record().optional(),
      active: boolean().optional(),
    };

    const { ports } = schemaToManifest(schema);
    expect(ports).toEqual([
      {
        name: "name",
        type: "string",
        required: true,
        nullable: false,
        rules: { type: "string" },
      },
      {
        name: "age",
        type: "number",
        required: false,
        nullable: false,
        rules: { type: "number", minimum: 18 },
      },
      {
        name: "tags",
        type: "array",
        required: false,
        nullable: false,
        rules: { type: "array" },
      },
      {
        name: "profile",
        type: "object",
        required: false,
        nullable: false,
        rules: { type: "object" },
      },
      {
        name: "active",
        type: "boolean",
        required: false,
        nullable: false,
        rules: { type: "boolean" },
      },
    ]);
  });

  it("emits all four required/nullable port combinations", () => {
    const { ports } = schemaToManifest({
      defaultField: string(),
      optionalField: string().optional(),
      nullableField: string().nullable(),
      bothField: string().optional().nullable(),
    });

    expect(ports.map(({ name, required, nullable }) => ({ name, required, nullable }))).toEqual([
      { name: "defaultField", required: true, nullable: false },
      { name: "optionalField", required: false, nullable: false },
      { name: "nullableField", required: true, nullable: true },
      { name: "bothField", required: false, nullable: true },
    ]);
    for (const port of ports) {
      expect(port.rules).toEqual({ type: "string" });
      expect(port.rules).not.toHaveProperty("required");
      expect(port.rules).not.toHaveProperty("nullable");
    }
  });

  it("treats optional/nullable composition order as equivalent", () => {
    const { ports } = schemaToManifest({
      optionalThenNullable: string().optional().nullable(),
      nullableThenOptional: string().nullable().optional(),
    });

    expect(ports[0]).toEqual({
      name: "optionalThenNullable",
      type: "string",
      required: false,
      nullable: true,
      rules: { type: "string" },
    });
    expect(ports[1]).toEqual({ ...ports[0], name: "nullableThenOptional" });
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
      email: string().email(),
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

  it("accepts nested properties, item rules, and enum rules", () => {
    expect(() =>
      validateFieldRules(
        {
          type: "object",
          properties: {
            tier: { type: "string", enum: ["gold", "silver"] },
            count: { type: "number", minimum: 0 },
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

  it("rejects presence and nullability flags inside schema rules", () => {
    expect(() =>
      validateFieldRules({ type: "string", required: true } as never, "manifest.rules.name")
    ).toThrow(/port contract state, not a schema rule/);
    expect(() =>
      validateFieldRules({ type: "string", nullable: true } as never, "manifest.rules.name")
    ).toThrow(/port contract state, not a schema rule/);
  });

  it("rejects cyclic rule graphs", () => {
    const rules: Record<string, unknown> = { type: "object" };
    rules.properties = { self: rules };
    expect(() => validateFieldRules(rules as never, "manifest.rules")).toThrow(/cycle/);
  });

  it("preserves required and optional field ports in a nested schema", () => {
    const schema = {
      payload: record({ tier: string().enum(["gold"]) }),
      tags: list().of(string()),
      note: string().optional(),
    };

    const { ports, rules } = schemaToManifest(schema);
    expect(ports).toMatchObject([
      { name: "payload", type: "object", required: true, nullable: false },
      { name: "tags", type: "array", required: true, nullable: false },
      { name: "note", type: "string", required: false, nullable: false },
    ]);
    expect(rules.payload).toMatchObject({
      type: "object",
      properties: { tier: { type: "string", enum: ["gold"] } },
    });
    expect(rules.payload).not.toHaveProperty("required");
    expect(rules.tags).toMatchObject({
      type: "array",
      items: { type: "string" },
    });
    expect(rules.tags).not.toHaveProperty("required");
  });
});
