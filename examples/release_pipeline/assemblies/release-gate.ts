import { Assembly, Capability, string, number, boolean, list } from "@neuronruntime/sdk";

const readReleaseDescriptor = Capability("release:read-descriptor")
  .runtime({ name: "neuron:core:filesystem" })
  .paramsSchema({ path: string(), operation: string(), format: string() })
  .resultSchema({ content: string() });

const validateRelease = Capability("release:validate")
  .runtime({ name: "release:validate", version: "1.0.0" })
  .paramsSchema({ document: string() })
  .resultSchema({
    release_id: string(),
    version: string(),
    passed: boolean(),
    check_count: number(),
    checks: list(string()),
    failures: list(string()),
  });

const aggregateArtifacts = Capability("release:artifacts")
  .runtime({ name: "release:artifacts", version: "1.0.0" })
  .paramsSchema({ document: string() })
  .resultSchema({
    release_id: string(),
    version: string(),
    manifest_digest: string(),
    artifacts: list(string()),
  });

const inspectWorkspace = Capability("neuron:core:command:inspect")
  .runtime({ name: "neuron:core:command" })
  .paramsSchema({
    command: string(),
    args: list(string()),
    failOnNonZeroExit: boolean(),
    timeout: string(),
    maxOutputBytes: number(),
  })
  .resultSchema({ exit_code: number(), stdout: string(), stderr: string() });

const recordApproval = Capability("neuron:core:set:approval")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema({
    release_id: string(),
    version: string(),
    check_count: number(),
    artifact_digest: string(),
    approved: boolean(),
  })
  .resultSchema({ approved: boolean() });

const releaseGate = Assembly()
  .paramsSchema({ document_path: string() })
  .resultSchema({
    release_id: string(),
    version: string(),
    approved: boolean(),
    artifact_digest: string(),
    check_count: number(),
    validation_checks: list(string()),
    workspace_exit_code: number(),
  })
  .withParams((params) =>
    readReleaseDescriptor
      .withParams({ path: params.document_path, operation: "read", format: "text" })
      .bind([
        validateRelease.withParams({ document: readReleaseDescriptor.result.content }),
        aggregateArtifacts.withParams({ document: readReleaseDescriptor.result.content }),
        inspectWorkspace.withParams({
          command: "/usr/bin/env",
          args: ["printf", "release gate evaluated"],
          failOnNonZeroExit: true,
          timeout: "5s",
          maxOutputBytes: 4096,
        }),
      ])
      .bind(
        recordApproval.withParams({
          release_id: validateRelease.result.release_id,
          version: validateRelease.result.version,
          check_count: validateRelease.result.check_count,
          artifact_digest: aggregateArtifacts.result.manifest_digest,
          approved: recordApproval.result.approved,
        }),
        { when: validateRelease.result.passed, message: "release descriptor validation failed" },
      ),
  )
  .result({
    release_id: validateRelease.result.release_id,
    version: validateRelease.result.version,
    approved: validateRelease.result.passed,
    artifact_digest: aggregateArtifacts.result.manifest_digest,
    check_count: validateRelease.result.check_count,
    validation_checks: validateRelease.result.checks,
    workspace_exit_code: inspectWorkspace.result.exit_code,
  })
  .toManifest();

export default releaseGate;
