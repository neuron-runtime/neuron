import { Assembly, Capability, string, list } from "@neuronruntime/sdk";

// Build artifacts capability
const buildArtifacts = Capability("release:artifacts")
  .runtime({ name: "release:artifacts" })
  .paramsSchema({ release_id: string(), version: string() })
  .resultSchema({ manifest_digest: string(), artifacts: list(string()) });

// Deploy release capability (detached with retry)
const deployRelease = Capability("release:deploy")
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
  .resultSchema({ deployment_id: string(), release_id: string(), target: string(), status: string(), steps: list(string()) });

// Release-publish assembly definition
const releasePublishAssembly = Assembly()
  .paramsSchema({ release_id: string(), version: string() })
  .resultSchema({
    release_id: string(),
    status: string(),
  })
  .withParams((data) =>
    buildArtifacts
      .withParams({
        release_id: data.release_id,
        version: data.version,
      })
      .bind(
        deployRelease.withParams({
          release_id: data.release_id,
          artifact_digest: buildArtifacts.result.manifest_digest,
          target: "staging",
        })
      )
  );

// Detached work is tracked as a child execution; its result is not available
// to this parent Assembly. Return a dispatch acknowledgement instead.
const releasePublishManifest = releasePublishAssembly
  .result({
    release_id: releasePublishAssembly.params.release_id,
    status: "deployment_dispatched",
  })
  .toManifest();

export default releasePublishManifest;
