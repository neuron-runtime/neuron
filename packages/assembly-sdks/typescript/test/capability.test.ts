import { describe, it, expect } from "vitest";
import { Capability } from "../src/capability.js";
import { string, number, boolean, list, record } from "../src/schema.js";
import { createExecutionContext, createSourceContext } from "../src/expression.js";

describe("Capability", () => {
  it("defaults the capability runtime to the built-in neuron:core:set", () => {
    const svc = Capability("validate-order");
    expect(svc.ref).toBe("validate-order");
    expect(svc.toManifest()).toEqual({
      name: "validate-order",
      capabilityRuntime: { name: "neuron:core:set" },
      params: [],
      results: [],
    });
  });

  it("gives the built-in runtime no version and no registry", () => {
    // A built-in capability runtime runs in-process. It is never resolved
    // against a registry, so a version and a registry would state that a
    // package that does not exist has a version.
    const svc = Capability("my-capability");
    expect(svc.toManifest().capabilityRuntime).toEqual({
      name: "neuron:core:set",
    });
  });
});

describe("Capability.runtime()", () => {
  it("sets explicit runtime name, version, registry", () => {
    const svc = Capability("http-call").runtime({
      name: "http.get",
      version: "2.0.0",
      registry: "github",
    });

    expect(svc.toManifest().capabilityRuntime).toEqual({
      name: "http.get",
      version: "2.0.0",
      registry: "github",
    });
  });

  it("defaults missing runtime version to latest and registry to local", () => {
    const svc = Capability("http-call").runtime({ name: "http.get" });
    expect(svc.toManifest().capabilityRuntime).toEqual({
      name: "http.get",
      version: "latest",
      registry: "local",
    });
  });

  it("gives a built-in runtime no version and no registry", () => {
    const svc = Capability("set-values").runtime({ name: "neuron:core:set" });
    expect(svc.toManifest().capabilityRuntime).toEqual({
      name: "neuron:core:set",
    });
  });

  it("drops a version and a registry declared for a built-in runtime", () => {
    // A built-in is never resolved and never installed, so the version and
    // the registry are not part of its identity and are not carried.
    const svc = Capability("set-values").runtime({
      name: "neuron:core:set",
      version: "1.0.0",
      registry: "github",
    });
    expect(svc.toManifest().capabilityRuntime).toEqual({
      name: "neuron:core:set",
    });
  });

  it("emits no runtimeConfig key when none is declared", () => {
    // An author who declares nothing must produce no key at all, so N.O.R.E.
    // supplies every default rather than the SDK manufacturing an empty one.
    const svc = Capability("http-call").runtime({ name: "http.get" });
    expect("runtimeConfig" in svc.toManifest().capabilityRuntime).toBe(false);
    expect(Object.keys(svc.toManifest().capabilityRuntime)).toEqual([
      "name",
      "version",
      "registry",
    ]);
  });

  it("carries a grouped runtimeConfig into the manifest runtime declaration", () => {
    const svc = Capability("http-call").runtime({
      name: "http.get",
      runtimeConfig: {
        execution: { mode: "detach", timeout: "5s" },
        retry: { policy: "exponential", maxAttempts: 3, initialBackoff: "100ms" },
      },
    });

    expect(svc.toManifest().capabilityRuntime).toEqual({
      name: "http.get",
      version: "latest",
      registry: "local",
      runtimeConfig: {
        execution: { mode: "detach", timeout: "5s" },
        retry: { policy: "exponential", maxAttempts: 3, initialBackoff: "100ms" },
      },
    });
  });

  it("keeps runtimeConfig out of the capability's params and results", () => {
    // runtimeConfig instructs N.O.R.E.; it is never capability input.
    const svc = Capability("http-call")
      .runtime({
        name: "http.get",
        runtimeConfig: { execution: { mode: "detach", timeout: "5s" } },
      })
      .paramsSchema({ url: string() })
      .resultSchema({ status: number() });

    const manifest = svc.toManifest();
    expect(manifest.params.map((p) => p.name)).toEqual(["url"]);
    expect(manifest.results.map((p) => p.name)).toEqual(["status"]);
    expect(manifest.capabilityRuntime.runtimeConfig).toBeDefined();
    expect(JSON.stringify(manifest.params)).not.toContain("runtimeConfig");
    expect(JSON.stringify(manifest.results)).not.toContain("runtimeConfig");
  });

  it("gives two capabilities on the same runtime their own runtimeConfig", () => {
    const shared = { name: "http.get", version: "1.0.0", registry: "github" };
    const wait = Capability("wait-call").runtime({
      ...shared,
      runtimeConfig: { execution: { mode: "wait" } },
    });
    const detach = Capability("detach-call").runtime({
      ...shared,
      runtimeConfig: { execution: { mode: "detach" } },
    });

    expect(wait.toManifest().capabilityRuntime.runtimeConfig).toEqual({
      execution: { mode: "wait" },
    });
    expect(detach.toManifest().capabilityRuntime.runtimeConfig).toEqual({
      execution: { mode: "detach" },
    });
  });

  it("does not let one capability's runtimeConfig leak through a shared object", () => {
    const runtimeConfig = { execution: { mode: "wait" as const, timeout: "5s" } };
    const svc = Capability("a").runtime({ name: "http.get", runtimeConfig });
    runtimeConfig.execution.timeout = "99s";

    expect(svc.toManifest().capabilityRuntime.runtimeConfig).toEqual({
      execution: { mode: "wait", timeout: "5s" },
    });
  });
});

describe("Capability schemas", () => {
  it("declares input schema with runtime validation rules", () => {
    const svc = Capability("my-capability").paramsSchema({
      email: string().email(),
      age: number().min(18).max(120).optional(),
    });

    const manifest = svc.toManifest();
    expect(manifest.params).toEqual([
      {
        name: "email",
        type: "string",
        required: true,
        nullable: false,
        rules: { type: "string", format: "email" },
      },
      {
        name: "age",
        type: "number",
        required: false,
        nullable: false,
        rules: { type: "number", minimum: 18, maximum: 120 },
      },
    ]);
  });

  it("declares output schema with runtime validation rules", () => {
    const svc = Capability("my-capability").resultSchema({
      verified: boolean(),
      tier: string(),
      items: list(),
      meta: record(),
    });

    const manifest = svc.toManifest();
    expect(manifest.results.map((o) => o.type)).toEqual([
      "boolean",
      "string",
      "array",
      "object",
    ]);
  });

  it("supports the type-only schema overload (no runtime rules)", () => {
    const svc = Capability("my-capability").paramsSchema().resultSchema();
    const manifest = svc.toManifest();
    expect(manifest.params).toEqual([]);
    expect(manifest.results).toEqual([]);
  });

  it("rejects a runtime schema after a type-only schema declaration", () => {
    const typed = Capability("my-capability").paramsSchema<{ name: string }>();
    expect(() => (typed as unknown as { paramsSchema: (schema: object) => unknown }).paramsSchema({
      name: string(),
    })).toThrow(/params schema is already declared/);
  });
});

describe("CapabilityDefinition manifest snapshots", () => {
  it("does not expose mutable internal port rules through toManifest", () => {
    const capability = Capability("read")
      .resultSchema({ content: string().min(3) });

    const first = capability.toManifest();
    first.results[0]!.rules!.minLength = 99;

    expect(capability.toManifest().results[0]?.rules?.minLength).toBe(3);
  });

  it("detaches literal binding values from caller-owned objects", () => {
    const payload = { nested: { value: 1 } };
    const node = Capability("write")
      .paramsSchema({ payload: record() })
      .withParams({ payload });

    payload.nested.value = 99;
    expect(node.bindings.payload).toEqual({
      kind: "object",
      fields: {
        nested: {
          kind: "object",
          fields: {
            value: { kind: "literal", value: 1 },
          },
        },
      },
    });
  });
});

describe("Capability.withParams()", () => {
  it("returns an immutable composition node with bindings", () => {
    const svc = Capability("github.read")
      .paramsSchema({
        owner: string(),
        repository: string(),
      })
      .resultSchema({
        content: string(),
        sha: string(),
      });

    const node = svc.withParams({
      owner: "neuron-runtime",
      repository: "neuron",
    });

    expect(node).toBeInstanceOf(Object);
    expect(node.capabilityRef).toBe("github.read");
    expect(node.bindings).toEqual({
      owner: { kind: "literal", value: "neuron-runtime" },
      repository: { kind: "literal", value: "neuron" },
    });
  });

  it("records structured reference sources", () => {
    const svc = Capability("a").paramsSchema({
      customerId: string(),
      email: string(),
    });
    const exec = createExecutionContext<{ id: string }>();
    const source = createSourceContext<{ email: string }>();

    const node = svc.withParams({
      customerId: exec.params.id,
      email: source.result.email,
    });

    expect(node.bindings.customerId).toEqual({ kind: "assemblyParams", path: ["id"] });
    expect(node.bindings.email).toEqual({ kind: "capabilityResult", path: ["email"] });
  });

  it("does not mutate the original capability definition", () => {
    const svc = Capability("a").resultSchema({ out: string() });
    const before = JSON.stringify(svc.toManifest());
    svc.withParams({});
    expect(JSON.stringify(svc.toManifest())).toBe(before);
  });

  it("produces typed result expressions", () => {
    const svc = Capability("a").resultSchema({ content: string(), sha: string() });
    expect(String(svc.result.content)).toBe("source.result.content");
    expect(String(svc.result.sha)).toBe("source.result.sha");
  });

  it("rejects a computed expression operator result as a binding value", () => {
    const source = createSourceContext<{ active: boolean }>();
    const target = Capability("b").paramsSchema({ active: boolean() });

    expect(() =>
      target.withParams({ active: source.result.active.equals(true) } as never)
    ).toThrow(/expression operator result/);
  });
});

describe("Capability.bind()", () => {
  it("collects capability invocations into a flat composition", () => {
    const a = Capability("a");
    const b = Capability("b");

    const composition = a.bind(b.withParams({}));
    expect(composition._nodes).toHaveLength(2);
    expect(composition._nodes[0]!.capabilityRef).toBe("a");
    expect(composition._nodes[1]!.capabilityRef).toBe("b");
  });

  it("chains three capabilities via .bind().bind()", () => {
    const a = Capability("a");
    const b = Capability("b");
    const c = Capability("c");

    const composition = a.bind(b.withParams({})).bind(c.withParams({}));
    expect(composition._nodes).toHaveLength(3);
    expect(composition._nodes[0]!.capabilityRef).toBe("a");
    expect(composition._nodes[1]!.anchor).toBe("a");
    expect(composition._nodes[2]!.anchor).toBe("b");
  });

  it("derives the source from a result reference instead of the positional anchor", () => {
    const a = Capability("a").resultSchema({ data: string() });
    const b = Capability("b").paramsSchema({ data: string() });

    const composition = a.bind(b.withParams({ data: a.result.data }));
    expect(composition._nodes[1]!.sources).toEqual(["a"]);
    expect(composition._nodes[1]!.anchor).toBeUndefined();
  });

  it("attaches conditions via the second argument", () => {
    const a = Capability("a").resultSchema({ valid: boolean() });
    const b = Capability("b");

    const composition = a.bind(b.withParams({}), {
      when: a.result.valid.equals(true),
      message: "failed",
    });

    const target = composition._nodes[1]!;
    expect(target.incomingConditions).toEqual([
      { expression: "source.result.valid == true", message: "failed" },
    ]);
    expect(target.sources).toEqual(["a"]);
  });
});

describe("installable capability package pattern", () => {
  it("exports a reusable typed capability definition", () => {
    const githubRead = Capability("github.read")
      .paramsSchema({
        owner: string(),
        repository: string(),
        path: string(),
      })
      .resultSchema({
        content: string(),
        sha: string(),
      })
      .runtime({ name: "github.read" });

    expect(githubRead.ref).toBe("github.read");
    expect(githubRead.toManifest().params).toHaveLength(3);
    expect(githubRead.toManifest().results).toHaveLength(2);
    expect(githubRead.toManifest().capabilityRuntime.name).toBe("github.read");
  });
});