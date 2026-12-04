import { Assembly, Capability, string } from "@neuronruntime/sdk";

// Durability is a runtime deployment policy, not part of the assembly manifest.
// This schema demonstrates required-by-default, optional, and nullable inputs.
const echoJob = Capability("durable.echo")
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

const manifest = Assembly()
  .paramsSchema({
    jobId: string(),
    optionalNote: string().optional(),
    nullableLabel: string().nullable(),
  })
  .resultSchema({
    jobId: string(),
    nullableLabel: string().nullable(),
  })
  .withParams((data) => echoJob.withParams({
    jobId: data.jobId,
    nullableLabel: data.nullableLabel,
  }))
  .result({
    jobId: echoJob.result.jobId,
    nullableLabel: echoJob.result.nullableLabel,
  })
  .toManifest();

export default manifest;
