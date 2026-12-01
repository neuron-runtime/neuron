import { describe, it, expect } from "vitest";
import { SdkError } from "../src/diagnostics.js";
import { cloneJsonValue } from "../src/json.js";

function expectInvalidLiteral(action: () => unknown, pathFragment: string): void {
  try {
    action();
    throw new Error("expected cloneJsonValue to reject the value");
  } catch (error) {
    expect(error).toBeInstanceOf(SdkError);
    expect((error as SdkError).code).toBe("INVALID_LITERAL");
    expect((error as SdkError).path).toContain(pathFragment);
  }
}

describe("cloneJsonValue", () => {
  it("clones plain JSON values into a detached snapshot", () => {
    const source = { nested: { count: 1 }, tags: ["a", "b"] };
    const clone = cloneJsonValue(source, "manifest") as typeof source;

    expect(clone).toEqual(source);
    expect(clone.nested).not.toBe(source.nested);
    clone.nested.count = 99;
    expect(source.nested.count).toBe(1);
  });

  it("rejects non-JSON values with exact paths", () => {
    expectInvalidLiteral(() => cloneJsonValue(undefined, "manifest.value"), "manifest.value");
    expectInvalidLiteral(() => cloneJsonValue(1n, "manifest.value"), "manifest.value");
    expectInvalidLiteral(() => cloneJsonValue(Symbol("x"), "manifest.value"), "manifest.value");
    expectInvalidLiteral(() => cloneJsonValue(Number.NaN, "manifest.value"), "manifest.value");
    expectInvalidLiteral(() => cloneJsonValue(() => "x", "binding.target"), "binding.target");
  });

  it("rejects non-plain objects", () => {
    expectInvalidLiteral(() => cloneJsonValue(new Date(), "manifest.variables.when"), "manifest.variables.when");
  });

  it("rejects sparse arrays", () => {
    const sparse: unknown[] = ["a"];
    sparse.length = 3;
    expectInvalidLiteral(() => cloneJsonValue(sparse, "manifest.bindings[0]"), "manifest.bindings[0][1]");
  });

  it("rejects cycles", () => {
    const cycle: Record<string, unknown> = { name: "a" };
    cycle.self = cycle;
    expectInvalidLiteral(() => cloneJsonValue(cycle, "manifest.variables"), "manifest.variables.self");
  });

  it("enforces a bounded nesting depth", () => {
    let deep: unknown = { leaf: true };
    for (let i = 0; i < 70; i++) deep = { nested: deep };

    try {
      cloneJsonValue(deep, "manifest");
      throw new Error("expected cloneJsonValue to reject deep nesting");
    } catch (error) {
      expect(error).toBeInstanceOf(SdkError);
      expect((error as SdkError).code).toBe("INVALID_LITERAL");
      expect((error as SdkError).message).toContain("maximum JSON nesting depth");
    }
  });
});
