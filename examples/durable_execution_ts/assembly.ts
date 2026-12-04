import { Assembly, Capability, string, boolean, number } from "@neuronruntime/sdk";

// The metadata capability demonstrates the required-default schema contract.
// optionalNote may be omitted; nullableLabel must be present but may be null.
const describeJob = Capability("durable.describe")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema({
    jobId: string(),
    optionalNote: string().optional(),
    nullableLabel: string().nullable(),
  })
  .resultSchema({
    jobId: string(),
    nullableLabel: string().nullable(),
  });

// A built-in command gives the example a deliberately long-running step.
// If the runtime is killed while this command is running, durable recovery
// re-dispatches it from the beginning (at-least-once semantics).
const holdWork = Capability("durable.hold")
  .runtime({ name: "neuron:core:command" })
  .paramsSchema<{
    command: string;
    args: string[];
    timeout: string;
    format: "text";
  }>()
  .resultSchema<{
    stdout: string;
    success: boolean;
    exit_code: number;
  }>();

const manifest = Assembly()
  .paramsSchema({
    jobId: string(),
    optionalNote: string().optional(),
    nullableLabel: string().nullable(),
  })
  .resultSchema({
    jobId: string(),
    nullableLabel: string().nullable(),
    output: string(),
    success: boolean(),
    exitCode: number(),
  })
  .withParams((data) =>
    describeJob
      .withParams({
        jobId: data.jobId,
        nullableLabel: data.nullableLabel,
      })
      .bind(
        holdWork.withParams({
          command: "node",
          args: [
            "-e",
            "setTimeout(() => process.stdout.write('work-finished'), 30000)",
          ],
          timeout: "2m",
          format: "text",
        }),
      ),
  )
  .result({
    jobId: describeJob.result.jobId,
    nullableLabel: describeJob.result.nullableLabel,
    output: holdWork.result.stdout,
    success: holdWork.result.success,
    exitCode: holdWork.result.exit_code,
  })
  .toManifest();

export default manifest;
