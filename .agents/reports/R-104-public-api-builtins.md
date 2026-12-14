# R-104 — Public runtime API and built-in capability runtimes

Agent: explore (read-only).

## Public API (stable-enough for an example)

- `GET /health` — no auth; liveness (`nore/internal/api/middleware/auth.go:18-22`).
- `POST /v1/run?assembly=<selector>` — synchronous facade; body `{"params":{...}}`
  (`shared/types/protocol/endpoints.go:45-49`; `nore/internal/api/handlers/instances/run.go`).
- `GET /v1/assemblies`, `GET /v1/assemblies/{name}` — discovery
  (`shared/types/protocol/endpoints.go:55-57`).
- `POST /v1/assemblies/{name}/run`, `POST /v1/assemblies/run` — named/default run.
- `POST /v1/instances/{id}/executions` with `{"mode":"detach"}` -> 202 handle; poll
  `GET .../executions/{execID}` and `GET .../result` (409 while non-terminal)
  (`instance_executions.go:173-245`; `instance_execution_result.go:19-58`).
- `GET .../executions?status=waiting`; primary signal route
  `POST /v1/executions/{id}/signals/{name}` (`endpoints.go:27-35`; `ARCHITECTURE.md:801-816`).
- Auth: `Authorization: Bearer <token>`; local token from `$NEURON_API_TOKEN` or token file
  next to socket (`shared/types/apitoken/token.go`; `application/connection/local.go`).

Advanced/admin surfaces: register/create/remove instance, cancel, event list/SSE, WebSocket
rooms. Label as advanced in example docs.

## Built-ins (evidence)

- `neuron:core:set` — merge/value formatting (`nore/internal/builtins/set/set.go`).
- `neuron:core:http` — guarded HTTP; timeout, retry, redirects, body limits
  (`nore/internal/builtins/http/http.go`; `shared/types/builtins/policy.go`).
- `neuron:core:command` — allowlisted command, cwd confinement, env allowlist, bounded output,
  default 60s timeout (`nore/internal/builtins/command/command.go`).
- `neuron:core:filesystem` — read/list/stat confined to project root, size caps
  (`nore/internal/builtins/filesystem/filesystem.go`).

## Example-ready flows

1. start runtime -> `GET /health` -> `POST /v1/run?assembly=...` -> read result.
2. detached: `POST .../executions {"mode":"detach"}` -> poll state/result.
3. signals only if a capability runtime can actually suspend; SDK has no authoring API, so do
   not invent it. Verify runtime protocol support before documenting a signal demo.

## Stability notes

- WebSocket and SSE are code-defined and internal-ish; prefer HTTP run/result for the example.
- Auth-disabled mode is only for trusted socket listeners; never document as a public mode.
- Result payload capped at 1 MiB; signal request 64 KiB.
