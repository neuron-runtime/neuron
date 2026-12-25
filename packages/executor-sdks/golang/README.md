# `executor-go`

The official **Go SDK for building Neuron capability runtimes**. Implement a capability as a plain Go `Handler`; the SDK handles protocol negotiation, Unix domain socket setup, readiness signaling, and lifecycle management.

A capability runtime is a program that exposes the Neuron execution contract: an input map in, an output map (or a controlled error) out.

```mermaid
flowchart LR
    S[Neuron Capability<br/>content.document-metadata] --> C[Capability Runtime Contract<br/>runtime.json]
    C --> G[Go Capability Runtime<br/>Handler + Serve]
    G --> P[Process Runtime<br/>gRPC worker]
    G --> W[WASM Runtime<br/>JSON over stdio]
```



[Go](https://go.dev)
[License](../../../LICENSE)

---



## Module

```text
github.com/neuron-runtime/neuron/packages/executor-sdks/golang
```

Requirements:

- Go 1.26 or newer
- `google.golang.org/grpc`
- the shared Neuron contract module `github.com/neuron-runtime/neuron/shared`

---



## Success on both runtimes

The same Go source works in both execution modes the Neuron runtime supports, selected automatically at startup from the environment the runtime provides:

- as a **long-lived gRPC worker** speaking `neuron/capability-runtime-v1` over a Unix domain socket, and
- as a **one-shot command** speaking `neuron/capability-runtime-v1-json` on stdin/stdout.

You never select the mode yourself. Write the capability runtime once, declare it once in `runtime.json`, and the same source serves the `process` and `wasm` runtime backends — see [One source, two runtimes](#one-source-two-runtimes).

---



## The scenario: document metadata extraction

Throughout this guide the example is a realistic capability: `content.document-metadata`, which extracts metadata from a markdown document.

Input:

```json
{
  "document": {
    "name": "quarterly-report.md",
    "content": "# Q3 Revenue\n\nRevenue increased by 18%."
  }
}
```

Output:

```json
{
  "metadata": {
    "title": "Q3 Revenue",
    "headings": ["Q3 Revenue"],
    "wordCount": 3,
    "paragraphCount": 1
  }
}
```

This is a production-shaped capability runtime — real input structure, real output structure, structured errors for malformed input. An `echo` handler shows the mechanics; this shows a capability.

---



## The Handler contract

A capability runtime is implemented as an `executor.Handler` with `Initialize`, `Execute`, an optional `ExecuteWithRequest`, `Health`, and `Shutdown` callbacks:


| Callback             | When it runs                           | Responsibility                                                        |
| -------------------- | -------------------------------------- | --------------------------------------------------------------------- |
| `Initialize`         | Once per process, before anything else | Negotiate protocol version; return features and metadata               |
| `Execute`            | Once per execution                     | Run the capability and return the output map (legacy entry point)     |
| `ExecuteWithRequest` | Once per execution, when set           | Supersedes `Execute`; receives resume input and may return a suspend  |
| `Health`             | Periodically by the runtime            | Report readiness to accept requests (`nil` → always healthy)          |
| `Shutdown`           | Before the process terminates          | Release resources gracefully (`nil` → terminate immediately)          |


```go
type Handler struct {
    Initialize         func(ctx context.Context, protocol string, metadata map[string]string) (*InitializeResult, error)
    Execute            func(ctx context.Context, params map[string]any) (map[string]any, error)
    ExecuteWithRequest func(ctx context.Context, req ExecutionRequest) (*ExecutionResult, error)
    Health             func(ctx context.Context) error
    Shutdown           func(ctx context.Context) error
}
```

`Serve` requires `Initialize` and at least one execution callback — `Execute` or `ExecuteWithRequest`; a handler missing `Initialize` or both execution callbacks is rejected at startup. When set, `ExecuteWithRequest` supersedes `Execute`.

`InitializeResult` carries the capability runtime's side of the negotiation:

```go
type InitializeResult struct {
    ProtocolVersion string
    Features        []string
    Metadata        map[string]string
}
```

Return the protocol version you support in `ProtocolVersion`. A known protocol is mirrored back; when left empty, the SDK fills in the canonical value (`neuron/capability-runtime-v1`). The constants live in `shared/types/capabilityruntime`. Declare `v1.SuspendFeature` (`"suspend"`, from `shared/protocol/capabilityruntime/v1`) in `Features` only if the capability can return a suspend outcome.

---



## A complete capability runtime

```go
package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	executor "github.com/neuron-runtime/neuron/packages/executor-sdks/golang"
	shadexec "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// Document is the capability runtime's input contract.
type Document struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Metadata is the capability runtime's output contract.
type Metadata struct {
	Title          string   `json:"title"`
	Headings       []string `json:"headings"`
	WordCount      int      `json:"wordCount"`
	ParagraphCount int      `json:"paragraphCount"`
}

// extractMetadata is the capability itself. It is pure and independent of
// any transport, which makes it trivial to unit-test and reuse.
func extractMetadata(doc Document) Metadata {
	var (
		title    string
		headings []string
		words    int
		paras    int
	)
	for _, line := range strings.Split(doc.Content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			heading := strings.TrimLeft(line, "# ")
			if heading == "" {
				continue
			}
			if title == "" {
				title = heading
			}
			headings = append(headings, heading)
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
			continue
		}
		paras++
		words += len(strings.Fields(line))
	}
	return Metadata{Title: title, Headings: headings, WordCount: words, ParagraphCount: paras}
}

func main() {
	if err := executor.Serve(executor.Handler{
		Initialize: func(ctx context.Context, protocol string, metadata map[string]string) (*executor.InitializeResult, error) {
			return &executor.InitializeResult{
				ProtocolVersion: shadexec.ProtocolV1,
				Metadata: map[string]string{
					"capability": "content.document-metadata",
				},
			}, nil
		},
		Execute: func(ctx context.Context, input map[string]any) (map[string]any, error) {
			raw, ok := input["document"].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("input.document: expected an object")
			}
			name, _ := raw["name"].(string)
			content, _ := raw["content"].(string)

			meta := extractMetadata(Document{Name: name, Content: content})

			return map[string]any{
				"metadata": map[string]any{
					"title":          meta.Title,
					"headings":       meta.Headings,
					"wordCount":      meta.WordCount,
					"paragraphCount": meta.ParagraphCount,
				},
			}, nil
		},
	}); err != nil {
		log.Fatal(err)
	}
}
```

`Serve` blocks until the capability runtime is shut down. It returns `nil` after a graceful stop (or in one-shot JSON mode after one request) and an error otherwise.

> [!TIP]
> Keep the business logic (`extractMetadata`) separate from the handler glue. The pure function is unit-testable without the SDK, and the handler stays a thin protocol adapter.

---

## Suspending and resuming a capability

Suspend is an additive, opt-in v1 extension. A capability that needs external input can return an `ExecutionResult` with `Suspend` set instead of a result; N.O.R.E. records a durable wait and later invokes the capability again with the same logical operation ID, a new attempt ID, and a resume input. It is not a stackful continuation: reconstruct state from `req.Params` and deduplicate on the logical operation ID together with the delivery ID — the client-supplied idempotency key — never on the attempt ID, which is new on every resume or retry.

```go
import (
    "context"
    "log"

    executor "github.com/neuron-runtime/neuron/packages/executor-sdks/golang"
    v1 "github.com/neuron-runtime/neuron/shared/protocol/capabilityruntime/v1"
)

func main() {
    if err := executor.Serve(executor.Handler{
        Initialize: func(ctx context.Context, protocol string, metadata map[string]string) (*executor.InitializeResult, error) {
            return &executor.InitializeResult{Features: []string{v1.SuspendFeature}}, nil
        },
        ExecuteWithRequest: func(ctx context.Context, req executor.ExecutionRequest) (*executor.ExecutionResult, error) {
            if req.Resume != nil {
                // Reconstruct state from req.Params; dedupe on logical operation ID + delivery ID, not the attempt ID.
                return &executor.ExecutionResult{Result: map[string]any{"resumed": true}}, nil
            }
            return &executor.ExecutionResult{Suspend: &executor.SuspendOutcome{
                WaitType:       executor.WaitTypeSignal,
                ExpectedSignal: "approval",
                CorrelationKey: req.LogicalOperationID,
            }}, nil
        },
    }); err != nil {
        log.Fatal(err)
    }
}
```

Rules enforced by the SDK:

- `WaitType` must be `WaitTypeSignal` or `WaitTypeTimer`. A signal wait requires `ExpectedSignal`; a timer wait requires `DeadlineUnixMs > 0`. `deadline` is an engine-internal cause, not an executor wait type.
- `Result` and `Error` must be empty when `Suspend` is set.
- `Initialize` must advertise `v1.SuspendFeature`; otherwise the SDK returns an explicit `unsupported_suspend_outcome` error rather than an empty success.
- `req.Resume` carries `Cause`, `SignalName`, `DeliveryID`, and `Payload`. `Cause` may be `signal`, `timer`, or `deadline`. `req.AttemptID` changes on every resume or retry; `req.LogicalOperationID` is stable across restarts. Deduplicate across attempts on the logical operation ID together with the delivery ID, never on the attempt ID.

Handlers that implement only `Execute` keep the original wire behavior; absent `resume`/`suspend` fields preserve the pre-extension protocol.

> [!NOTE]
> Suspend support in this SDK requires the gRPC process transport. In one-shot stdin/stdout mode (the WASM path), returning a suspend outcome produces `unsupported_suspend_outcome: the stdin/stdout JSON transport cannot carry a suspend outcome`. The N.O.R.E. WASM runtime itself decodes the additive JSON fields, but this SDK's stdio mode does not emit or consume them.

---



## Transport selection

The SDK picks the transport at startup by inspecting the environment it was launched with:
```mermaid
flowchart TD
    A[capability runtime launched by Neuron] --> B{NEURON_CAPABILITY_RUNTIME_SOCKET set?}
    B -->|yes| C[gRPC worker<br/>neuron/capability-runtime-v1]
    C --> D[create readiness file<br/>NEURON_CAPABILITY_RUNTIME_READY]
    D --> F[long-lived worker pool]
    B -->|no| E[one-shot JSON<br/>neuron/capability-runtime-v1-json]
    E --> G[read request on stdin<br/>write response on stdout]
    G --> H[exit after one request]
```





| Variable                          | When set / meaning                                                                                   |
| --------------------------------- | ---------------------------------------------------------------------------------------------------- |
| `NEURON_CAPABILITY_RUNTIME_SOCKET`   | Path of the Unix domain socket. If set, the capability runtime starts a gRPC server listening there  |
| `NEURON_CAPABILITY_RUNTIME_READY`    | Path of a file to create once the server is accepting connections (the launcher waits for this file) |
| `NEURON_CAPABILITY_RUNTIME_PROTOCOL` | The execution protocol the runtime expects (informational; read via `os.Getenv`)                     |
| `NEURON_CAPABILITY_RUNTIME_TYPE`     | The logical capability runtime type, e.g. `content:document-metadata` (informational)                |
| `NEURON_CAPABILITY_RUNTIME_VERSION`  | The resolved capability runtime version (informational)                                             |


Decisions made from this environment:

- If `NEURON_CAPABILITY_RUNTIME_SOCKET` is set, the capability runtime runs as a gRPC worker on the Unix domain socket at that path and signals readiness by creating the file at `NEURON_CAPABILITY_RUNTIME_READY` once the server is accepting connections.
- If it is not set, the capability runtime runs as a one-shot stdin/stdout command: it reads a single JSON request from stdin, writes a single JSON response to stdout, and exits. This is the mode a WASI module (and any legacy command) always uses, since WASI has no socket interface.

The SDK cleans up a stale socket file from a crashed process before listening, so a restart never fails because an old socket file is still present.

---



## Data conversion

Inputs and outputs are dynamic maps (`map[string]any`). The SDK converts them to and from the protobuf `Value` type used on the gRPC transport:


| Go type                                                                   | Preserved as      |
| ------------------------------------------------------------------------- | ----------------- |
| `nil`, `bool`                                                             | `null`, `boolean` |
| `float64`, `float32`, `int`, `int32`, `int64`, `uint`, `uint32`, `uint64` | numbers           |
| `string`, `[]byte`                                                        | string            |
| `time.Time`                                                               | RFC 3339 string   |
| `[]any`, `map[string]any`                                                 | recursively       |
| anything else                                                             | string rendering  |


On the way back, numeric protobuf values that are whole numbers are returned as `int64`; fractional values return as `float64`.

---



## One source, two runtimes

Because the SDK selects its transport from the environment, the same Go source compiles into both runtime backends:

```text
GOOS=$(go env GOOS) GOARCH=$(go env GOARCH) go build -o document-metadata .
GOOS=wasip1 GOARCH=wasm go build -o document-metadata.wasm .
```

Two manifests, one pair of binaries. The process binary declares the gRPC protocol (`neuron/capability-runtime-v1`) under the host's platform key; the WASM module declares the JSON protocol (`neuron/capability-runtime-v1-json`) under the portable `wasm32-wasi` key:

```json
{
  "apiVersion": "neuron/v1",
  "kind": "CapabilityRuntime",
  "metadata": { "name": "content:document-metadata", "version": "1.0.0" },
  "runtime": { "type": "process", "entrypoint": "document-metadata", "protocol": "neuron/capability-runtime-v1" },
  "capabilities": ["document.metadata.extract"],
  "platforms": { "linux-amd64": { "artifact": "document-metadata", "sha256": "..." } }
}
```

```json
{
  "apiVersion": "neuron/v1",
  "kind": "CapabilityRuntime",
  "metadata": { "name": "content:document-metadata", "version": "1.0.0" },
  "runtime": { "type": "wasm", "entrypoint": "document-metadata.wasm", "protocol": "neuron/capability-runtime-v1-json" },
  "capabilities": ["document.metadata.extract"],
  "platforms": { "wasm32-wasi": { "artifact": "document-metadata.wasm" } }
}
```

> [!NOTE]
> `capabilities` describes what the capability runtime *claims* to provide; it is metadata, not permission. Actual permissions are enforced by the runtime at the execution boundary.

To distribute both artifacts as one versioned unit, pack each pair into a canonical capability runtime package archive (`<name>-<version>-capability-runtime.neuron.tar.gz`: `runtime.json` plus the platform artifact at the archive root). Registries prefer the archive over per-platform assets and reconcile the inner manifest at install time.

---



## Smoke-testing locally

You do not need the Neuron runtime to exercise the JSON path. A one-shot capability runtime reads a single `{"input": {...}}` document on stdin and writes `{"output": {...}}` to stdout:

```text
printf '{"input":{"document":{"name":"report.md","content":"# Q3 Revenue\n\nRevenue increased by 18%."}}}' | ./document-metadata
{"output":{"metadata":{"title":"Q3 Revenue","headings":["Q3 Revenue"],"wordCount":3,"paragraphCount":1}}}
```

---



## Capability runtimes are language-independent

> [!IMPORTANT]
> A Capability Runtime is a runtime implementation of a Capability contract. It is **not** required to be written in Go, nor compiled to WASM.
>
> The implementation may be written in Go, .NET, Java, Rust, Python, another language, or authored as a WebAssembly module, whatever speaks the declared protocol. `executor-go` is one implementation SDK for building capability runtimes; it is never a requirement.

Neuron ships executor SDKs for Go and .NET only; there is no TypeScript executor SDK.

The two declared protocols are language-neutral:

- `neuron/capability-runtime-v1` — gRPC: implement `CapabilityRuntimeService` from the proto schema in `shared/protocol/capabilityruntime/v1/capability_runtime.proto` in any language with gRPC support.
- `neuron/capability-runtime-v1-json` — one-shot: read one JSON request from stdin, write one JSON response to stdout, and exit.

---



## Reference


| Resource           | Path                                                     |
| ------------------ | -------------------------------------------------------- |
| Implementation     | `packages/executor-sdks/golang/`                                  |
| gRPC schema        | `shared/protocol/capabilityruntime/v1/capability_runtime.proto`  |
| Contract types     | `shared/types/capabilityruntime`                                  |
| Process runtime    | [docs/ARCHITECTURE.md](../../../docs/ARCHITECTURE.md#the-process-provider) |
| WASM runtime       | [docs/ARCHITECTURE.md](../../../docs/ARCHITECTURE.md#the-wasm-runtime)     |
| Capability runtime model | [docs/MODULES.md](../../../docs/MODULES.md)            |
| Reference capability runtime | `examples/capability-runtimes/echo` (single source, native + WASI) |




## License

MIT — see the repository `[LICENSE](../../../LICENSE)` for terms.


## Installed-generation pin ownership

When N.O.R.E. launches a gRPC worker from an installed capability-runtime
generation, it passes the worker an independent generation-pin descriptor and
the exact type, version, and digest identity. The Go SDK validates that
descriptor and identity during `Serve` startup and retains the handle for the
worker process lifetime. A malformed or mismatched descriptor causes startup
to fail.

This protects the direct worker if the N.O.R.E. manager exits abruptly. It does
not automatically transfer the pin to subprocesses created by a capability
runtime. A descendant that continues accessing installed files after the
worker exits needs its own independently retained pin or guaranteed
termination. Do not treat this worker-level mechanism as process-tree
containment.


## Propagating generation ownership to subprocesses

A worker's pin protects its installed generation while the worker is alive. It
does not automatically protect files used by a subprocess after the worker
exits. When a child process will read or execute files from the same installed
generation, start it with the SDK helper and retain the pin in that child:

```go
cmd := exec.Command(toolPath, args...)
if err := executor.StartCommandWithGenerationPin(cmd); err != nil {
    return err
}
go func() {
    // The child process must call executor.RetainGenerationPin() before
    // opening generation files. Serve performs this automatically.
}()
```

On Unix, the helper passes a duplicate of the held lock descriptor and the
validated lock-file identity. On Windows, it passes the canonical store root
and generation identity so the child acquires an independent shared lock.
The parent closes its transfer handle once the child has started. The
`StartCommandWithGenerationPinContext(ctx, cmd)` variant makes the ownership
handoff cancellable. On Windows it also detects an early child exit immediately
instead of waiting for the full readiness timeout; if the handoff fails after
launch, the helper terminates and reaps the child before returning. The original
`StartCommandWithGenerationPin(cmd)` remains as a background-context wrapper.

For a non-SDK child, implement the same platform-specific retention contract
before accessing generation files; merely inheriting environment variables is
not sufficient. This API transfers generation ownership only. It does not
contain, supervise, or terminate the child process. The caller remains
responsible for process-tree lifecycle and must not release its own pin while
its work is still active.
