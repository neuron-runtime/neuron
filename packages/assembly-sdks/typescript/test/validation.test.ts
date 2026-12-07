import { describe, it, expect } from "vitest";
import {
  string,
  number,
  boolean,
  list,
  record,
} from "../src/schema.js";

describe("string()", () => {
  it("produces a string field", () => {
    expect(string().__rules).toEqual({ type: "string" });
  });

  it("builds min/max", () => {
    expect(string().min(1).max(100).__rules).toEqual({
      type: "string",
      minLength: 1,
      maxLength: 100,
    });
  });

  it("builds pattern/email/uuid", () => {
    expect(string().pattern("^[a-z]+$").__rules).toEqual({
      type: "string",
      pattern: "^[a-z]+$",
    });
    expect(string().email().__rules).toEqual({ type: "string", format: "email" });
    expect(string().uuid().__rules).toEqual({ type: "string", format: "uuid" });
  });

  it("is required and non-nullable by default", () => {
    const field = string();
    expect(field.__required).toBe(true);
    expect(field.__nullable).toBe(false);
    expect(field.__rules).toEqual({ type: "string" });
  });

  it("keeps presence and nullability independent", () => {
    expect(string().optional().__required).toBe(false);
    expect(string().optional().__nullable).toBe(false);
    expect(string().nullable().__required).toBe(true);
    expect(string().nullable().__nullable).toBe(true);
    expect(string().optional().nullable().__required).toBe(false);
    expect(string().optional().nullable().__nullable).toBe(true);
  });

  it("composes optional and nullable in either order", () => {
    const forward = string().optional().nullable();
    const reverse = string().nullable().optional();
    expect([forward.__required, forward.__nullable]).toEqual([false, true]);
    expect([reverse.__required, reverse.__nullable]).toEqual([false, true]);
    expect(forward.__rules).toEqual(reverse.__rules);
  });
});

describe("number()", () => {
  it("produces a number field", () => {
    expect(number().__rules).toEqual({ type: "number" });
  });

  it("builds min/max/exclusive", () => {
    expect(number().min(0).max(100).__rules).toEqual({
      type: "number",
      minimum: 0,
      maximum: 100,
    });
    expect(number().exclusiveMin(0).exclusiveMax(100).__rules).toEqual({
      type: "number",
      exclusiveMinimum: 0,
      exclusiveMaximum: 100,
    });
  });

  it("builds integer", () => {
    expect(number().integer().__rules).toEqual({ type: "number", multipleOf: 1 });
  });
});

describe("boolean()", () => {
  it("produces a boolean field", () => {
    expect(boolean().__rules).toEqual({ type: "boolean" });
  });
});

describe("list()", () => {
  it("produces an array field", () => {
    expect(list().__rules).toEqual({ type: "array" });
  });

  it("builds minItems/maxItems/uniqueItems/of", () => {
    expect(list().minItems(1).maxItems(10).__rules).toEqual({
      type: "array",
      minItems: 1,
      maxItems: 10,
    });
    expect(list().uniqueItems().__rules).toEqual({
      type: "array",
      uniqueItems: true,
    });
    expect(list(string()).__rules).toEqual({
      type: "array",
      items: { type: "string" },
    });
  });
});

describe("record()", () => {
  it("produces an object field", () => {
    expect(record().__rules).toEqual({ type: "object" });
  });
});
