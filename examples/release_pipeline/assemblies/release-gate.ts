import { Assembly, Capability, string, number, boolean, list } from "@neuronruntime/sdk";

// Read from filesystem - operation "read" on path, format "text"
const readFile = Capability("neuron:core:filesystem:read")
  .runtime({ name: "neuron:core:filesystem" })
  .paramsSchema({
    document_path: string(),
    operation: string(),
    format: string(),
  })
  .resultSchema({ content: string() });

// Check release document
const checkRelease = Capability("release:checks")
  .runtime({ name: "release:checks" })
  .paramsSchema({ document: string() })
  .resultSchema({
    release_id: string(),
    version: string(),
    passed: boolean(),
    check_count: number(),
    failures: list(string()),
  });

// Build artifacts
const buildArtifacts = Capability("release:artifacts")
  .runtime({ name: "release:artifacts" })
  .paramsSchema({ release_id: string(), version: string() })
  .resultSchema({ manifest_digest: string(), artifacts: list(string()) });

// Collect command info
const collectInfo = Capability("neuron:core:command:collect")
  .runtime({ name: "neuron:core:command" })
  .paramsSchema({
    command: string(),
    args: list(string()),
    failOnNonZeroExit: boolean(),
  })
  .resultSchema({ exit_code: number(), stdout: string(), stderr: string() });

// Record approval (guarded side-effect)
const recordApproval = Capability("neuron:core:set:approval")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema({ release_id: string(), version: string(), check_count: number(), artifact_digest: string(), approved: boolean() })
  .resultSchema({ approved: boolean() });

// Default assembly: release-gate
const releaseGate = Assembly()
  .paramsSchema({ document_path: string() })
  .resultSchema({
    release_id: string(),
    version: string(),
    approved: boolean(),
    artifact_digest: string(),
    check_count: number(),
    command_exit_code: number(),
  })
  .withParams((data) =>
    readFile
      .withParams({
        document_path: data.document_path,
        operation: "read",
        format: "text",
      })
      .bind(
        checkRelease.withParams({
          document: readFile.result.content,
        })
      )
      .bind([
        buildArtifacts.withParams({
          release_id: checkRelease.result.release_id,
          version: checkRelease.result.version,
        }),
        collectInfo.withParams({
          command: "/usr/bin/env",
          args: ["printf", "release gate evaluated"],
          failOnNonZeroExit: true,
        }),
      ])
      .bind(
        recordApproval.withParams({
          release_id: checkRelease.result.release_id,
          version: checkRelease.result.version,
          check_count: checkRelease.result.check_count,
          artifact_digest: buildArtifacts.result.manifest_digest,
          approved: checkRelease.result.passed,
        }),
        { when: checkRelease.result.passed, message: "release checks failed" }
      )
  )
  .result({
    release_id: checkRelease.result.release_id,
    version: checkRelease.result.version,
    approved: checkRelease.result.passed,
    artifact_digest: buildArtifacts.result.manifest_digest,
    check_count: checkRelease.result.check_count,
    command_exit_code: collectInfo.result.exit_code,
  })
  .toManifest();

export default releaseGate;