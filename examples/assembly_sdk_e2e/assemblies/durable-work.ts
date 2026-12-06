import { Assembly, Capability, boolean, number, string } from "@neuronruntime/sdk";

const describeJob = Capability("durable.describe")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema({ jobId: string(), nullableLabel: string().nullable() })
  .resultSchema({ jobId: string(), nullableLabel: string().nullable() });

// The 25-second built-in command leaves a controlled window to stop and
// restart N.O.R.E. while the logical execution is still in flight.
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

const assembly = Assembly()
  .paramsSchema({ jobId: string(), nullableLabel: string().nullable() })
  .resultSchema({
    jobId: string(),
    label: string().nullable(),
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
            "setTimeout(() => process.stdout.write('recovered-once'), 25000)",
          ],
          timeout: "60s",
          format: "text",
        }),
      ),
  )
  .result({
    jobId: describeJob.result.jobId,
    label: describeJob.result.nullableLabel,
    output: holdWork.result.stdout,
    success: holdWork.result.success,
    exitCode: holdWork.result.exit_code,
  })
  .toManifest();

export default assembly;
