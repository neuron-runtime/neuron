import { Assembly, Capability, string } from "@neuronruntime/sdk";

// Resolves example:echo@1.0.0 from the project's local catalog. No GitHub
// registry is configured or required for this Assembly.
const echo = Capability("example:echo")
  .runtime({ name: "example:echo", version: "1.0.0", registry: "local" })
  .paramsSchema({ value: string() })
  .resultSchema({
    value: string(),
    protocol: string(),
    type: string(),
    version: string(),
  });

const assembly = Assembly()
  .paramsSchema({ value: string() })
  .resultSchema({
    echoed: string(),
    protocol: string(),
    runtimeType: string(),
    runtimeVersion: string(),
  })
  .withParams((data) => echo.withParams({ value: data.value }))
  .result({
    echoed: echo.result.value,
    protocol: echo.result.protocol,
    runtimeType: echo.result.type,
    runtimeVersion: echo.result.version,
  })
  .toManifest();

export default assembly;
