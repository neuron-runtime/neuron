# `executor-dotnet`

The official **.NET SDK for building Xiron Executors**. Implement a capability as a plain `ExecutorHandler`; the SDK handles protocol negotiation, Unix domain socket setup, readiness signaling, and lifecycle management.

A Executor is a program that exposes the Xiron execution contract: an input map in, an output map (or a controlled error) out.

```mermaid
flowchart LR
    S[Xiron Capability<br/>content.extract] --> C[Executor Contract<br/>runtime.json]
    C --> D[.NET Executor<br/>Handler + ExecutorServer]
    D --> P[Process Runtime<br/>gRPC worker]
```

[.NET 10](https://dotnet.microsoft.com)
[License](../../../LICENSE)

---

## Package

```text
Xiron.Executor  (namespace Xiron.Executor)
```

Requirements:

- .NET SDK 10.0 or newer (`net10.0`)
- The canonical gRPC contract in `shared/protocol/capabilityruntime/v1/executor.proto`, referenced (not copied) by the SDK project

---

## How the SDK hosts a Executor

This SDK implements the **`xiron/executor-v1`** wire protocol only: a long-lived gRPC server on a Unix domain socket, matching the worker model of the Xiron process runtime.

The legacy `xiron/executor-v1-json` stdin/stdout transport is deliberately **not** provided. A Executor built with this SDK must be launched by the process runtime (the runtime injects `XIRON_EXECUTOR_SOCKET`); the SDK fails fast if that contract is missing.

---

## The Handler contract

A Executor is implemented as an `ExecutorHandler` with four callbacks:

| Callback    | When it runs                           | Responsibility                                              |
| ----------- | -------------------------------------- | ----------------------------------------------------------- |
| `Initialize` | Once per process, before anything else | Negotiate protocol version; return features and metadata |
| `Execute`   | Once per execution                     | Run the capability and return the result                    |
| `Health`    | Periodically by the runtime            | Report readiness to accept requests (`null` → always healthy) |
| `Shutdown`  | Before the process terminates          | Release resources gracefully (`null` → terminate immediately) |

```csharp
var handler = new ExecutorHandler
{
    Initialize = (protocol, metadata, ct) => new ValueTask<InitializeResult>(
        new InitializeResult { ProtocolVersion = ExecutorConstants.ProtocolV1 }),
    Execute = (input, context, ct) => new ValueTask<ExecutionResult>(
        new ExecutionResult { Result = input }),
    Health = ct => ValueTask.CompletedTask,
    Shutdown = ct => ValueTask.CompletedTask,
};

return await ExecutorServer.RunAsync(handler);
```

`RunAsync` requires both `Initialize` and `Execute`; a handler missing either is rejected at startup.

`InitializeResult` carries the Executor's side of the negotiation:

```csharp
public sealed class InitializeResult
{
    public string ProtocolVersion { get; init; }
    public IReadOnlyList<string> Features { get; init; }
    public IReadOnlyDictionary<string, string> Metadata { get; init; }
}
```

Return the protocol version you support in `ProtocolVersion`. When left empty, the SDK fills in the canonical value (`xiron/executor-v1`), mirroring `packages/executor-sdks/golang`. Declare `ExecutorConstants.SuspendFeature` (`"suspend"`) in `Features` only if the handler can return a suspend outcome.

`Execute` receives the resolved input map plus an `ExecuteContext` (execution id, timeout, correlation id, attempt id, logical operation id, and optional `Resume`) and returns `ExecutionResult` with a result map. Setting `ExecutionResult.Error` records a **controlled failure** — the request still succeeds over the transport, and the runtime surfaces the message as an execution failure, exactly like an error in the Go SDK. Setting `ExecutionResult.Suspend` asks Xiron Engine to record a durable wait instead of completing; see [Suspending and resuming a capability](#suspending-and-resuming-a-capability).

---

## A complete Executor

```csharp
using Xiron.Executor;

var handler = new ExecutorHandler
{
    Initialize = (protocol, metadata, ct) => new ValueTask<InitializeResult>(
        new InitializeResult
        {
            ProtocolVersion = ExecutorConstants.ProtocolV1,
            Metadata = new Dictionary<string, string> { ["capability"] = "content:document-metadata" },
        }),

    Execute = async (input, context, ct) =>
    {
        if (!input.TryGetValue("document", out var raw) || raw is not IReadOnlyDictionary<string, object?> document)
        {
            return new ExecutionResult { Error = "input.document: expected an object" };
        }

        var content = document["content"] as string ?? string.Empty;
        var metadata = ExtractMetadata(content);

        return new ExecutionResult
        {
            Result = new Dictionary<string, object?>
            {
                ["metadata"] = new Dictionary<string, object?>
                {
                    ["title"] = metadata.Title,
                    ["headings"] = metadata.Headings,
                    ["wordCount"] = metadata.WordCount,
                    ["paragraphCount"] = metadata.ParagraphCount,
                },
            },
        };
    },
};

return await ExecutorServer.RunAsync(handler);
```

`RunAsync` blocks until the runtime requests shutdown. It returns exit code `0` after a graceful stop and throws on configuration failures.

> [!TIP]
> Keep the business logic (`ExtractMetadata`) separate from the handler glue. The pure function is unit-testable without the SDK, and the handler stays a thin protocol adapter.

---

## Suspending and resuming a capability

Suspend is an additive, opt-in v1 extension. A handler that needs external input can return an `ExecutionResult` with `Suspend` set instead of a result; Xiron Engine records a durable wait and later invokes the handler again with the same logical operation ID, a new attempt ID, and `ExecuteContext.Resume`. It is not a stackful continuation: reconstruct state from the input and deduplicate on the logical operation ID together with the delivery ID — the client-supplied idempotency key — never on the attempt ID, which is new on every resume or retry.

```csharp
using Xiron.Executor;

var handler = new ExecutorHandler
{
    Initialize = (protocol, metadata, ct) => new ValueTask<InitializeResult>(
        new InitializeResult
        {
            Features = new[] { ExecutorConstants.SuspendFeature },
        }),

    Execute = (input, context, ct) =>
    {
        if (context.Resume is not null)
        {
            // Reconstruct state from input; dedupe on context.Resume.DeliveryId.
            return new ValueTask<ExecutionResult>(
                new ExecutionResult { Result = new Dictionary<string, object?> { ["resumed"] = true } });
        }

        return new ValueTask<ExecutionResult>(
            new ExecutionResult
            {
                Suspend = new SuspendOutcome
                {
                    WaitType = ExecutorConstants.WaitTypeSignal,
                    ExpectedSignal = "approval",
                    CorrelationKey = context.LogicalOperationId,
                },
            });
    },
};

return await ExecutorServer.RunAsync(handler);
```

Rules enforced by the SDK:

- `WaitType` must be `ExecutorConstants.WaitTypeSignal` or `ExecutorConstants.WaitTypeTimer`. A signal wait requires `ExpectedSignal`; a timer wait requires `DeadlineUnixMs > 0`.
- `Result` must be empty and `Error` unset when `Suspend` is set.
- `Initialize` must advertise `ExecutorConstants.SuspendFeature`; otherwise the SDK returns an explicit `unsupported_suspend_outcome` error rather than an empty success.
- `context.Resume` carries `Cause`, `SignalName`, `DeliveryId`, and `Payload`. Causes are `signal`, `timer`, and the engine-owned `deadline`.
- This SDK implements only the gRPC process transport; there is no JSON/WASM suspend path here.

Handlers that never set `Suspend` keep the original wire behavior; absent fields preserve the pre-extension protocol.

---

## Transport and environment

The SDK reads its transport contract from the environment injected by the Xiron process runtime:

| Variable                   | When set / meaning                                                                                   |
| -------------------------- | ---------------------------------------------------------------------------------------------------- |
| `XIRON_EXECUTOR_SOCKET`   | Path of the Unix domain socket where the gRPC server must listen. **Required.**                      |
| `XIRON_EXECUTOR_READY`    | Path of a file to create once the server is accepting connections (the launcher waits for this file) |
| `XIRON_EXECUTOR_PROTOCOL` | The protocol the runtime expects; the SDK verifies it matches `xiron/executor-v1`              |
| `XIRON_EXECUTOR_TYPE`     | The logical Executor type, e.g. `content:document-metadata` (informational)                |
| `XIRON_EXECUTOR_VERSION`  | The resolved Executor version (informational)                                             |

The SDK cleans up a stale socket file from a crashed process before listening, so a restart never fails because an old socket file is still present.

---

## Data conversion

Inputs and outputs are dynamic maps (`IReadOnlyDictionary<string, object?>`). The SDK converts them to and from the protobuf `Value` type used on the gRPC transport, mirroring `packages/executor-sdks/golang/values.go`:

| C# type                                                              | Preserved as      |
| -------------------------------------------------------------------- | ----------------- |
| `null`, `bool`                                                        | `null`, `boolean` |
| `sbyte`, `byte`, `short`, `ushort`, `int`, `uint`, `long`, `ulong`, `float`, `double` | numbers           |
| `string`, `byte[]`                                                    | string            |
| `DateTime`, `DateTimeOffset`                                          | RFC 3339 string   |
| `IReadOnlyDictionary<string, object?>`, `IDictionary<string, object?>`, other sequences of values | recursively       |
| anything else                                                         | string rendering  |

On the way back, numeric protobuf values that are whole numbers are returned as `long`; fractional values return as `double`.

---

## Capability runtimes are language-independent

> [!IMPORTANT]
> A Executor is a runtime implementation of a Capability contract. It is **not** required to be written in .NET, nor compiled to WASM. `executor-dotnet` is one implementation SDK; `executor-go` is another; any language with gRPC support can implement `xiron/executor-v1`.

Xiron ships executor SDKs for Go and .NET only; there is no TypeScript executor SDK.

The gRPC contract lives once in `shared/protocol/capabilityruntime/v1/executor.proto`. This SDK references that file via `Grpc.Tools` — it is never copied, so the wire contract has a single source of truth.

> [!NOTE]
> Validation performed for this SDK: `dotnet test packages/executor-sdks/dotnet/Xiron.Executor.slnx --no-restore` passed 38 tests (`net10.0`). No .NET-specific end-to-end conformance against a running Xiron Engine host, timer poll, or restart scenario has been run; the SDK tests cover protocol mapping and validation only.

---

## Reference

| Resource           | Path                                                     |
| ------------------ | -------------------------------------------------------- |
| Implementation     | `packages/executor-sdks/dotnet/`                              |
| Go SDK (parity)    | [packages/executor-sdks/golang](../../../packages/executor-sdks/golang/README.md) |
| gRPC schema        | `shared/protocol/capabilityruntime/v1/executor.proto`  |
| Contract types     | `shared/types/capabilityruntime`                                  |
| Process runtime    | [docs/ARCHITECTURE.md](../../../docs/ARCHITECTURE.md#the-process-provider) |
| Capability runtime model | [docs/MODULES.md](../../../docs/MODULES.md)            |

## License

MIT — see the repository `[LICENSE](../../../LICENSE)` for terms.
