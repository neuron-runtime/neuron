# R-112 — Built-in policy surface for `http`, `command`, `filesystem`

Dispatch label: R-110 (re-dispatched explore agent after cancellation). Ledger id R-112 is unique.

Agent: explore (read-only), model `opencode/nemotron-3.5-lightning-free`.
Coordinator re-verified the config mapping, ceilings, and built-in parameter names below by
reading the cited code. Anything not marked verified is not relied on.

## Policy model

- Policy type: `shared/types/builtins/policy.go` (`Policy` struct, `DefaultPolicy`,
  `Effective`). Ceilings are compiled in and configuration may only narrow them; a higher
  value is refused at load time, not clamped.
- Ceilings (`shared/types/builtins/policy.go`, `DefaultPolicy`):
  `MaxCommandOutputBytes = 1 MiB`, `MaxHTTPRequestBodyBytes = 1 MiB`,
  `MaxHTTPResponseBytes = 8 MiB`, `MaxFileReadBytes = 8 MiB`,
  `MaxDirectoryEntries = 1000`, `DefaultTimeout = "60s"`.
- `AllowPrivateNetworks` has **no project-config path**: `Config.BuiltinPolicy()`
  (`application/config/builtins.go:110-126`) constructs the policy from filesystem roots,
  executable allowlist, HTTP host allowlist, and the five limits only. It is set by the
  deployment path, not by assembly input.

## Project configuration keys (verified)

`application/config/builtins.go:26-33` and `application/config/loader.go:322-330`:

```yaml
builtins:
  filesystem:
    roots: ["relative/or/absolute/dir"]     # extra roots, expanded against project root
  command:
    allowedExecutables: ["/abs/path/prog"]  # resolved absolute paths, not names
  http:
    allowedHosts: ["api.github.com"]
  limits:
    maxCommandOutputBytes: 1048576
    maxHTTPRequestBodyBytes: 1048576
    maxHTTPResponseBytes: 8388608
    maxFileReadBytes: 8388608
    maxDirectoryEntries: 1000
    defaultTimeout: "30s"
```

- `builtins.limits.defaultTimeout` can only lower the 60s ceiling.
- `builtins.filesystem.roots` are expanded against the project root by
  `resolveBuiltinPaths` (`application/config/builtins.go:130-134`); the project root itself is
  always reachable.
- An empty `allowedHosts` or `allowedExecutables` means "not restricted by that list". For the
  example we set both explicitly rather than relying on the default reach.

## `neuron:core:http` — verified parameters and result

Read from `nore/internal/builtins/http/http.go`:

| Direction | Name | Evidence |
|---|---|---|
| in | `url` (required) | `http.go:68` |
| in | `method` (default GET) | `http.go:93` |
| in | `body` | `http.go:126` |
| in | `headers` (string map) | `http.go:143` |
| in | `retry` (nested) | `http.go:328` |
| in | `timeout` (bounded by policy) | `http.go:437` |
| in | `format`, `followRedirects`, `auth` | `http.go` around 100-160 |
| out | `status_code`, `headers`, `body`, `content_type`, `duration_ms` | `http.go:205-214` |

Behaviour:
- A response body larger than `MaxHTTPResponseBytes` is **refused**, not truncated
  (`http.go:191-203`).
- Redirects are not followed unless requested; a followed redirect is checked against the same
  host policy (`newClient`, `http.go` around 218-230).
- The deadline covers retries as a whole (`http.go:163-170`).

The built-in does not add a `User-Agent`. GitHub's REST API requires one, so the capability
must send it via `headers`.

Safe recipe for the flagship (verified against the code above):

```yaml
builtins:
  http:
    allowedHosts: ["api.github.com"]
  limits:
    maxHTTPResponseBytes: 262144
    defaultTimeout: "20s"
```

Capability params: `url` mapped from an assembly param (so the projection is visible),
`method: GET`, `headers: {User-Agent: neuron-release-pipeline/1.0}`, `format: json`,
`timeout: 15s`. Under this policy a request to any host other than `api.github.com` is refused
by the host guard before any connection is made. Document that the assembly is
network-dependent and expected to fail offline.

## `neuron:core:command` — verified parameters

Read from `nore/internal/builtins/command/command.go`:

| Direction | Name | Evidence |
|---|---|---|
| in | `command` (required) | `command.go:75` |
| in | `failOnNonZeroExit` (default true) | `command.go:90` |
| in | `stdin` | `command.go:141` |
| in | `timeout` (bounded by policy) | `command.go:230` |
| in | `maxOutputBytes` (bounded by policy) | `command.go:247` |
| in | `cwd` (confined to project root + roots) | `command.go:269` |
| in | `env` (string map) | `command.go:297` |

`args` is used by the existing `examples/durable_execution_ts` and
`examples/assembly_sdk_e2e` command capabilities (R-109), so it exists in the values surface;
verify the exact accessor during implementation.

Safe recipe for the flagship:

```yaml
builtins:
  command:
    allowedExecutables: ["/usr/bin/env"]   # exact path of the bundled runner, verified at build time
  limits:
    maxCommandOutputBytes: 65536
    defaultTimeout: "20s"
```

Prefer a committed, deterministic shell/Node script executed through an allowlisted
interpreter, never a user-supplied program name. `cwd` stays the project root.

## `neuron:core:filesystem` — verified parameters

`operation` (required) and `path` (required), `recursive` optional; paths are confined to the
project root plus `builtins.filesystem.roots` (`nore/internal/builtins/filesystem/filesystem.go:63-145`).
Reads are capped by `MaxFileReadBytes`; listings by `MaxDirectoryEntries`.

## Risks the flagship must not normalise

1. **Arbitrary command execution** — always set `builtins.command.allowedExecutables` to the
   exact interpreter/script path used by the example; never pass a params-derived program name.
2. **Untrusted HTTP target** — the flagship maps `url` from an assembly param. The host
   allowlist is what confines it; document that mapping the URL is only safe because the
   allowlist is set. Do not set `allowPrivateNetworks` anywhere.
3. **Secrets** — no tokens, no `Authorization` header in the example; GitHub's public repo
   endpoint needs none. Do not read or print environment secrets.
4. **Output volume** — lower `maxCommandOutputBytes` and `maxHTTPResponseBytes` below the
   ceilings to demonstrate that configuration narrows the policy.
5. **Network in CI** — the HTTP assembly must not be part of `pnpm test` or `script.sh`'s
   default path; document it as opt-in.

## Documentation requirements

The example README must state: the exact `builtins` block, why each allowlist exists, that
`allowPrivateNetworks` is not project-configurable, that `defaultTimeout` is a ceiling-bounded
default, the HTTP request/response shape, the command step's confinement, and the offline
failure mode of `upstream-status`.
