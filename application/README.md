# Xiron Command Line Reference

The `xiron` CLI is the single user-facing interface to Xiron: author projects, build and register assemblies, manage executors and providers, and execute assemblies.

The CLI runs the Xiron runtime as needed. There is no global background daemon to manage in the normal workflow: each project has its own runtime endpoint (loopback TCP by default, `runtime.host` / `runtime.port` in the project config), and the CLI discovers it through the project's `.xiron/` state (for example `.xiron/runtime/`). You run commands; the runtime lifecycle follows the project.

Everything in the [command reference](#command-reference) is generated from the actual command definitions in this module (`application/cmd/xiron` and `application/internal/cli`), so it stays accurate as long as it is kept in sync with the code.

```mermaid
sequenceDiagram
    participant U as User
    participant C as xiron CLI
    participant R as Project runtime (loopback TCP)

    U->>C: xiron
    C->>C: build project → canonical manifest
    C->>C: compile → resolve modules → freeze versions
    C->>R: start temporary runtime for registration
    C->>R: register compiled assembly + frozen executors
    R-->>C: assembly key
    C->>C: stop temporary registration runtime
    C->>R: start foreground project runtime

    U->>C: xiron run --params '{...}'
    C->>R: synchronous run request (discovered endpoint)
    R-->>C: Assembly result
    C-->>U: result on stdout (JSON or text)
```

[Version](https://github.com/xiron-runtime/xiron/releases)
[Go](https://go.dev)
[License](../LICENSE)

---

## Table of Contents

- [Install & Verify](#install--verify)
- [Global Flags](#global-flags)
- [Command Reference](#command-reference)
- [Advanced](#advanced)
- [Configuration Reference](#configuration-reference)
- [Module Resolution](#module-resolution)
- [Building the CLI](#building-the-cli)

## Install & Verify

Xiron is distributed as a single archive containing the `xiron` CLI and the Xiron runtime. You only place `xiron` on your `PATH`.

```bash
xiron version
```

See [docs/INSTALLATION.md](../docs/INSTALLATION.md) for the full installation guide.

## Global Flags

The following flags are available on every `xiron` command.

| Flag                 | Description                                                      |
| -------------------- | ---------------------------------------------------------------- |
| `--config string`    | Project config file (one of `xiron.config.json` / `.yaml` / `.yml`; auto-discovered) |
| `--log-level string` | Logging level (default `"info"`)                                 |
| `-v, --verbose`      | Enable verbose output                                            |
| `--remote string`    | Remote Xiron runtime endpoint (e.g., `https://api.example.com`) |
| `--engine-path string` | Path to the runtime binary                                       |
| `--force`            | Force replacement (clear existing state before the command acts) |
| `-h, --help`         | Help for the command                                             |
| `--version`          | Print the CLI version and exit                                   |

Bare `xiron` is the project's development entry point: it runs the same build and registration pipeline as `xiron build`, then starts the foreground project runtime. Use `xiron build` when you only want to build/register; it does not leave the foreground runtime running.

## Command Reference

### `xiron`

Build and register the current project's Assemblies, then start its foreground runtime.

```bash
xiron
```

This runs the same build pipeline as `xiron build` before starting Xiron Engine Use
`xiron build` alone when you want to build and register without leaving the
foreground runtime running.

### `xiron version`

Print the Xiron CLI version.

```bash
xiron version
xiron --version
```

Both print the same version. The version is injected at build time from the release tag; a development build reports `dev`.

### `xiron init`

Initialize a new Xiron workspace.

```
Usage:
  xiron init [Target] [flags]

Flags:
  -l, --lang string   project authoring language (ts, typescript, yaml, yml) (default "ts")
```

`Target` is the directory to create (relative to the current directory). `xiron init` creates the directory and scaffolds a runnable project: a `xiron.config.json`, and — for the default TypeScript authoring surface — a `package.json` declaring `@xiron/sdk`, a `tsconfig.json`, a starter `assembly.ts`, and the canonical local executor root `xiron/executors/`.

```bash
# Create ./my-assembly as a TypeScript project (default)
xiron init my-assembly

# Create ./my-assembly as a YAML project
xiron init my-assembly --lang yaml
```

The scaffolded config declares the project identity (`name` / `version`, which must match the authored Assembly metadata), the authoring language and entry file, and the loopback runtime endpoint:

```json
{
  "name": "my-assembly",
  "version": "1.0.0",
  "lang": "typescript",
  "entry": "assembly.ts",
  "runtime": {
    "host": "localhost",
    "port": "auto",
    "execution": { "mode": "wait", "timeout": "30m" }
  },
  "executors": { "localRoots": ["./xiron/executors"] },
  "inspector": { "enabled": true, "address": "127.0.0.1:7433" }
}
```

### `xiron build`

Build the current project and register the assembly with the runtime.

```
Usage:
  xiron build [flags]

Flags:
  -l, --lang string   project authoring language (yaml, yml, typescript, ts)
  -r, --root string   project root (defaults to the current directory)
```

`xiron build` runs the full authoring pipeline in one step. The project configuration must declare the Assembly identity (`name` and `version`): the build fails with a clear error when either is missing, or when either disagrees with the authored Assembly metadata.

| Step         | Responsibility                                                                                                                                                                                                                             |
| ------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **Build**    | The project (YAML or TypeScript) is resolved into the canonical `.xiron/manifest.json`                                                                                                                                                    |
| **Compile**  | The canonical manifest is compiled into a runtime assembly representation                                                                                                                                                                   |
| **Resolve**  | External module requirements are resolved through the configured registries, installed into the local store, and the exact versions are frozen into the build record. Built-in modules are skipped — they run in-process inside the Xiron runtime |
| **Register** | The compiled assembly and its frozen module set are registered with the runtime, which persists it and returns an assembly key                                                                                                               |

The CLI records the registration key in `.xiron/register.json` and prints it on success:

```text
order-processing@1.0.0#a1b2c3d4:development
```

```bash
# Build the project in the current directory (language auto-detected)
xiron build

# Force a language and a different project root
xiron build --lang typescript --root ./pipeline

# Replace any previously registered version of this assembly
xiron build --force
```

After the build, `xiron run` executes the registered assembly.

> `xiron register` is a deprecated alias of `xiron build`, hidden from help, kept for existing workflows. It will be removed.

### `xiron run`

Run a Xiron Assembly.

```
Usage:
  xiron run [instance-id|assembly-key] [flags]

Flags:
  -c, --executor string   run a Executor directly: a built-in core runtime (xiron:core:set) or an installed one (name[@version])
      --detach                     Return immediately with execution and instance IDs
      --format string              Output format for the result (json, text) (default "json")
      --json                       Render output as JSON (cannot be combined with --format)
      --params string              JSON params payload for execution (e.g., '{"key":"value"}')
      --params-file string         Path to JSON file with params payload
      --port string                Override local runtime port (default: auto-discover from project)
      --remote string              Remote Xiron runtime endpoint (e.g., http://host:port)
```

`xiron run` is a client of the project runtime. It discovers the project's runtime endpoint (from `.xiron/` state or the project config), sends one execution request, and prints the Assembly result to stdout. By default it waits for a terminal result. With `--detach`, it returns immediately with stable execution and instance IDs; retrieve the terminal result later with `xiron result <execution-id>`. The detached mode does not poll events or wait for completion.

The Assembly is addressed by the `assembly` selector on the request URL, never inside the params payload, so the same command works whether the runtime hosts one Assembly or many. Without an argument, `xiron run` uses the key of the current project build — the one `xiron build` recorded in `.xiron/current.json`. With a target argument it addresses that Assembly instead:

| Target form             | Example                             | Meaning                                  |
| ----------------------- | ----------------------------------- | ---------------------------------------- |
| Instance ID             | `inst_ab12cd`                       | Run the instance with that exact ID      |
| Key, colon form         | `order-processing:1.0.0`            | Run the assembly at that version         |
| Key, at form            | `order-processing@1.0.0`            | Same as the colon form                   |
| Bare name               | `order-processing`                  | Run the key's latest registered version  |

Remaining key segments (`:hash`, `:env`) are preserved as given. Instance IDs (`inst_*`) pass through unchanged; anything else is parsed as an assembly key and normalized to its colon-encoded wire form. When no argument is given and the project is not built, the command stops with a message pointing you at `xiron build`.

```bash
# Run the current project build with no params
xiron run

# Provide params inline
xiron run --params '{"order": {"id": "ord_123", "total": 4250, "currency": "USD"}}'

# Load params from a file
xiron run --params-file ./params.json

# Run the latest registered version of a named assembly
xiron run order-processing

# Emit the Assembly result as text instead of JSON
xiron run --format text

# Start an execution and return its IDs without waiting for completion
xiron run --detach

# Return the detached execution handle as JSON
xiron run --detach --json
```

In synchronous mode, stdout contains only the Assembly result in the selected `--format`; logs, diagnostics, and execution errors go to stderr, and a failed or cancelled execution exits non-zero. `--json` selects JSON output and cannot be combined with an explicitly supplied `--format`. In detached mode, stdout contains the execution ID, instance ID, and current status (or their JSON representation with `--json`); it does not contain the Assembly result.

#### Direct Executor invocation

With `-c` / `--executor`, `xiron run` executes a single Executor instead of an Assembly. Direct invocation needs no project, no build, and no running project runtime:

```bash
# A built-in core runtime, executed in-process by a one-shot local Xiron Engine child
xiron run -c xiron:core:set --params '{"message":"hi"}'

# Legacy bare core names canonicalize to the xiron:core namespace
xiron run -c set --params '{"message":"hi"}'

# An installed executor — exact pin or constraint
xiron run -c example:echo --params '{"message":"hi"}'
xiron run -c example:echo@1.0.0 --params '{"message":"hi"}'
```

Core runtimes (`set`, `ai`, `command`, `delay`, `http`, `log` under `xiron:core:`) are compiled into Xiron Engine and are never installed, so they take no version — `xiron:core:set@1.0.0` is rejected — and resolve without touching the store. Installed artifacts resolve from the machine-global store only and are never fetched or installed implicitly. `--executor` cannot be combined with a target argument, `--remote`, or `--port`; the result prints to stdout in `--format` exactly as Assembly mode does.

Starting an execution (optionally detached) and streaming its events remain advanced API operations. Cancelling a specific execution is also available from the CLI with `xiron instance cancel`, and waiting executions can be inspected with `xiron instance list --status waiting`; see [`xiron instance`](#xiron-instance).

### `xiron result`

Retrieve the resolved Assembly result for a terminal execution within its owning instance. Both IDs are required: an execution ID alone is not an access capability. The command makes one result request; it does not poll or subscribe to execution events. If the execution is still running or waiting, the runtime returns HTTP 409 and the command exits non-zero. Unknown executions and instance mismatches both return 404.

```
Usage:
  xiron result <instance-id> <execution-id> [flags]

Flags:
      --json   Render the complete result response as JSON
```

```bash
# Start detached, then retrieve the result using the returned instance/execution IDs
xiron run --detach --json
xiron result inst_123 exec_123

# Retrieve the complete response as JSON
xiron result inst_123 exec_123 --json
```

Text output prints the terminal status followed by result fields in deterministic key order. A terminal execution failure is printed to stderr and exits non-zero; JSON output includes the complete result response, including its error when present.

### `xiron add`

Resolve and install an external module (executor) into the local store.

```
Usage:
  xiron add [name@version] [flags]
```

`name@version` selects an exact or constrained version (for example `example:echo` or `example:echo@^1.0.0`). Without a version, the best matching version is installed.

```bash
# Install the latest version
xiron add example:echo

# Install a specific version
xiron add example:echo@1.0.0

# Install a version that satisfies a constraint
xiron add example:echo@^1.0.0
```

Installed modules are stored immutably under the executor store directory (`~/.xiron/executors` by default). See [Module Resolution](#module-resolution) and [docs/MODULES.md](../docs/MODULES.md).

### `xiron remove`

Remove an installed external module (executor).

```
Usage:
  xiron remove [name@version] [flags]
```

```bash
xiron remove example:echo@1.0.0
```

### `xiron builtins`

Report the executors Xiron Engine provides without installation.

```
Usage:
  xiron builtins [name] [flags]

Flags:
  -v, --verbose   Include the full descriptions
```

A built-in executor is part of the runtime: it is always available, it is never installed from a registry, and it is the executor an assembly uses when it names none. The command reports the contract of every built-in, or the contract of one built-in when it is named. It needs neither a running runtime nor a project.

```bash
# List the built-in executors
xiron builtins

# The contract of one built-in
xiron builtins http

# The contract with the full descriptions
xiron builtins http --verbose
```

```
xiron:core:command     Runs a local program
xiron:core:filesystem  Reads files and directories
xiron:core:http        Makes an HTTP request
xiron:core:set         Materializes a capability's static value set
```

### `xiron executor`

Inspect executor packages installed in the local store. (Installing or removing a package is done with the top-level `xiron add` and `xiron remove` commands, since those change what a project pins.)

```
Usage:
  xiron executor [flags]
  xiron executor [command]

Available Commands:
  inspect     Inspect an installed executor
  list        List installed executors
```

#### `xiron executor list`

List installed executors.

```
Flags:
  -t, --type string   filter by executor type
```

```bash
# List everything installed
xiron executor list

# Only show executors of one type
xiron executor list --type process
```

#### `xiron executor inspect`

Inspect an installed executor.

```
Usage:
  xiron executor inspect [name@version] [flags]
```

```bash
xiron executor inspect example:echo@1.0.0
```

### `xiron install`

Resolve, verify, and install a provider artifact into the machine-global provider store.

```
Usage:
  xiron install [flags]

Flags:
      --provider string    provider reference: name, name@version, or name@constraint
      --registry strings   registries allowed to satisfy the requirement (default: configured providers.defaultRegistries)
```

`--provider` selects an exact version (`--provider process@1.0.0`) or a constraint (`--provider process@^1.0.0`); without a version, the best available version is chosen. Providers are resolved through the configured registries (`github`, `local`), verified by content digest, and installed immutably into the machine-global provider store (`~/.xiron/providers` by default). The store layout is `<name>/<version>/<digest>/`.

```bash
# Install the latest version
xiron install --provider process

# Install a specific version
xiron install --provider process@1.0.0

# Restrict resolution to one registry
xiron install --provider process@^1.0.0 --registry local
```

```text
installed process@1.0.0 (a1b2c3d4e5f6a7b8, from local)
```

> [!NOTE]
> `xiron install` installs a **provider** — the host that supervises Executor artifacts — not a executor. Executors are installed with `xiron add`. Omitting `--provider` fails with a message pointing you at `xiron add`.

### `xiron provider`

Manage first-party provider artifacts for local development.

```
Usage:
  xiron provider [flags]
  xiron provider [command]

Available Commands:
  build       Bootstrap descriptor-only first-party providers into the store
```

Providers obtained from a registry are installed with `xiron install --provider`. There is no `list`, `inspect`, or `remove` subcommand yet.

#### `xiron provider build`

Bootstrap descriptor-only first-party provider artifacts into the store.

```
Usage:
  xiron provider build [flags]

Flags:
  -o, --out string                override the target provider store root (defaults to providers.storeDir)
      --provider-version string   version assigned to the bootstrapped providers (default "0.1.0")
```

`xiron provider build` builds descriptor-only artifacts for the first-party providers `process` and `wasm` and installs them through the real installer. It performs **no** registry resolution and **no** download, and the artifacts carry no executable payload: each is a valid `provider.runtime.json` identity, so project builds and invocations resolve it exactly like a registry-installed provider. The install record marks every artifact with `source: bootstrap`, so a bootstrap install is never mistaken for a registry install.

```bash
# Install the first-party providers into the default provider store
xiron provider build

# Write them under a specific store root
xiron provider build --out /tmp/xiron-providers

# Assign a specific version
xiron provider build --provider-version 0.1.0
```

```text
bootstrap: process@0.1.0 (a1b2c3d4e5f6a7b8)
bootstrap: wasm@0.1.0 (b8a7f6e5d4c3b2a1)
bootstrap: providers available in /home/user/.xiron/providers
```

Rebuilding over an identical artifact reports `already present` instead of failing or duplicating.

### `xiron completion`

Generate the autocompletion script for your shell (bash, zsh, fish, or powershell).

```bash
# Example: install bash completion
source <(xiron completion bash)
```

## Advanced

The commands in this section are auxiliary. They are not part of the normal build-and-run flow.

### `xiron instance`

Create, list, and manage running assembly instances.

When no explicit `--remote` endpoint or daemon endpoint is configured, these commands use the discovered live project runtime for the current project and adopt the token it published. An explicit `--remote` or authenticated socket-daemon endpoint is still honored. If no live project runtime is found, the command fails with ``no project runtime found; start one with `xiron` in the project directory`` instead of falling back to the build daemon, which would report an empty instance list.

```
Usage:
  xiron instance [flags]
  xiron instance [command]

Available Commands:
  cancel      Cancel a waiting or running execution
  clear       Remove all instances and their executions and events
  list        List instances or executions of a specific instance
  remove      Remove an instance and its executions and events
  signal      Deliver a signal to a waiting execution
```

An instance is a living realization of a registered assembly. `xiron run` creates one implicitly.

#### `xiron instance list`

List instances, or executions of a specific instance.

```
Usage:
  xiron instance list [instance-id] [flags]

Flags:
  -a, --all             List all instances including inactive ones
  -s, --status string   Filter instances/executions by status (e.g., running, waiting, completed)
  -t, --target string   List executions of the instance with the given ID
```

```bash
# List all current instances
xiron instance list

# Show everything, including inactive instances
xiron instance list --all

# Filter by status
xiron instance list --status running

# List executions of one instance
xiron instance list --target <instance-id>

# Show only the waiting executions of one instance, with their wait details
xiron instance list --target <instance-id> --status waiting
```

With `--target`, `--status` filters that instance's executions by status; the value is passed to the runtime unchanged. `waiting` is the useful filter for suspended executions: in addition to the executions table, the command prints a `Waits:` table with one row per parked capability, showing the execution and capability IDs, wait type, expected signal, correlation key, reason, and deadline. Empty fields and a missing deadline render as `-`. If nothing matches, the command prints `No <status> executions found for instance <instance-id>` (or `No executions found for instance <instance-id>` without a status filter).

`--all` and `--status` are mutually exclusive, and naming the instance both positionally and with `--target` is an error.

#### `xiron instance signal`

Deliver a signal to a waiting execution. The first argument is the execution ID (the `ID` in `xiron instance list --target <instance-id>` output); the runtime resolves the owning instance, so no instance ID is needed. `--delivery-id` is required and makes delivery idempotent.

```
Usage:
  xiron instance signal <execution-id> <signal-name> [flags]

Flags:
      --correlation-key string   correlation key to target a specific wait when multiple waits match
      --delivery-id string       idempotent delivery identifier (required)
      --payload string           JSON object payload for the signal
      --payload-file string      path to a JSON file containing the signal payload object
```

The payload is optional and must be a JSON object. With neither `--payload` nor `--payload-file`, an empty object is sent. The two flags are mutually exclusive. Use `--correlation-key` when more than one wait in the execution matches the signal name; an ambiguous match is rejected with guidance to supply one.

Repeating a delivery ID with the same payload is idempotent: the runtime reports a replay and makes no second state change. Reusing a delivery ID with a different payload is a conflict, not a replay. Success prints one line to stdout:

```text
accepted signal "approved" for execution exec_1 (delivery=del_1)
replayed signal "approved" for execution exec_1 (delivery=del_1)
```

```bash
# Deliver an inline JSON payload
xiron instance signal exec_1 approved --delivery-id del_1 --payload '{"status":"approved"}'

# Load the payload from a file and target one wait by correlation key
xiron instance signal exec_1 approved --delivery-id del_2 --payload-file ./payload.json --correlation-key order-42
```

Failures go to stderr and exit non-zero. The runtime returns a stable response code for each outcome, and the CLI maps it to an actionable message instead of printing the raw error:

| Response code              | CLI message / guidance                                                              |
| -------------------------- | ----------------------------------------------------------------------------------- |
| `signal_delivery_conflict` | Conflicts with an existing delivery for the execution.                              |
| `ambiguous_wait`           | Signal matches multiple waits; provide `--correlation-key`.                         |
| `no_matching_wait`         | No waiting capability in the execution matches the signal.                          |
| `signal_expired`           | The wait expired or the execution is no longer waiting.                             |
| `execution_not_found`      | The execution was not found.                                                        |
| `invalid_signal_request`   | The signal request was rejected as malformed.                                       |
| `invalid_signal_payload`   | The signal payload was invalid for the wait.                                        |
| `signal_unavailable`       | Signal delivery is unavailable for the execution.                                   |

#### `xiron instance cancel`

Cancel a waiting or running execution. Both the instance ID and the execution ID are required.

```
Usage:
  xiron instance cancel <instance-id> <execution-id> [flags]

Flags:
      --reason string   reason recorded with the cancellation
```

```bash
xiron instance cancel inst_ab12cd exec_1 --reason "operator request"
```

Success prints the terminal execution state to stdout:

```text
cancelled execution exec_1 (status=cancelled)
```

The `cancelled` status is returned only when this call is what stopped the execution; a call that races the runtime's own completion gets an error instead. A missing execution is reported as `execution <id> was not found in instance <id>`, and a refusal (for example, an execution already terminal) as `execution <id> cannot be cancelled`. Errors go to stderr and exit non-zero. The optional `--reason` is sent with the cancellation request.

#### `xiron instance remove`

Remove an instance and its executions and events. Removal is refused while the
instance has unfinished executions unless `--force` is supplied.

```
Usage:
  xiron instance remove [instance-id|assembly-key] [flags]

Aliases:
  remove, rm

Flags:
  --force   Remove the instance even when it has unfinished executions
```

```bash
xiron instance remove <instance-id>
xiron instance rm <instance-id> --force
```

#### `xiron instance clear`

Remove **all** instances and their executions and events. Clearing is refused
while any instance has unfinished executions unless `--force` is supplied.

```
Usage:
  xiron instance clear [flags]

Flags:
  --force   Clear instances even when they have unfinished executions
```

```bash
xiron instance clear --force
```

### `xiron daemon`

Manage a Xiron runtime process directly.

```
Usage:
  xiron daemon [flags]
  xiron daemon [command]

Available Commands:
  stop        Stop a running Xiron runtime process
```

This command exists for environments where the runtime process must be managed explicitly. In the normal flow the CLI runs the runtime as needed per project; you do not need `xiron daemon` to build or run assemblies.

## Configuration Reference

The effective configuration is assembled from five layers, later layers overriding earlier ones:

1. Built-in defaults (compiled in).
2. The machine-level global configuration — `~/.config/xiron/config.yaml` (runtime defaults for this machine).
3. The project's `xiron.config.json` / `xiron.config.yaml` / `xiron.config.yml` (or the file passed with `--config`).
4. Environment variables (`XIRON_*`).
5. Command-line flags.

Project configuration is strict: unknown keys are rejected with an error, so a typo fails loudly instead of being silently ignored.

**The scaffolded** `xiron.config.json` **produced by** `xiron init` (default TypeScript authoring):

```json
{
  "name": "my-assembly",
  "version": "1.0.0",
  "lang": "typescript",
  "assemblies": [
    { "name": "my-assembly", "entry": "assembly.ts", "default": true }
  ],
  "runtime": {
    "host": "localhost",
    "port": "auto",
    "execution": {
      "mode": "wait",
      "timeout": "30m"
    }
  },
  "executors": {
    "localRoots": ["./xiron/executors"]
  },
  "inspector": {
    "enabled": true,
    "address": "127.0.0.1:7433"
  }
}
```

### Key configuration values

| Key                         | Default               | Meaning                                                                                                    |
| --------------------------- | --------------------- | ---------------------------------------------------------------------------------------------------------- |
| `name`                      | —                     | Assembly identity for this project; required for build, and must match the authored Assembly metadata        |
| `version`                   | —                     | Assembly semantic version; required for build, participates in Assembly identity and build hashing           |
| `lang`                      | `typescript`          | Project authoring language (`yaml`, `yml`, `typescript`, `ts`)                                             |
| `assemblies`                | —                     | Ordered list of Assembly declarations (`name`, `entry`, optional `default: true`). A project may define several; the one marked default (or the sole declaration) is what `xiron run` uses with no argument |
| `assemblies[].name`         | —                     | Assembly name; must be unique within the project                                                           |
| `assemblies[].entry`        | `index.ts` / `assembly.yaml` | Project-relative path to the Assembly definition (defaults: `index.ts` for TypeScript, `assembly.yaml` for YAML) |
| `assemblies[].default`      | `false`               | Marks the Assembly `xiron run` uses when no name is given; at most one may be `true`                       |
| `entry`                     | —                     | Legacy single-Assembly form, migrated to one `assemblies` declaration named after the project; rejected alongside `assemblies` |
| `variables`                 | —                     | Free-form variables carried into the compiled assembly manifest (e.g. environment-specific settings)        |
| `runtime.host`              | `localhost`           | Interface the project runtime binds to (loopback-first by default)                                         |
| `runtime.port`              | `auto`                | Project runtime port: `"auto"` (OS-assigned) or an explicit integer port                                   |
| `runtime.execution.mode`    | `wait`                | Execution mode (`wait` for a blocking result, `detach` for asynchronous)                                   |
| `runtime.execution.timeout` | `30m`                 | Execution timeout                                                                                          |
| `runtime.workers.min`       | `1`                   | Minimum executor workers                                                                          |
| `runtime.workers.max`       | `8`                   | Maximum executor workers                                                                          |
| `runtime.detachedDrainTimeout` | `30s`              | How long detached capability work may keep running after shutdown begins                                    |
| `executors.localRoots` | `./xiron/executors` | Project-scoped directories treated as implicit `local` registries for resolution                      |
| `executors.registries` | none              | Registries used to resolve external modules; with no block, only built-in executors are available |
| `executors.defaultRegistries` | `["local"]` | Registries a requirement falls back to when it declares none of its own                                |
| `providers.registries`      | none                  | Registries used to resolve provider artifacts; with no block, only the machine-global provider store and configured `local` roots are available |
| `providers.localRoots`      | none                  | Machine-global directories served by the `local` provider registry (no implicit project root)          |
| `providers.defaultRegistries` | `["local"]`         | Registries a provider requirement falls back to when it declares none of its own                        |
| `inspector.enabled`         | `true`                | Enable the runtime inspector                                                                               |
| `inspector.address`         | `127.0.0.1:7433`      | Inspector address                                                                                          |
| `dev.maxWorkers`            | `1`                   | How many executor builds may run in parallel during `xiron build`                                |

> [!NOTE]
> Project configuration (`xiron.config.*`) rejects engine plumbing outright: runtime endpoint plumbing, storage provider/directory, and store directories (`executors.storeDir`, `providers.storeDir`) are managed by Xiron, and unknown keys fail validation with an error. Address the runtime endpoint with `--remote` / `--engine-path` (or `XIRON_*` variables) instead.

### Environment variables

| Variable          | Meaning                                       |
| ----------------- | --------------------------------------------- |
| `XIRON_SOCKET`         | Override the runtime socket path              |
| `XIRON_DATA_DIR`       | Override the runtime data directory           |
| `XIRON_API_TOKEN`      | API token used to authenticate requests       |
| `XIRON_API_TOKEN_FILE` | Override the token file path                  |

Environment variables can also be used for any configuration value with the `XIRON_` prefix pattern (for example `XIRON_LOG_LEVEL`), and command-line flags always take precedence.

### Project layout

`xiron init <project>` scaffolds a **TypeScript** project by default: `xiron.config.json` (`name`, `version`, `lang: typescript`, `entry: assembly.ts`, `runtime.host` / `runtime.port`), `package.json`, `tsconfig.json`, `assembly.ts`, and `xiron/executors/`. `xiron init <project> --lang yaml` scaffolds the canonical YAML layout instead: `xiron.config.yaml` for project identity and settings, `assembly.yaml` for the composition, and referenced capability files.

```text
<project>
├── xiron.config.json   project configuration (name, version, lang, entry, runtime)
└── assembly.yaml        assembly definition (the entry file)
```

The assembly file lists its capabilities either by `entry:` reference or inline, and bindings are declared **inline** in the assembly file (mappings and validations) — there is no separate `bindings/` directory.

`xiron build` resolves this layout, produces the canonical manifest into `.xiron/manifest.json`, compiles it, and registers the result. The TypeScript authoring surface produces the same canonical manifest from SDK definitions.

## Module Resolution

When an assembly references an external module (for example `example:echo@1.0.0`), the CLI resolves it as follows:

1. **Requirement** — the assembly declares the module by logical name (`owner:path`) and optionally a version constraint.
2. **Resolution** — the configured registries are queried for available versions; the best matching version is chosen using semantic versioning (an empty constraint selects the latest version).
3. **Verification** — the selected package archive is verified (canonical archive `<name>-<version>-executor.xiron.tar.gz`, cryptographic digest).
4. **Installation** — the artifact is installed immutably into the executor store.
5. **Freezing** — the exact resolved versions are frozen into the registered assembly, so the runtime can launch instances without resolving anything itself.

Built-in modules shipped inside the Xiron runtime are skipped during resolution; they run in-process. Everything else travels the resolution + installation + freezing path.

See [docs/MODULES.md](../docs/MODULES.md) for the complete module model and how to author a module.

## Building the CLI

From the repository root (a Go workspace):

```bash
go build -o xiron ./application/cmd/xiron
./xiron version
```

The release pipeline passes the release version through `-ldflags` so `xiron version` reports the exact release; see [scripts/release.sh](../scripts/release.sh).

## Related documentation

- **Getting started** — run your first assembly: [docs/GETTING_STARTED.md](../docs/GETTING_STARTED.md)
- **Installation** — official release and from-source installs: [docs/INSTALLATION.md](../docs/INSTALLATION.md)
- **Modules and executors** — the unified module model: [docs/MODULES.md](../docs/MODULES.md)
- **Architecture** — canonical pipeline, boundaries, and the runtime in depth: [docs/ARCHITECTURE.md](../docs/ARCHITECTURE.md)

## License

This application is part of Xiron, which is released under the MIT License. See [LICENSE](../LICENSE).
