import { describe, it, expect } from "vitest";
import { SdkError, formatDiagnostic, toSdkError } from "../src/diagnostics.js";

describe("SdkError", () => {
  it("exposes stable diagnostic fields without replacing the Error contract", () => {
    const cause = new Error("root cause");
    const error = new SdkError({
      code: "INVALID_MANIFEST",
      message: "bad manifest",
      file: "index.ts",
      line: 2,
      column: 3,
      path: "manifest.capabilities[0]",
      hint: "fix the capability",
      cause,
    });

    expect(error).toBeInstanceOf(Error);
    expect(error.message).toBe("bad manifest");
    expect(error.stack).toContain("bad manifest");
    expect(error.code).toBe("INVALID_MANIFEST");
    expect(error.file).toBe("index.ts");
    expect(error.line).toBe(2);
    expect(error.column).toBe(3);
    expect(error.path).toBe("manifest.capabilities[0]");
    expect(error.hint).toBe("fix the capability");
    expect(error.cause).toBe(cause);
  });

  it("serializes a JSON diagnostic with a nested cause", () => {
    const error = new SdkError({
      code: "INVALID_LITERAL",
      message: "invalid literal",
      path: "binding.payload.value",
      cause: new Error("undefined is not JSON"),
    });

    const parsed = JSON.parse(formatDiagnostic(error, "json")) as {
      error: { code: string; path: string | null; cause: { message: string } | null };
    };
    expect(parsed.error.code).toBe("INVALID_LITERAL");
    expect(parsed.error.path).toBe("binding.payload.value");
    expect(parsed.error.cause?.message).toBe("undefined is not JSON");
  });

  it("keeps stack and cause text in the text format", () => {
    const error = new SdkError({
      code: "INVALID_RULE",
      message: "outer failure",
      cause: new Error("inner failure"),
    });

    const text = formatDiagnostic(error, "text");
    expect(text).toContain("outer failure");
    expect(text).toContain("Caused by:");
    expect(text).toContain("inner failure");
  });

  it("wraps unknown thrown values and reports cyclic causes", () => {
    const wrapped = toSdkError("boom", "INVALID_ARGUMENT", "argv");
    expect(wrapped.code).toBe("INVALID_ARGUMENT");
    expect(wrapped.message).toBe("boom");
    expect(wrapped.path).toBe("argv");

    const cycle = new Error("cycle") as Error & { cause?: unknown };
    cycle.cause = cycle;
    expect(formatDiagnostic(cycle, "text")).toContain("[cyclic error cause]");
  });
});
