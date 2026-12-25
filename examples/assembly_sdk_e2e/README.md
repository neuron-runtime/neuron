# TypeScript Assembly SDK + local Runtime E2E

This test project declares three independent Assemblies using only the current
TypeScript Assembly SDK source in this repository. Its dependency is
`@xiron/sdk: workspace:*`, linked to
`../../packages/assembly-sdks/typescript`; it does not install the published
npm package. The project deliberately does not configure or contact the GitHub
registry.

- `sdk-local-echo` resolves `example:echo@1.0.0` from the project-local
  executor catalog and executes it through the local process provider
  using the JSON executor protocol.
- `sdk-core-pipeline` exercises typed Assembly and Capability params/results,
  two connected built-in `xiron:core:set` capabilities, binding propagation,
  and result mapping.
- `sdk-durable-work` runs a deliberately long built-in command so the project
  runtime can be killed and restarted while an execution is active.

## Build and basic E2E

From this directory, with Go 1.26.5+, Node.js 24+, and pnpm available:

```bash
pnpm install --frozen-lockfile
pnpm build:local-runtime
pnpm typecheck
xiron build
```

The local runtime build writes
`../executors/catalog/example/echo/1.0.0` and the matching WASI
example from the repository's standard-library-only Go source. `xiron build`
compiles and registers all three TypeScript Assemblies and installs the process
runtime from `executors.localRoots` into the local store.

Start a durable project runtime (durability is deployment configuration, not
Assembly configuration):

```bash
XIRON_EXECUTION_DURABILITY=durable xiron
```

In another terminal, exercise the Assemblies and installed local Capability
Runtime directly:

```bash
xiron run sdk-local-echo --params '{"value":"local-runtime-ok"}'
xiron run sdk-core-pipeline --params '{"orderId":"ord-e2e-1","totalCents":4250}'
xiron run -c example:echo@1.0.0 --params '{"value":"direct-local-runtime-ok"}'
```

The local-echo result must echo the value and report
`runtimeType: example:echo`, version `1.0.0`, and protocol
`xiron/executor-v1-json`. The pipeline result must return the same
`orderId`, `state: recorded`, and `amountCents: 4250`. Direct invocation
verifies the installed local Executor without the Assembly engine.

## Durable restart test

Keep the same project directory and storage location for both runtime starts.

1. Start the runtime with `XIRON_EXECUTION_DURABILITY=durable xiron`.
2. Start the long-running Assembly in detached mode:

   ```bash
   xiron run sdk-durable-work --detach --json --params '{"jobId":"job-durable-1","nullableLabel":null}'
   ```

3. Record the returned `execution_id` and `instance_id`. While its 25-second
   command is running, forcibly kill the Xiron Engine project runtime process and
   its Xiron parent process (`kill -9 <runtime-pid> <xiron-pid>`).
4. Restart the runtime from the same directory with the same durability setting
   and storage location.
5. Retrieve the result using both IDs:
   `xiron result <instance-id> <execution-id> --json`. A request made before
   recovery completes returns HTTP 409; retry after the runtime has resumed the
   work. The terminal result should contain `output: "recovered-once"`,
   `success: true`, and `exitCode: 0`.

`xiron run --detach --json` returns a JSON execution handle containing
`execution_id`, `instance_id`, and `status`; it does not return an Assembly
result because the execution has not completed yet.

Durable dispatch is at-least-once. A command interrupted before committed
completion may be invoked again after restart; this is not exactly-once
side-effect execution. External effects must therefore be idempotent.
