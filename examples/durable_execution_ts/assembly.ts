import { Assembly, Capability, string } from "@neuronruntime/sdk";

// A deliberately small assembly: the same execution/result contract can be
// used in history or durable mode. Durability is selected by the runtime,
// never by the assembly manifest.
const echoJob = Capability("durable.echo")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema<{ jobId: string; payload: string }>()
  .resultSchema({ jobId: string; payload: string });

const manifest = Assembly()
  .paramsSchema<{ jobId: string; payload: string }>()
  .resultSchema({ jobId: string; payload: string })
  .withParams((data) => echoJob.withParams({
    jobId: data.jobId,
    payload: data.payload,
  }))
  .result({
    jobId: echoJob.result.jobId,
    payload: echoJob.result.payload,
  })
  .toManifest();

export default manifest;
