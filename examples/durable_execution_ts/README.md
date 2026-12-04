# Durable execution example

This example separates assembly authoring from runtime durability policy. The
TypeScript SDK emits an ordinary assembly manifest; the runtime's deployment
configuration determines whether execution history is retained or unfinished
work is resumed after a restart. It uses only the built-in `set` and `command`
runtimes. The command runs Node for 30 seconds so there is time to terminate the
runtime and observe recovery.

## Build

From this directory:

\`\`\`bash
pnpm install
pnpm typecheck
neuron build
\`\`\`

## Run with durable recovery enabled

Set the mode on the project runtime, not in the assembly:

\`\`\`bash
export NEURON_EXECUTION_DURABILITY=durable
neuron
\`\`\`

In another terminal, start the assembly without waiting for its terminal result:

\`\`\`bash
neuron run --detach --json --params '{"jobId":"job-42","nullableLabel":null}'
\`\`\`

The response contains an \`execution_id\`. Retrieve the terminal Assembly result
by that ID:

\`\`\`bash
neuron result <execution-id>
neuron result <execution-id> --json
\`\`\`

A result request made before the execution is terminal returns HTTP 409 and the
CLI exits non-zero. Retry the same result command after completion. An unknown
execution ID returns HTTP 404. The final result should contain `output` equal to
`work-finished` and `success` equal to `true`.

## Durability guarantees

- \`none\`: no durable execution history or restart recovery.
- \`history\`: execution history is retained, but interrupted work is not
  resumed after a restart.
- \`durable\`: unfinished supported executions are recovered by the current
  store owner after restart.

Durability does not make external side effects exactly-once. Capability
implementations should use the stable logical operation identity and their own
idempotency mechanism when retrying side effects. The execution ID is the
lookup key for the Assembly result; it is not a substitute for a business
idempotency key.
