import { describe, it, expect } from "vitest";
import { Capability } from "../src/capability.js";
import { cloneValueRef, createExecutionContext, createExpressionProxy, createSourceContext, expressionRef, referencedCapabilities, toValueRef } from "../src/expression.js";
import { string, boolean, number, list, record } from "../src/schema.js";

describe("typed expression proxies", () => {
  it("builds an expression via property access", () => {
    const expr = createExpressionProxy<{ valid: boolean }>("source.result");
    expect(String(expr.valid)).toBe("source.result.valid");
  });

  it("builds nested expressions", () => {
    const expr = createExpressionProxy<{
      validationData: { order: { customerId: string } };
    }>("source.result");
    expect(String(expr.validationData.order.customerId)).toBe(
      "source.result.validationData.order.customerId"
    );
  });

  it("capability.result produces source.result.field", () => {
    const svc = Capability("github.read").resultSchema({
      content: string(),
      sha: string(),
    });
    expect(String(svc.result.content)).toBe("source.result.content");
    expect(String(svc.result.sha)).toBe("source.result.sha");
  });

  it("coerces to string in template literal", () => {
    const expr = createExpressionProxy<{ valid: boolean }>("source.result");
    expect(`${expr.valid}`).toBe("source.result.valid");
  });
});

describe("comparison methods", () => {
  it("equals with boolean", () => {
    const e = createExpressionProxy<{ valid: boolean }>("source.result");
    expect(String(e.valid.equals(true))).toBe("source.result.valid == true");
  });

  it("equals with string value", () => {
    const e = createExpressionProxy<{ status: string }>("source.result");
    expect(String(e.status.equals("active"))).toBe("source.result.status == 'active'");
  });

  it("greaterThan with number", () => {
    const e = createExpressionProxy<{ amount: number }>("source.result");
    expect(String(e.amount.greaterThan(100))).toBe("source.result.amount > 100");
  });

  it("ordered comparisons", () => {
    const e = createExpressionProxy<{ amount: number }>("source.result");
    expect(String(e.amount.greaterThanOrEqualTo(10))).toBe("source.result.amount >= 10");
    expect(String(e.amount.lessThan(100))).toBe("source.result.amount < 100");
    expect(String(e.amount.lessThanOrEqualTo(100))).toBe("source.result.amount <= 100");
  });

  it("notEquals", () => {
    const e = createExpressionProxy<{ status: string }>("source.result");
    expect(String(e.status.notEquals("failed"))).toBe("source.result.status != 'failed'");
  });

  it("and / or", () => {
    const e = createExpressionProxy<{ valid: boolean }>("source.result");
    const left = e.valid.equals(true);
    const right = e.valid.equals(false);
    expect(String(left.and(right))).toBe(
      "(source.result.valid == true) && (source.result.valid == false)"
    );
    expect(String(left.or(right))).toBe(
      "(source.result.valid == true) || (source.result.valid == false)"
    );
  });
});

describe("capability reference identity", () => {
  it("carries capability identity on result references", () => {
    const svc = Capability("github.read").resultSchema({
      content: string(),
      valid: boolean(),
    });
    expect(expressionRef(svc.result.content)).toBe("github.read");
    expect(expressionRef(svc.result.valid.equals(true))).toBe("github.read");
    expect(expressionRef(svc.result.valid.and(svc.result.valid.equals(false)))).toBe("github.read");
  });

  it("carries no identity on generic context references", () => {
    const source = createSourceContext<{ email: string }>();
    const exec = createExecutionContext<{ order: object }>();
    expect(expressionRef(source.result.email)).toBeUndefined();
    expect(expressionRef(exec.params.order)).toBeUndefined();
  });
});

describe("source context", () => {
  it("accesses source.result", () => {
    const source = createSourceContext<{ email: string }>();
    expect(String(source.result.email)).toBe("source.result.email");
  });
});

describe("execution context", () => {
  it("accesses execution.params", () => {
    const exec = createExecutionContext<{ order: { items: string[] } }>();
    expect(String(exec.params.order)).toBe("execution.params.order");
    expect(String(exec.params.order.items)).toBe("execution.params.order.items");
  });
});

describe("recursive structured mapping values", () => {
  it("converts nested arrays and objects into recursive ValueRefs", () => {
    const source = createSourceContext<{ id: string; valid: boolean }>();
    const reference = toValueRef([
      source.result.id,
      "literal",
      { validation: { valid: source.result.valid } },
    ]);

    expect(reference).toEqual({
      kind: "array",
      items: [
        { kind: "capabilityResult", path: ["id"] },
        { kind: "literal", value: "literal" },
        {
          kind: "object",
          fields: {
            validation: {
              kind: "object",
              fields: {
                valid: { kind: "capabilityResult", path: ["valid"] },
              },
            },
          },
        },
      ],
    });
  });

  it("collects every distinct capability dependency from nested values", () => {
    const first = Capability("first").resultSchema<{ id: string }>();
    const second = Capability("second").resultSchema<{ id: string }>();
    const reference = toValueRef({
      ids: [first.result.id, second.result.id, first.result.id],
      metadata: { owner: second.result.id },
    });

    expect(referencedCapabilities(reference)).toEqual(["first", "second"]);
  });

  it("rejects cycles, sparse arrays, and computed expressions in nested values", () => {
    const source = createSourceContext<{ valid: boolean }>();
    const cyclic: unknown[] = [];
    cyclic.push(cyclic);

    expect(() => toValueRef(cyclic)).toThrow(/contains a cycle/);
    expect(() => toValueRef(new Array(2))).toThrow(/is sparse/);
    expect(() => toValueRef([source.result.valid.equals(true)])).toThrow(/operator result/);
  });
});


describe("bounded ValueRef helpers", () => {
  it("rejects oversized input arrays before expanding their child nodes", () => {
    const tooWide = Array.from({ length: 4096 }, () => "value");
    expect(() => toValueRef(tooWide)).toThrow(/maximum reference node count/);
  });

  it("uses the same root depth budget as the Go ValueRef validator", () => {
    let value: unknown = "leaf";
    for (let i = 0; i < 63; i++) value = [value];
    expect(() => toValueRef(value)).not.toThrow();

    value = [value];
    expect(() => toValueRef(value)).toThrow(/maximum reference depth/);
  });

  it("rejects cycles passed directly to dependency traversal and clone helpers", () => {
    const cyclic = { kind: "array", items: [] } as unknown as import("../src/manifest.js").ValueRefManifest;
    cyclic.items = [cyclic];
    expect(() => referencedCapabilities(cyclic)).toThrow(/contains a cycle/);
    expect(() => cloneValueRef(cyclic)).toThrow(/contains a cycle/);
  });

  it("bounds reference clone and dependency collection node counts", () => {
    const tooWide = {
      kind: "array",
      items: Array.from({ length: 4096 }, () => ({ kind: "literal", value: 1 })),
    } as unknown as import("../src/manifest.js").ValueRefManifest;
    expect(() => cloneValueRef(tooWide)).toThrow(/maximum node count/);
    expect(() => referencedCapabilities(tooWide)).toThrow(/maximum node count/);
  });
});


describe("ValueRef object key preservation", () => {
  it("preserves '__proto__' as an ordinary object field through conversion and cloning", () => {
    const value = Object.create(null) as Record<string, unknown>;
    Object.defineProperty(value, "__proto__", {
      value: "data",
      enumerable: true,
      configurable: true,
    });

    const reference = toValueRef(value);
    expect(reference.kind).toBe("object");
    expect(Object.keys(reference.fields ?? {})).toEqual(["__proto__"]);
    expect(reference.fields?.["__proto__"]).toEqual({ kind: "literal", value: "data" });

    const clone = cloneValueRef(reference);
    expect(Object.keys(clone.fields ?? {})).toEqual(["__proto__"]);
    expect(JSON.stringify(clone)).toContain('"__proto__"');
  });
});
