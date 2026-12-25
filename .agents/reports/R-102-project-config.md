# R-102 — Project configuration surface

Agent: explore (read-only). Scope: `application/config/**`, docs, config consumers.

## Keys / behaviors

- Identity/version: `name`, `version` required at build via `manifest.ApplyIdentity`
  (`application/build/build.go:90`; `application/compiler/manifest/identity.go:24-48`).
- Multi-assembly: `assemblies` list with `name` + `entry` (`application/config/assemblies.go`).
- Authoring language: `lang`; validated/resolved at build, not at load
  (`application/internal/cli/build/build.go:134-137`).
- Providers: `providers.registries`, `providers.localRoots`,
  `providers.defaultRegistries` accepted in project config; `providers.storeDir` denied
  (`application/config/validate.go:44-46`). `localRoots` expand against project root
  (`loader.go:369-370`).
- Storage: deployment-only; denied in project/global files; forwarded via
  `--storage-driver/--storage-path/--storage-dsn` (`application/internal/cli/cli.go:270-289`).
- Effective runtime settings:
  - `runtime.workers.max` forwarded as `--workers` and enforced
    (`application/internal/cli/cli.go:268`; `runtime/cmd/xiron-engine/main.go:241,642`).
  - `runtime.workers.min` is inert (only written to opaque payload).
  - `runtime.detachedDrainTimeout` forwarded and applied (`cli.go:263-265`;
    `nore/internal/instance/manager.go:86`).
  - `runtime.execution.retention.maxAge` / `maxArtifactsPerVersion` forwarded and effective
    (`cli.go:296-301`).
  - `runtime.execution.mode` / `.timeout` are NOT wired to execution semantics: only copied
    into opaque `ExecutionConfigurations`; `mode` additionally labels `InstanceKey.Env`
    (`application/internal/cli/build/build.go:464-485,395`;
    `application/compiler/config.go:14-17`; `nore/internal/plugin/plugin.go:28-36`).
  - `inspector.*` is inert (no runtime consumer).
- Precedence: defaults < global < project < env < CLI.
- No published JSON Schema for `xiron.config.*` (open backlog item).

## Coverage implications

Demonstrate effective settings only: assemblies, providers/localRoots/defaultRegistries,
workers.max, detachedDrainTimeout, retention. Do not claim `runtime.execution.mode/timeout`
or `inspector` control behavior; either omit them or document them as reserved/inert.
