# Investigation Report: E-202 — Inventory capability-runtime authoring paths, local runtime catalog, and built-in capability contracts

**Repository**: /home/muhammad/Desktop/neuron  
**Branch**: feature/flagship-example-and-runtime-hardening  
**Thoroughness**: Very thorough  
**Date**: 2026-12-07

---
## (a) Runtime manifest + protocol contract

### Manifest schema (runtime.json)

All runtime manifests conform to the schema defined in
`shared/types/capabilityruntime/manifest.go`. The canonical fields are:

| Field | JSON key | Required? | Description |
|-------|----------|-----------|-------------|
| `apiVersion` | `apiVersion` | Yes | Must be `"neuron/v1"` |
| `kind` | `kind` | Yes | Must be `"CapabilityRuntime"` |
| `metadata.name` | `metadata.name` | Yes | Logical name, e.g. `"example:echo"`; must contain at least one `:` and pass `ValidatePathSegment` |
| `metadata.version` | `metadata.version` | Yes | Version string, e.g. `"1.0.0"`; passes `ValidatePathSegment` |
| `metadata.description` | `metadata.description,omitempty` | No | Human-readable description |
| `runtime.type` | `runtime.type` | Yes | Runtime backend kind: `"process"`, `"wasm"`, `"container"`, `"remote"` |
| `runtime.entrypoint` | `runtime.entrypoint` | Yes | Executable path relative to installed root |
| `runtime.protocol` | `runtime.protocol,omitempty` | No | Wire protocol: `"neuron/capability-runtime-v1"` or `"neuron/capability-runtime-v1-json"` |
| `runtime.maxWorkers` | `runtime.maxWorkers,omitempty` | No | Only meaningful for `"process"` type; 0 = backend default |
| `capabilities` | `capabilities` | Yes | At least one capability name, no duplicates, no empty strings |
| `features` | `features,omitempty` | No | Feature advertisements, e.g. `["suspend"]` |
| `platforms` | `platforms` | Yes (for release) | Map `GOOS-GOARCH` → `{artifact, sha256?}`; `"wasm32-wasi"` for WASM |

**Platform struct** (`shared/types/capabilityruntime/manifest.go:151-158`):

```go
type Platform struct {
    Artifact string `json:"artifact"`       // required: binary file name
    SHA256   string `json:"sha256,omitempty"` // optional but required for release
}
```

### Build archive layout

From `examples/capability-runtimes/build.sh` (lines 85-94):

```bash
# Archive contains runtime.json + platform artifacts at the archive root (no wrapping dir)
tar -C "$echo_dir" -czf "$stage/example-echo-1.0.0-capability-runtime.neuron.tar.gz" runtime.json echo
# → catalog/example/echo/1.0.0/runtime.json + catalog/example/echo/1.0.0/echo
```

Archive naming convention: `<name>-<version>-capability-runtime.neuron.tar.gz`  
(`PackageArchiveName` in `shared/types/capabilityruntime/manifest.go:73-76`)

### gRPC protocol (`neuron/capability-runtime-v1`)

Defined in `shared/protocol/capabilityruntime/v1/capability_runtime.proto`. The service is `CapabilityRuntimeService` with four RPCs:

**Initialize** (lines 45-74)
- Request: `protocol_version` (string), `metadata` (map[string]string)
- Response: `protocol_version` (string), `features` (repeated string), `metadata` (map[string]string)
- Known features: `"concurrent"`, `"streaming"`, `"cancellation"`, `"suspend"`
- `"suspend"` advertises support for the additive suspend/resume extension

**Execute** (lines 76-136)
- Request: `execution_id`, `params` (map[string]*Value), `timeout_ms`, `correlation_id`, `attempt_id`, `logical_operation_id`, `resume` (ResumeInput, optional)
- Response: `result` (map[string]*Value), `error` (string), `metadata` (map[string]string), `suspend` (SuspendOutcome, optional)
- `suspend` only allowed if "suspend" was advertised in Initialize

**Health** (lines 180-197)
- Request: empty
- Response: `ready` (bool), `message` (string), `active_executions` (int32), `max_executions` (int32)

**Shutdown** (lines 199-207)
- Request: `timeout_ms` (int64)
- Response: empty

### stdin/stdout JSON protocol (`neuron/capability-runtime-v1-json`)

Defined in `shared/protocol/capabilityruntime/protocol.go:6-36`. This is the legacy one-shot protocol:

- **Request** (stdin): Single JSON document `{ "params": map[string]any }`
- **Response** (stdout): Single JSON document `{ "result": map[string]any, "error": "optional string" }`
- **Suspend**: NOT supported; returning a suspend outcome over this transport is treated as an explicit error (`stdio.go:39-44`)
- **Environment variables** injected by runtime backend:
  - `NEURON_CAPABILITY_RUNTIME_PROTOCOL`
  - `NEURON_CAPABILITY_RUNTIME_TYPE`
  - `NEURON_CAPABILITY_RUNTIME_VERSION`
- **Host SDK auto-detection** (`capabilityruntime.go:101-111`): `Serve` checks `NEURON_CAPABILITY_RUNTIME_SOCKET`; if set → gRPC mode, otherwise → stdin/stdout JSON mode

### Go SDK Handler interface (`packages/executor-sdks/golang/capabilityruntime.go:49-77`)

```go
type Handler struct {
    Initialize func(ctx context.Context, protocol string, metadata map[string]string) (*InitializeResult, error)
    Execute    func(ctx context.Context, params map[string]any) (map[string]any, error)
    ExecuteWithRequest func(ctx context.Context, req ExecutionRequest) (*ExecutionResult, error)
    Health     func(ctx context.Context) error
    Shutdown   func(ctx context.Context) error
}
```

- `ExecutionRequest` (suspend.go:79-103): `ExecutionID`, `Params`, `TimeoutMs`, `CorrelationID`, `AttemptID`, `LogicalOperationID`, `Resume *ResumeInput`
- `SuspendOutcome` (suspend.go:39-57): `CorrelationKey`, `WaitType` ("signal" or "timer"), `ExpectedSignal` (for signal), `DeadlineUnixMs` (positive for timer), `PayloadSchema`
- `ResumeInput` (suspend.go:60-75): `Cause` ("signal"/"timer"/"deadline"), `SignalName`, `DeliveryID`, `Payload`

### .NET ExecutorHandler interface (`packages/executor-sdks/dotnet/src/Neuron.Executor/ExecutorHandler.cs:8-37`)

```csharp
public sealed class ExecutorHandler
{
    public Func<string, IReadOnlyDictionary<string, string>, CancellationToken, ValueTask<InitializeResult>>? Initialize { get; set; }
    public Func<IReadOnlyDictionary<string, object?>, ExecuteContext, CancellationToken, ValueTask<ExecutionResult>>? Execute { get; set; }
    public Func<CancellationToken, ValueTask>? Health { get; set; }
    public Func<CancellationToken, ValueTask>? Shutdown { get; set; }
}
```

- `ExecuteContext` (ExecuteContext.cs:1-41): `ExecutionId`, `TimeoutMs`, `CorrelationId`, `AttemptId`, `LogicalOperationId`, `Resume`
- `InitializeResult` (InitializeResult.cs:1-25): `ProtocolVersion`, `Features`, `Metadata`
- `ExecutionResult` (ExecutionResult.cs:1-32): `Result`, `Error`, `Suspend`

---
## (b) Local registry discovery / packaging rules

### Catalog layout (from `examples/capability-runtimes/build.sh`)

```
catalog/
  example/
    echo/1.0.0/       → runtime.json + echo binary
    echo-wasm/1.0.0/  → runtime.json + echo.wasm (WASI module)
```

Each version directory contains:
- `runtime.json` — the validated manifest
- Platform artifact(s): native binary or WASM module

### Package archive format

From `build.sh` lines 85-94:

```bash
stage="$(mktemp -d)"
tar -C "$echo_dir" -czf "$stage/example-echo-1.0.0-capability-runtime.neuron.tar.gz" runtime.json echo
mv "$stage/example-echo-1.0.0-capability-runtime.neuron.tar.gz" "$echo_dir/"
```

- Files placed at archive root (no wrapping directory like `example-echo-1.0.0/`)
- Archive is immutable; re-run build.sh to rebuild after source changes

### Registry discovery rules

1. **Scanning**: The CLI scans local catalog directories for `runtime.json` files (via `application/capabilityruntime/registry.go` and `resolver.go` — inference from package structure)

2. **Validation**: Each manifest is validated via `ParseManifest` → `Validate()` (manifest.go:209-277):
   - apiVersion, kind, metadata.name, metadata.version checks
   - runtime.type must be known kind
   - runtime.entrypoint must be valid relative path
   - At least one capability, no duplicates
   - Platform artifact + optional sha256 per declared platform
   - SHA256 syntax: 64 hex chars, optional "sha256:" prefix

3. **Installation**: Atomic extract + write `install.json` record (installed_record.go). The installer strips authoring-time `build` and `artifact` hints via `Sanitized()` (model.go:340-355), so installed manifests carry only: type, protocol, entrypoint, capabilities, features, platforms (with checksums).

4. **Platform selection**: `PlatformForRuntime()` (model.go:93-98) returns `"wasm32-wasi"` for WASM runtimes; all other types use `HostPlatform()` = `GOOS-GOARCH`.

### Validation failure modes (manifest.go:209-277)

- Missing required fields → `ErrManifestInvalid`
- Invalid apiVersion/kind → specific error messages
- Invalid name format → `ParseType` error
- Invalid version → `ValidatePathSegment` error
- Unknown runtime.type → error listing known kinds
- Missing entrypoint → error
- Invalid entrypoint path → `validateRelativePath` error
- Empty/duplicate capabilities → error
- Platform artifact missing → error
- Invalid sha256 → error (syntax check only; actual verification at install time)
- Release-only: no `build`/`artifact` hints, all checksums present, platform matrix matches runtime kind

---
## (c) Executor SDK options and CI feasibility

### Go SDK (`packages/executor-sdks/golang`)

**Transports** (capabilityruntime.go:23-32):
- **gRPC over Unix domain socket**: when `NEURON_CAPABILITY_RUNTIME_SOCKET` is set → long-lived worker mode
- **stdin/stdout JSON**: when socket NOT set → one-shot mode (used by WASM and legacy process runtimes)

**Key advantage**: Same binary works in both modes; transport auto-detected from environment.

**Public API**: `capabilityruntime.Serve(Handler{...})` (capabilityruntime.go:101-111)

**Build dependencies**: Go only, stdlib-only. The echo example (`examples/capability-runtimes/echo/main.go`) imports nothing but `encoding/json`, `fmt`, `io`, `os` — no cgo, no external dependencies.

**CI feasibility**: ✅ **Excellent**
- `GOWORK=off` enables independent offline builds (build.sh line 24)
- No network required at test time
- Single binary output
- Works on any CI image with Go installed

### .NET SDK (`packages/executor-sdks/dotnet`)

**Transports**: gRPC over Unix domain socket ONLY (ExecutorServer.cs:18-21 deliberately does NOT provide stdin/stdout JSON)

**Requirements**:
- `NEURON_CAPABILITY_RUNTIME_SOCKET` must be set
- `NEURON_CAPABILITY_RUNTIME_READY` file must be created after gRPC server starts accepting connections
- Protocol must be `"neuron/capability-runtime-v1"` (constants.cs:39-51)
- .NET 8+ SDK required

**Public API**: `ExecutorHandler` with Initialize/Execute/Health/Shutdown callbacks (ExecutorHandler.cs:15-37)

**Build**: Requires `dotnet` CLI, `.NET` SDK. The SDK is built and tested within the repo (obj/ and bin/ directories contain compiled assemblies), but a fresh CI environment needs .NET SDK installed.

**CI feasibility**: ⚠️ **Moderate**
- Requires .NET toolchain installation on CI agents
- Needs `dotnet restore`/`dotnet build` steps
- gRPC-only; stdin/stdout JSON not supported

### Plain Go stdio JSON (no SDK)

**Transports**: stdin/stdout JSON only

**Requirements**:
- Read single JSON from stdin: `{ "params": ... }`
- Write single JSON to stdout: `{ "result": ..., "error": ... }` (or error only)
- Handle `NEURON_CAPABILITY_RUNTIME_*` environment vars

**Build**: Go only, stdlib-only. Demonstrated by `examples/capability-runtimes/echo/main.go` — zero external dependencies.

**CI feasibility**: ✅ **Excellent** — same as Go SDK without the gRPC dependency

### TypeScript Assembly SDK (`packages/assembly-sdks/typescript`)

- **Purpose**: Authoring assemblies and capabilities, NOT implementing runtimes
- **Features**: `CapabilityDefinition`, `paramsSchema`, `resultSchema`, `runtime()`, `toManifest()`
- **Does not**: Implement a capability runtime binary or transport
- **CI feasibility**: ✅ Excellent for assembly authoring

### Recommended runtime authoring path for CI-safe flagship example

**Choose: Plain Go stdio JSON runtime**

**Rationale**:
1. **No external toolchain beyond Go** — Go is ubiquitously available on CI images
2. **Offline builds** — `GOWORK=off` enables self-contained builds (as demonstrated by build.sh)
3. **No network at test time** — stdio JSON protocol does not require gRPC sockets or registries
4. **Single binary** — easy to package, catalog, and install
5. **Proven pattern** — the existing echo example demonstrates the complete pattern
6. **CI-friendly** — `go build -o myruntime .` works in any environment with Go

**Implementation minimal example** (see section e for full details):

```go
// main.go — minimal capability runtime speaking stdio JSON protocol
package main

import (
    "encoding/json"
    "fmt"
    "io"
    "os"
)

// ... (full implementation as described in section e)
```

**Manifest** (runtime.json):
```json
{
  "apiVersion": "neuron/v1",
  "kind": "CapabilityRuntime",
  "metadata": {
    "name": "example:my-runtime",
    "version": "1.0.0",
    "description": "My custom capability runtime"
  },
  "runtime": {
    "type": "process",
    "entrypoint": "my-runtime",
    "protocol": "neuron/capability-runtime-v1-json"
  },
  "capabilities": ["example:my-runtime"],
  "platforms": {
    "linux-amd64": {
      "artifact": "my-runtime",
      "sha256": "sha256:abc123..."
    }
  }
}
```

**Packaging workflow** (adapted from build.sh):
```bash
# 1. Build binary
export GOWORK=off
go build -C ./src -o my-runtime .

# 2. Create catalog directory
mkdir -p catalog/example/my-runtime/1.0.0

# 3. Place binary + generate runtime.json with sha256
cp my-runtime catalog/example/my-runtime/1.0.0/
# Or: run build.sh pattern to generate runtime.json

# 4. Build archive
cd catalog/example/my-runtime/1.0.0
tar -czf ../my-runtime-1.0.0-capability-runtime.neuron.tar.gz runtime.json my-runtime
```

---
## (d) Built-in contracts table

| Capability | Input parameters | Key result fields | Sandboxing / policy | Timeouts | Suspend |
|---|---|---|---|---|---|
| **neuron:core:set** | configs + params (params override) | merged map (all values except "format") | none | none | no |
| **neuron:core:command** | `command` (required), `args`, `timeout`, `failOnNonZeroExit`, `format`, `maxOutputBytes`, `cwd`, `env` | `{stdout, stderr, exit_code, success, timed_out, duration_ms, *_truncated}` | Roots-confined working dir; AllowedExecutables allowlist; env inherits limited vars (PATH, HOME, LANG, LC_ALL, TZ, TMPDIR) | policy.Timeout() ceiling (default 60s); capability can request shorter | no |
| **neuron:core:filesystem** | `operation` (read/list/stat), `path`, `recursive`, `format` | `{path, content/size, entries, exists, type, modified}` | Roots-confined (project root + filesystem roots); symlinks followed but must stay within roots | policy ceiling (default 60s); MaxFileReadBytes (8 MiB), MaxDirectoryEntries (1000) | no |
| **neuron:core:http** | `url` (required), `method`, `query`, `headers`, `contentType`, `body`, `format`, `followRedirects`, `retry`, `auth` | `{status_code, headers, body (parsed JSON or text), content_type, duration_ms}` | AllowedHTTPHosts (empty → refuses loopback/private/multicast); AllowPrivateNetworks carried through (not a limit) | policy.Timeout() ceiling (default 60s); MaxHTTPRequestBodyBytes (1 MiB), MaxHTTPResponseBytes (8 MiB) | no |

### Detailed built-in parameter contracts

**neuron:core:command** (command.go:75-216):
- `command` (required string) — program to execute
- `args` (string[], optional) — program arguments
- `timeout` (duration, optional) — bounded by policy ceiling; must be positive; requested > ceiling is an error
- `failOnNonZeroExit` (bool, optional, default true) — if true, non-zero exit codes cause failure
- `format` (optional, default "text") — "json" or "text" output representation
- `maxOutputBytes` (int, optional, default 0 → policy max) — per-stream output retention limit
- `cwd` (optional string) — working directory; resolved against roots, must be within permitted roots
- `env` (map[string]string, optional) — environment variables; inherited vars (PATH, HOME, etc.) come first, then requested vars override

**neuron:core:filesystem** (filesystem.go:63-94):
- `operation` (required string) — "read", "list", or "stat" (case-insensitive)
- `path` (required string) — path to act upon; resolved against roots, must be within permitted reach
- `recursive` (bool, optional, default false) — for "list" operation
- `format` (optional, default "json") — "json" or "text" output representation

**neuron:core:http** (http.go:68-100):
- `url` (required string) — http/https URL (validated: scheme must be http/https, host must be present)
- `query` (map[string]string, optional) — query parameters appended to URL
- `method` (string, optional, default "GET") — GET, POST, PUT, DELETE, HEAD, OPTIONS
- `headers` (map[string]string, optional) — request headers
- `contentType` (string, optional, default "application/json")
- `body` (optional any) — request body; if present, must be ≤ MaxHTTPRequestBodyBytes
- `format` (optional, default "json") — "json" parses response body as JSON; "text" returns raw string
- `followRedirects` (bool, optional, default false)
- `retry` (optional nested object) — { attempts, backoff, methods }
- `auth` (nested object) — { type: "bearer"/"basic"/"apiKey", token/username/password/name/value }

---
## (e) Recommended runtime authoring path for CI-safe flagship example

### Path: Plain Go stdio JSON runtime

**Why this path is most reliable for CI**:
- ✅ Go toolchain only — no .NET, no Python, no Rust toolchain needed on CI
- ✅ `GOWORK=off` enables fully offline, independent builds (build.sh line 24)
- ✅ Stdio JSON protocol — no gRPC socket, no registry, no network needed at test time
- ✅ Single binary output — trivial to catalog, install, and distribute
- ✅ The existing `examples/capability-runtimes/echo/` demonstrates the complete pattern
- ✅ Zero external dependencies — only stdlib (`encoding/json`, `fmt`, `io`, `os`)
- ✅ Works on any Linux/macOS/Windows CI agent with Go installed

### Implementation

**1. Runtime source** (`main.go`):

```go
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Request is the stdin payload for the JSON protocol.
type Request struct {
	Params map[string]any `json:"params"`
}

// Response is the stdout payload.
type Response struct {
	Result map[string]any `json:"result"`
	Error  string         `json:"error,omitempty"`
}

func main() {
	req, err := readRequest()
	if err != nil {
		writeError(fmt.Sprintf("invalid request: %v", err))
		os.Exit(1)
	}

	// Controlled failure via params: {"params": {"error": "message"}}.
	if msg, ok := req.Params["error"].(string); ok && msg != "" {
		writeResponse(Response{Result: map[string]any{}, Error: msg})
		return
	}

	out := map[string]any{
		"params":   req.Params,
		"type":     os.Getenv("NEURON_CAPABILITY_RUNTIME_TYPE"),
		"version":  os.Getenv("NEURON_CAPABILITY_RUNTIME_VERSION"),
	}
	if value, ok := req.Params["value"]; ok {
		out["value"] = value
	}

	writeResponse(Response{Result: out})
}

func readRequest() (Request, error) {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return Request{}, err
	}
	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		return Request{}, err
	}
	return req, nil
}

func writeResponse(resp Response) error {
	return json.NewEncoder(os.Stdout).Encode(resp)
}

func writeError(message string) {
	_ = writeResponse(Response{Result: map[string]any{}, Error: message})
}
```

**2. Manifest** (`runtime.json` — generated by build.sh pattern or manually):

```json
{
  "apiVersion": "neuron/v1",
  "kind": "CapabilityRuntime",
  "metadata": {
    "name": "example:my-runtime",
    "version": "1.0.0",
    "description": "My custom capability runtime"
  },
  "runtime": {
    "type": "process",
    "entrypoint": "my-runtime",
    "protocol": "neuron/capability-runtime-v1-json"
  },
  "capabilities": ["example:my-runtime"],
  "platforms": {
    "linux-amd64": {
      "artifact": "my-runtime",
      "sha256": "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
    }
  }
}
```

**3. Packaging workflow** (from build.sh, adapted):

```bash
#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SRC="$ROOT/src"           # source directory containing main.go
VERSION="1.0.0"
CATALOG="$ROOT/catalog"

export GOWORK=off

mkdir -p "$CATALOG/example/my-runtime/$VERSION"

GOOS="$(go env GOOS)"
GOARCH="$(go env GOARCH)"

# Build native binary
go build -C "$SRC" -o "$CATALOG/example/my-runtime/$VERSION/my-runtime .

# Generate runtime.json with sha256
process_sha256="sha256:$(sha256sum "$CATALOG/example/my-runtime/$VERSION/my-runtime" | awk '{print $1}')"

cat > "$CATALOG/example/my-runtime/$VERSION/runtime.json" <<EOF
{
  "apiVersion": "neuron/v1",
  "kind": "CapabilityRuntime",
  "metadata": {
    "name": "example:my-runtime",
    "version": "$VERSION",
    "description": "My custom capability runtime"
  },
  "runtime": { "type": "process", "entrypoint": "my-runtime", "protocol": "neuron/capability-runtime-v1-json" },
  "capabilities": ["example:my-runtime"],
  "platforms": { "linux-amd64": { "artifact": "my-runtime", "sha256": "$process_sha256" } }
}
EOF

# Build archive
stage="$(mktemp -d)"
rm -f "$CATALOG/example/my-runtime/$VERSION/example-my-runtime-1.0.0-capability-runtime.neuron.tar.gz"
tar -C "$CATALOG/example/my-runtime/$VERSION" -czf "$stage/example-my-runtime-1.0.0-capability-runtime.neuron.tar.gz" runtime.json my-runtime
mv "$stage/example-my-runtime-1.0.0-capability-runtime.neuron.tar.gz" "$CATALOG/example/my-runtime/$VERSION/"

echo "Built capability runtime into $CATALOG"
```

**4. Catalog consumption**

The catalog can be consumed via `neuron add` or `neuron build`. The local registry scans `catalog/` directories, validates manifests, and makes runtimes available for assembly composition.

### Alternative: Go SDK with gRPC

If gRPC long-lived workers are needed, the Go SDK provides the same binary in both modes. Authors can implement the `capabilityruntime.Handler` interface and `capabilityruntime.Serve()` will auto-detect the transport. This requires:

- `NEURON_CAPABILITY_RUNTIME_SOCKET` env var set for gRPC mode
- `NEURON_CAPABILITY_RUNTIME_READY` file creation
- gRPC protobuf contract adherence (same SDK handles it)

However, for a **CI-safe flagship example** with no network dependency, the stdio JSON path is simpler and more portable.

### TypeScript assembly authoring

If the goal is to author assemblies (not runtimes), the TypeScript SDK at `packages/assembly-sdks/typescript/` provides full capability composition, params/result schemas, and manifest generation. This is separate from runtime implementation.

---
## (f) Gaps / risks

### Gaps

1. **No .NET capability-runtime template for stdin/stdout JSON** — `neuron new capability-runtime` only supports Go language target. Authors wanting .NET runtimes must manually implement the stdio JSON protocol or use gRPC with the .NET SDK.

2. **No WASM scaffold/template** — No `neuron new capability-runtime --lang go --wasm` scaffold exists. WASM runtimes must be authored by cross-compiling Go: `GOOS=wasip1 GOARCH=wasm go build`, as demonstrated by the echo example.

3. **Suspend/resume over stdio JSON not supported** — The legacy JSON transport explicitly reports suspend as an error (`stdio.go:39-44`). Authors needing suspend/resume must use gRPC mode.

4. **No public local-registry API** — No programmatic API for listing/searching local capability runtimes beyond what `neuron add`/`neuron build` CLI commands provide.

5. **Authoring-time hints stripped at install** — The `build` and `artifact` fields in runtime.json are stripped via `Sanitized()` when installed, meaning local dev workflows (with build commands) differ from released package workflows. Authors must ensure artifacts are prebuilt.

6. **No container runtime implementation** — `runtime.type` includes "container" in the known kinds, but no scaffold or Docker-based implementation exists yet.

7. **No multi-platform build scaffold** — Authors must manually build binaries for each target platform or use WASM portability. No `neuron new` template generates multi-platform catalog layouts.

8. **Checksum verification at install time** — While `validChecksum()` only checks syntax (64 hex chars), actual artifact verification happens at install. Mistmatch between declared sha256 and actual binary causes install failure.

### Risks

1. **SHA256 checksum drift** — If binaries are rebuilt without re-generating the catalog (or regenerating runtime.json), checksums become stale. The build.sh script handles this, but manual authoring could forget to update checksums, causing `VerifySHA256` failures at install time.

2. **Platform specificity** — The `linux-amd64` platform key ties the runtime to that host's GOOS-GOARCH. For portability across architectures, authors must either:
   - Build binaries for each target platform
   - Use WASM (`wasm32-wasi` key) for portable execution
   - Accept host-specific limitation for CI-local examples

3. **Protocol version mismatch** — Manifest declares protocol but the runtime must actually speak it. The stdio JSON protocol has subtle differences from gRPC (e.g., suspend handling as error vs. valid response). Authors must ensure their runtime implementation matches the declared protocol.

4. **Environment variable leakage** — The runtime backend injects `NEURON_CAPABILITY_RUNTIME_*` env vars. Runtimes must handle missing vars gracefully; assuming presence could cause runtime failures in different N.O.R.E. versions or configurations.

5. **Working directory escapes** — Even with roots-based sandboxing (paths package), incorrect policy configuration could allow custom runtimes to escape project boundaries. Authors building custom runtimes that touch the filesystem must implement their own reach confinement, or rely on N.O.R.E.'s policy enforcement at a higher layer.

6. **Dependency on go.work/go.mod** — The workspace configuration (`go.work`) affects builds. The `GOWORK=off` environment variable (build.sh line 24) is required for standalone offline builds. Authors unfamiliar with Go workspaces may encounter build errors when moving runtimes between environments.

7. **Checksum format ambiguity** — `validChecksum()` accepts bare hex or `"sha256:"` prefixed values. Inconsistent formatting across manifests could cause validation errors if the prefixed form is expected but bare hex provided, or vice versa.

8. **Archive layout drift** — The canonical archive layout (runtime.json + artifacts at root, no wrapping dir) is enforced by `ExtractTarGz` (archive.go:14-25). If authors produce archives with different structures (e.g., wrapping directory), the installer will fail with `ErrManifestInvalid`.

### Summary recommendation

For a **flagship example project** demonstrating multiple assemblies, built-in capabilities, and 2-3 local capability runtimes with CI safety:

**Primary path**: Author 2-3 Go stdio JSON runtimes (following the echo pattern), each with:
- `runtime.type: "process"`
- `runtime.protocol: "neuron/capability-runtime-v1-json"`
- Prebuilt binaries in the local catalog
- Validated sha256 checksums in runtime.json

**Secondary path (if gRPC needed)**: Use the Go SDK `capabilityruntime.Serve()` which auto-detects transport, but accept that CI will need the `NEURON_CAPABILITY_RUNTIME_SOCKET` environment var set and a ready file mechanism.

**Avoid**: .NET runtimes (requires .NET SDK), container runtimes (not implemented), or any runtime requiring network access at test time.

**CI workflow**:
1. `go build -o <binary> .` for each runtime (with `GOWORK=off`)
2. `./build.sh`-style catalog generation with sha256 checksums
3. `neuron add` / `neuron build` to register runtimes
4. Assembly composition using `Capability("runtime-name")` with params/result schemas
5. `neuron` to build and start the project runtime

All steps are network-independent after the initial repo checkout.