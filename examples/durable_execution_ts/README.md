# Durable execution example

This example separates assembly authoring from runtime durability policy. The TypeScript SDK emits an ordinary assembly manifest; the runtime deployment configuration determines whether unfinished work is resumed after a restart.

It uses only Neuron's built-in `set` and `command` capability runtimes. The `command` capability invokes Node.js for 30 seconds so there is time to terminate the runtime and observe recovery. Node.js must be installed and permitted by the runtime's command policy.

## Build

From this directory:

```bash
pnpm install
pnpm typecheck
neuron build
```

## Start the durable runtime

Start the project runtime from this project directory:

```bash
export NEURON_EXECUTION_DURABILITY=durable
neuron
```

In another terminal, from the same project directory, start a detached execution:

```bash
neuron run --detach --json --params '{"jobId":"job-42","nullableLabel":null}'
```

The schema makes `jobId` required by default, `optionalNote` optional, and `nullableLabel` required but nullable. This request omits `optionalNote` and explicitly passes `null` for `nullableLabel`.

The response contains an `execution_id` and `instance_id`; both are required for the scoped result lookup. The command step waits 30 seconds and then writes `work-finished` to stdout.

## Verify restart recovery

1. Start the detached execution as shown above.
2. While the built-in command is still running, forcibly terminate the project runtime process without a graceful shutdown.
3. Keep the project directory and its runtime store unchanged.
4. Start the project runtime again from the same directory with `NEURON_EXECUTION_DURABILITY=durable`.
5. Wait for the recovered command to finish. The runtime re-dispatches the interrupted invocation from its last committed boundary.

Retrieve the terminal Assembly result using the original execution ID:

```bash
neuron result <instance-id> <execution-id>
neuron result <instance-id> <execution-id> --json
```

A result request before the execution is terminal returns HTTP 409 and the CLI exits non-zero; retry after completion. An unknown execution ID or an instance/execution mismatch returns HTTP 404. The final result should contain `output: "work-finished"` and `success: true`.

## Durability guarantees

- `none`: no durable execution history or restart recovery.
- `history`: execution history is retained, but interrupted work is not resumed after a restart.
- `durable`: unfinished supported executions are recovered by the current store owner after restart.

Durable dispatch is at-least-once, not exactly-once. The command may run again after a crash. Capability implementations with external side effects must use the stable logical operation identity and their own idempotency mechanism. The execution ID is the lookup key for the Assembly result; it is not a substitute for a business idempotency key.
