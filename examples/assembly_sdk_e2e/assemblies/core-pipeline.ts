import { Assembly, Capability, number, string } from "@neuronruntime/sdk";

const validate = Capability("order.validate")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema({ orderId: string(), totalCents: number().min(1) })
  .resultSchema({ orderId: string(), totalCents: number().min(1) });

const record = Capability("order.record")
  .runtime({ name: "neuron:core:set" })
  .paramsSchema({
    orderId: string(),
    amountCents: number().min(1),
    state: string(),
  })
  .resultSchema({
    orderId: string(),
    amountCents: number().min(1),
    state: string(),
  });

const assembly = Assembly()
  .paramsSchema({ orderId: string(), totalCents: number().min(1) })
  .resultSchema({
    orderId: string(),
    state: string(),
    amountCents: number().min(1),
  })
  .withParams((data) =>
    validate
      .withParams({
        orderId: data.orderId,
        totalCents: data.totalCents,
      })
      .bind(
        record.withParams({
          orderId: validate.result.orderId,
          amountCents: validate.result.totalCents,
          state: "recorded",
        }),
      ),
  )
  .result({
    orderId: record.result.orderId,
    state: record.result.state,
    amountCents: record.result.amountCents,
  })
  .toManifest();

export default assembly;
