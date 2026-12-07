import { Assembly, Capability, string, list, boolean } from "@neuronruntime/sdk";

const aggregateArtifacts = Capability("release:artifacts")
  .runtime({ name: "release:artifacts", version: "1.0.0" })
  .paramsSchema({ document: string() })
  .resultSchema({
    release_id: string(),
    version: string(),
    manifest_digest: string(),
    artifacts: list(string()),
  });

const simulateDeployment = Capability("release:deploy")
  .runtime({
    name: "release:deploy",
    version: "1.0.0",
    runtimeConfig: {
      execution: { mode: "detach", timeout: "60s" },
      retry: {
        policy: "exponential",
        maxAttempts: 3,
        initialBackoff: "250ms",
        maxBackoff: "5s",
      },
    },
  })
  .paramsSchema({ release_id: string(), artifact_digest: string(), target: string() })
  .resultSchema({
    deployment_id: string(),
    release_id: string(),
    target: string(),
    status: string(),
    steps: list(string()),
    simulation: boolean(),
  });

const publish = Assembly()
  .paramsSchema({ document: string(), target: string() })
  .resultSchema({ release_id: string(), version: string(), status: string(), target: string() })
  .withParams((params) =>
    aggregateArtifacts
      .withParams({ document: params.document })
      .bind(
        simulateDeployment.withParams({
          release_id: aggregateArtifacts.result.release_id,
          artifact_digest: aggregateArtifacts.result.manifest_digest,
          target: params.target,
        }),
      ),
  );

// Detached child execution has a separate lifecycle/result. The parent reports
// only that dispatch was accepted; it does not fabricate the child's result.
export default publish
  .result({
    release_id: aggregateArtifacts.result.release_id,
    version: aggregateArtifacts.result.version,
    status: "deployment_dispatched",
    target: publish.params.target,
  })
  .toManifest();
