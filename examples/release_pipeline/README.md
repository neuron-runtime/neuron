# Release pipeline — Neuron flagship example

This project demonstrates a realistic release-engineering workflow using the current TypeScript Assembly SDK, in-process built-ins, four local Go capability runtimes, multi-Assembly registration, local-only runtime resolution, retry/detach configuration, and an opt-in public REST API.

It is an educational **release validation and deployment simulation**. It does not publish artifacts or deploy to a real infrastructure provider.

## Architecture

| Assembly | Default | Responsibility | Network |
| --- | --- | --- | --- |
| `release-gate` | Yes | Read the fixture, validate release metadata, validate declared artifact digests, aggregate a canonical manifest digest, inspect the workspace, and record approval | No |
| `release-publish` | No | Recompute the manifest digest and dispatch an idempotent deployment simulation with detach + exponential retry | No |
| `upstream-status` | No | Read public repository metadata from the GitHub REST API | Yes, opt-in |

```mermaid
flowchart TD
  A[release-gate Assembly] --> P[release:project-config local runtime]
  P --> B[filesystem built-in]
  B --> C[release:validate local runtime]
  B --> D[release:artifacts local runtime]
  B --> E[command built-in]
  C --> F{Validation passed?}
  D --> F
  E --> F
  F -->|yes| G[set built-in: approval record]
  F -->|no| H[guarded bind fails]
  I[release-publish Assembly] --> J[release:artifacts]
  J --> K[release:deploy detached + retry]
  L[upstream-status Assembly] --> N[release:project-config local runtime]
  N --> M[HTTP built-in: api.github.com]
```

## TypeScript SDK patterns

The three Assemblies are authored with the workspace TypeScript SDK and exercise:

- Typed capability parameter/result contracts and runtime schema builders.
- Assembly parameters mapped into built-in and local capability inputs.
- Sibling fan-out in `release-gate`, followed by a guarded approval bind.
- Typed `connect()` mappings from local project configuration into filesystem and HTTP built-in parameters.
- Capability-level detached execution, timeout, and exponential retry.
- Assembly-parameter, capability-result, and literal values in the final result mappings.

## Capability boundaries

Built-ins execute in-process and require no registry installation:

- `neuron:core:filesystem` reads the descriptor from the fixture root.
- `neuron:core:command` runs a fixed `/usr/bin/env printf` command. The executable allowlist is explicit; this assumes a Unix-like host with `/usr/bin/env`.
- `neuron:core:set` materializes the approval value set.
- `neuron:core:http` is used only by `upstream-status`, with `api.github.com` as its sole allowed host.

The four domain-specific capabilities are external local runtimes:

| Runtime | Capability | Contract |
| --- | --- | --- |
| `release:validate@1.0.0` | `release:validate` | SemVer 2.0.0, release identity, unique artifact identity, and SHA-256 declaration validation |
| `release:artifacts@1.0.0` | `release:artifacts` | Canonical aggregate digest from caller-supplied artifact digests |
| `release:deploy@1.0.0` | `release:deploy` | Deterministic deployment simulation receipt keyed by release, target, and manifest digest |
| `release:project-config@1.0.0` | `release:project-config` | Fixture read configuration and fixed public REST request configuration consumed by filesystem/HTTP built-ins |

The fixture's artifact digests are illustrative inputs. The runtime validates their SHA-256 shape and hashes a canonical manifest of those declarations; it does **not** read artifact files or claim to verify their bytes. Replace them with digests computed by your artifact build/publishing process.

## Local-only runtime catalog

No GitHub registry is configured or required. `neuron.config.yaml` points only at `catalog/` and sets `defaultRegistries: ["local"]`. The zero-input `release:project-config` runtime supplies the fixture path and fixed public REST request policy; filesystem and HTTP built-ins consume those values through explicit capability-result bindings.

Install workspace dependencies once from the repository root:

```bash
pnpm install --frozen-lockfile
```

Then, from this directory, build the four local runtime packages:

```bash
pnpm build:runtimes
```

The script builds for the current `GOOS/GOARCH`, writes a `runtime.json` manifest with a SHA-256 checksum, and creates a canonical archive at each package root. The catalog is generated build output and is not committed.

Expected catalog shape:

```text
catalog/
  release/
    validate/1.0.0/{runtime.json,release-validate,*.tar.gz}
    artifacts/1.0.0/{runtime.json,release-artifacts,*.tar.gz}
    deploy/1.0.0/{runtime.json,release-deploy,*.tar.gz}
    project-config/1.0.0/{runtime.json,release-project-config,*.tar.gz}
```

Bootstrap the descriptor-only first-party providers locally, then register the Assemblies. No provider registry is required. The CLI also needs a N.O.R.E. runtime binary; if it is not discoverable from your installation, pass its path explicitly:

```bash
neuron provider build
neuron --nore-path /path/to/nore build
```

Only the local registry is configured. A missing local package should fail the build rather than silently resolving from a remote source.

## Typecheck and manifest tests

```bash
pnpm typecheck
pnpm test
```

These checks are intended to be deterministic and offline. Manifest tests inspect SDK output; they do not invoke Neuron's runtime engine.

## Run the default release gate

After `neuron build`, start the project runtime in one terminal from this directory:

```bash
neuron --nore-path /path/to/nore
```

In a second terminal, from the same project directory, run:

```bash
neuron run release-gate
```

The output includes release ID/version, approval decision, validation checks, aggregate manifest digest, and bounded command result.

## Dispatch the simulated publish

```bash
neuron run release-publish --params '{"target":"staging"}'
```

The parent returns a dispatch acknowledgement. The detached child has a separate lifecycle/result; do not interpret the parent acknowledgement as a completed deployment. The stable deployment ID demonstrates idempotency for at-least-once retries. This runtime is a simulation only.

## Optional public REST API

This Assembly is excluded from default tests and the offline default path. Run it only when network access is available:

```bash
neuron run upstream-status
```

It performs a GET to the fixed public endpoint `https://api.github.com/repos/neuron-runtime/neuron`, sends the required User-Agent header, uses no token, and is constrained by `builtins.http.allowedHosts: ["api.github.com"]`. Rate limits, DNS/network failures, and service errors remain possible. No request is made by `pnpm test` or the default release gate.
CI has a separate networked smoke step that starts the project runtime and invokes
`upstream-status`. A successful HTTP 200 response must identify the expected repository.
Because this unauthenticated public endpoint is subject to shared GitHub API quotas, CI also
accepts HTTP 403 only when the JSON error explicitly identifies rate limiting. Other HTTP
errors, malformed JSON, transport failures, and unexpected successful-response identities
remain failures. The Assembly returns the response body as an object so an API error envelope
does not get mistaken for a successful repository payload. This remains separate from the
offline gate and manifest tests.

## Durability demonstration

The publish capability declares detached execution, a 60-second invocation timeout, and exponential retry (three total attempts). The CI durability harness exercises restart recovery independently using the dedicated `examples/assembly_sdk_e2e` project:

```bash
pnpm --dir examples/assembly_sdk_e2e typecheck
pnpm --dir examples/assembly_sdk_e2e build:local-runtime
cd examples/assembly_sdk_e2e
neuron build
bash test/durable-restart.sh /path/to/neuron /path/to/nore
```

The harness starts the runtime with `NEURON_EXECUTION_DURABILITY=durable`, dispatches
`sdk-durable-work` in detached mode, forcibly terminates both Neuron and N.O.R.E.,
restarts against the same project/storage, and retrieves the result with
`neuron result <instance-id> <execution-id> --json`. It asserts the recovered
output, success flag, and exit code. CI runs this test; a successful workflow is
the evidence that restart recovery passed for that commit.

Durable execution is at-least-once. A command interrupted before committed
completion may be invoked again after restart. A real side-effecting deployer
must therefore make downstream operations idempotent using a stable business
key; the local publish runtime is a simulation and has no external side effect.

## Platform and scope notes

- Go runtimes use the one-shot `neuron/capability-runtime-v1-json` protocol and do not advertise suspend support.
- The generated local catalog targets the current host platform only.
- The command built-in allowlists `/usr/bin/env`; Windows requires a platform-specific command policy.
- The HTTP Assembly is opt-in and network-dependent.
- The example makes no claim of TypeScript-authored signals/timers or variables.
