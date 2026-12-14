import { Capability, string, record } from "@neuronruntime/sdk";

export const loadProjectConfig = Capability("release:project-config")
  .runtime({ name: "release:project-config", version: "1.0.0" })
  .paramsSchema({})
  .resultSchema({
    descriptor: record({
      path: string(),
      operation: string(),
      format: string(),
    }),
    upstream: record({
      url: string(),
      method: string(),
      headers: record<Record<string, string>>(),
      format: string(),
      timeout: string(),
    }),
  });
