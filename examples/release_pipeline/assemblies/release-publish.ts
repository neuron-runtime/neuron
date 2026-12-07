import { Assembly, Capability, string, list, boolean, connect } from "@neuronruntime/sdk";

const readDescriptor = Capability("release:read-descriptor")
  .runtime({ name: "neuron:core:filesystem" })
  .paramsSchema({ path: string(), operation: string(), format: string() })
  .resultSchema({ content: string() });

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

type ArtifactManifest = { release_id: string; version: string; manifest_digest: string; artifacts: string[] };
type DeployParams = { release_id: string; artifact_digest: string; target: string };
const manifestToDeploy = connect<ArtifactManifest, DeployParams>((source) => ({
  release_id: source.result.release_id,
  artifact_digest: source.result.manifest_digest,
  target: "staging",
}));

const publish = Assembly()
  .paramsSchema({ document_path: string() })
  .resultSchema({ release_id: string(), version: string(), status: string(), target: string(), document_path: string() })
  .withParams((params) =>
    readDescriptor
      .withParams({ path: params.document_path, operation: "read", format: "text" })
      .bind(
        aggregateArtifacts.withParams({ document: readDescriptor.result.content }),
      )
      .bind(
        simulateDeployment.withParams(manifestToDeploy),
      ),
  );

// Detached child execution has a separate lifecycle/result. The parent reports
// only that dispatch was accepted; it does not fabricate the child's result.
export default publish
  .result({
    release_id: aggregateArtifacts.result.release_id,
    version: aggregateArtifacts.result.version,
    status: "deployment_dispatched",
    target: "staging",
    document_path: publish.params.document_path,
  })
  .toManifest();
