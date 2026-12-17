# ADR-006: Neuron V1 Module and Executor contracts

- Status: **Proposed — review required**
- Date: 2026-12-13
- Decision owner: Architect; draft coordinator: Coordinator
- Required review: Reviewer and Security
- Tracking gate: [Issue #20](https://github.com/neuron-runtime/neuron/issues/20)
- Depends on: ADR-005 (generation pinning and GC safety)

## Context and scope

The current Neuron V1 package format is CapabilityRuntime: one manifest describes one runtime implementation and a list of capability names. The V1 evolution roadmap proposes an installable Module with typed public exports and multiple independently built Executors. One Executor may serve multiple operations. The backend that hosts an Executor is a separate concept. Capability remains the logical Assembly operation.

This is a concrete proposal derived from `todos/NEURON_V1.md`, issue #20 and current repository boundaries. It is not accepted. No Phase 1 rename, protocol replacement, lockfile enforcement or production schema integration is authorized until Architect, Reviewer and Security approve the decisions and issue #20's gate is closed.

## Decision summary

| Concern | Proposed canonical contract |
|---|---|
| Logical Assembly node | Capability; never rename it to Executor. |
| Installable package | Module, identified by scoped ID and SemVer. |
| Public operation | Export, with one stable name, one Executor ID and one operation ID. |
| Executable implementation | Executor; may serve multiple operation IDs. |
| Hosting mechanism | Executor Runtime (current Provider concept); process/WASM/container/remote are backends. |
| Live host | Executor Instance / worker. |
| Module identity | `@scope/name`; GitHub default mapping exactly `scope/name`. |
| Project lock | `neuron.modules.lock`, sole mutable project dependency pin source. |
| Module manifest | `neuron.module.yaml` or `neuron.module.json`, same API `neuron/module/v1`, `kind: module`, same schema and canonical model. |
| Optional Executor overlay | `neuron.executor.yaml/json`, API `neuron/executor/v1`, `kind: executor`; overrides only one Executor's implementation settings. |
| Protocol | Semantic protocol `neuron/executor/v1`; process transports are `stdio-json` and `grpc`; current WASI Preview 1 supports `stdio-json`. |
| Assembly | Source-independent DAG with structural scopes and explicit value-reference edges. |
| Capability policy | Fixed SDK-owned policy on Capability definition, never Executor params or invoke options. |
| Public API | Simplicity by default: one `neuron build` for a project; generated Export schemas/facades and backend metadata; explicit subcommands remain for advanced lifecycle work. |

## 1. Domain glossary and dependency direction

- **Module**: versioned immutable installable package; owns exports, dependency requirements and one or more Executor build targets.
- **Export**: stable public operation descriptor; owns canonical input/output schemas (carried as invocation params/results) and routes to exactly one Executor ID plus operation ID.
- **Capability**: logical Assembly operation definition; binds to a Module Export or Neuron built-in descriptor and owns its per-Capability N.O.R.E. policy.
- **Executor**: executable implementation conforming to the Neuron Executor protocol. Executor IDs are stable and Module-local.
- **Executor artifact**: platform-specific executable/module bytes for one Executor.
- **Executor Runtime**: backend that starts, connects, limits, cancels, health-checks and stops an Executor. It is not the executable.
- **Executor Instance / worker**: live process, WASM instance, container or remote session.
- **Package**: canonical distributable archive with packaged manifest, Executor artifacts and provenance metadata.
- **Registry**: discovers versions and serves immutable package metadata/bytes; it does not choose SemVer versions.
- **Resolver**: applies requirements, Registry/source policy and lock state to select exact immutable packages and the transitive graph.
- **Installer**: verifies and atomically materializes exact package/artifact content.
- **Global Store**: machine-wide immutable content-addressed objects plus catalog/reference metadata.
- **Invocation identity**: execution-scoped identity for one Capability invocation, distinct from package, Export, Executor, worker and attempt identities.

Dependency direction: Registry supplies candidates to Resolver; Resolver produces an exact install plan; Installer verifies/materializes into Store; N.O.R.E. consumes an Executor Runtime interface. Compiler and canonical Assembly IR do not import Registry, network, Installer or executable-launch code.

## 2. Identity and version selection

### 2.1 Module ID

Canonical grammar: `@<scope>/<name>`. Both segments are lowercase ASCII and match `[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?`; each segment is 1–64 characters. Reject uppercase rather than silently lowercasing, Unicode, whitespace, empty segments, dot-only segments, percent-encoding, backslashes, colons, extra path separators and traversal forms. Canonical serialized ID is the exact validated input.

GitHub default mapping is one-to-one: `@acme/release-automation` maps to repository `acme/release-automation`. A source override maps the complete Module ID to one source/repository. Executor source directories never alter Module identity.

### 2.2 Export, Executor and operation IDs

Export names and Executor IDs are Module-local stable ASCII identifiers matching `[a-z][a-z0-9]*(?:[-_.][a-z0-9]+)*`; lowercase only. The operation ID defaults to the Export name; an explicit alias is an advanced override. Each Export resolves to exactly one Executor and operation after applying defaults. A Module with one Executor needs no per-Export Executor mapping. A multi-Executor Module selects one `defaultExecutor` and only Exports routed elsewhere set an `executor` override. One Executor may serve multiple Exports.

Capability/invocation IDs are scope-local and case-sensitive. SDK TypeScript AST symbol inference supplies a default; explicit `Id(...)` is required when inference is ambiguous. Duplicate IDs within a scope fail compilation. Worker, attempt, delivery and invocation IDs are opaque runtime identities and never package identities.

### 2.3 SemVer and Registry behavior

Use SemVer 2.0.0. Exact requirements select exactly that version; ranges use standard SemVer range semantics. Prereleases are excluded unless the range explicitly includes a prerelease or the user opts in. For a range, select the highest compatible stable version. Build metadata does not affect precedence; normalized version text is preserved in the lock.

Registry returns candidates and immutable metadata only. Resolver performs version selection and transitive dependency resolution. Candidate ordering is deterministic by configured Registry priority and stable source identity, but priority cannot resolve a content conflict.

The same Module ID + version MUST have one package digest across sources. If sources report different archive or canonical packaged-manifest digests for that identity, fail with an integrity conflict; never silently select the higher-priority source. An explicit source override is a trust decision and does not rewrite an existing lock. Yanked versions are not newly selected by ordinary add/update; an existing exact lock remains installable if exact bytes remain available. Missing locked bytes are a hard error, never an implicit upgrade.

## 3. Manifest, Export schemas and packaging

The Module manifest is one logical document with two alternate serializations: `neuron.module.yaml` and `neuron.module.json`. Both use `apiVersion: neuron/module/v1`, `kind: module`, the same fields and the same JSON Schema. Exactly one may exist at a Module root. Packaging does not introduce a `ModulePackage` document or schema; it writes the same Module manifest model as JSON with resolved artifact records populated.

Every new V1 Neuron-owned document uses a lowercase `kind` and versioned `apiVersion`: global user configuration is `apiVersion: neuron/config/v1`, `kind: user-config`; project configuration is `kind: project`; Assembly source/canonical IR is `kind: assembly`; Module manifest is `kind: module`; optional Executor overlay is `kind: executor`; lockfile is `kind: module-lock`; a separately installed Provider Runtime descriptor is `kind: provider-runtime`. Nested `runtime.kind` is generated runtime metadata that identifies a host such as `process` or `wasm`; ordinary Module authors do not select it. Legacy manifests retain their existing discriminators for compatibility and are never silently reinterpreted as V1 documents.

An optional `neuron.executor.yaml/json` has `apiVersion: neuron/executor/v1` and `kind: executor`. The Module's `executors.<id>` entry supplies defaults. The overlay may override only build, artifact, launcher, runtime/transport, platform and environment declarations for that Executor. It cannot alter Module identity, dependencies, Exports, schemas, routes or operation IDs. Merge objects recursively, replace arrays, reject null unless the field permits it, validate after merge and freeze the effective configuration into the packaged Module manifest.

Each Export owns exactly one input schema and one output schema. JSON Schema Draft 2020-12 is the sole cross-language contract. Non-TypeScript authors write ordinary JSON Schema inline or reference local packaged schema files. No network `$ref` is permitted at runtime.

For TypeScript Modules, the manifest declares one `types: ./contracts.ts` source and each Export names its input/output type symbols directly:

```yaml
types: ./contracts.ts
defaultExecutor: release-core
exports:
  validateRelease:
    input: ValidateReleaseParams
    output: ValidateReleaseResult
```

A one-Executor Module omits `defaultExecutor` and all Export-level `executor` mappings; the only Executor is inferred. A multi-Executor Module sets `defaultExecutor` once and adds an `executor` override only for exceptional routes. Operation defaults to the public Export name; an explicit `operation` is an advanced alias when an existing handler has a different name.

TypeScript authors may reference exported interfaces/type aliases through that one Module-level source and symbol names. A dedicated TypeScript Program/TypeChecker adapter generates Draft 2020-12 JSON Schema at build time; runtime reflection is impossible because interfaces/type aliases are erased. Require `strictNullChecks`; support JSON-compatible primitives, literals, objects, optional properties, explicit null unions, arrays, tuples, records, unions, supported intersections, enums, imports/re-exports and recursive named types through local `$defs`/`$ref`. Unsupported types such as `any`, `unknown`, `undefined`, `bigint`, `symbol`, functions, methods and arbitrary class instances require explicit JSON Schema and must never be silently widened.

Schema builders are optional. Type/interface references generate schemas automatically. Builders remain for composite Assembly contracts and checked refinements; Export-backed Capabilities inherit the Export's exact static types and runtime schema. Refinements cannot widen accepted params, weaken result guarantees or change field types/required/nullability semantics.

The V1 JSON Schema profile must specify Draft 2020-12 dialect, supported vocabularies/keywords, local reference resolution, format assertion policy, default/annotation behavior, numeric and regex semantics, canonicalization and schema fingerprint domain separation. Required property presence is distinct from nullability: `required` controls presence; null must be explicitly allowed. Validation never coerces values or inserts defaults. All validators run the same valid/invalid conformance corpus.

Executor build is optional. Support managed builds, manually built artifacts and build-free scripts/prebuilt artifacts. Script launchers/interpreters are declared explicitly; a POSIX shell script is not assumed to run on Windows. Build commands use command/args, controlled working directory and allowlisted build environment, and execute only after explicit local action. Registry installation of a prebuilt package never runs build instructions.

Ordinary Module authors do not set `runtime.kind`, protocol version or transport. The builder derives process/WASM backend metadata from the declared build target and verified artifact format and records that metadata in the packaged Module and lock. V1 protocol semantics are fixed as `neuron/executor/v1`; one-shot JSON over stdin/stdout is the default transport. Persistent gRPC is an advanced process-worker mode managed by the official SDK/host adapter. Business handlers do not inspect protocol, runtime kind, transport, socket paths or reserved Neuron environment variables.

Native artifacts identify OS/architecture/ABI. WASM artifacts identify target and WASI ABI/profile. Current V1 WASI Preview 1 uses one-shot JSON over stdin/stdout; persistent gRPC is a process transport. A WASM gRPC transport is not a V1 requirement.

Build, application and Neuron-reserved runtime environments are distinct. Module manifests may declare variable names/requirements, never secret values. Runtime secrets are injected at deployment/execution. Reserved runtime variables use `NEURON_EXECUTOR_*`; invocation data remains in protocol messages. Child environments are clean and allowlisted. Reserved values are consumed by the Neuron SDK/host adapter; application handlers must not need to read them.

The Module archive contains the same Module manifest, all declared platform artifacts, generated schemas and optional provenance. Archive, canonical manifest, schema and Executor tree digests are separate identities. Executor tree identity includes normalized paths, file types, executable mode and bytes.

## 4. Digest domains and immutable identity

Use SHA-256 in canonical lowercase form `sha256:<64 lowercase hex>`.

1. **Archive digest**: SHA-256 of exact compressed archive bytes.
2. **Packaged-manifest digest**: SHA-256 of canonical UTF-8 JSON using RFC 8785 JSON Canonicalization Scheme.
3. **Executor content digest**: SHA-256 over deterministic tree encoding of normalized relative path, file type, executable bit, byte length and bytes in lexicographic path order. Initial contract rejects symlinks and special files.
4. **Module package identity**: Module ID + SemVer + packaged-manifest digest + archive digest.
5. **Executor generation identity**: Module ID + Executor ID + version + Executor content digest + runtime kind/platform.
6. **Operation identity**: Module ID + Export name + Executor ID + operation ID.

Two Modules may share a CAS Executor object only when canonical Executor content digest and runtime/platform contract match. Logical identity/catalog references remain separate from CAS identity. Changed digest for the same Module/version is an immutable conflict, not replacement.

## 5. Lockfile contract

`neuron.modules.lock` is the sole authoritative mutable project dependency lock. Retire `.neuron/capabilityRuntimes.json` as an independent pin source after migration. Build records may retain lock digest and exact immutable identities but cannot become a second dependency catalog.

### 5.1 Project config and one-command build

Project configuration uses `modules.localModules`, not `modules.localRoots`, for local source Module paths/discovery. The conventional `./modules` directory is discovered automatically when present. Project-granted access to Neuron host operations is configured under `permissions`, not a top-level `builtins` block; runtime ceilings belong under `runtime.limits`.

`neuron build` is the default project orchestration command. It discovers referenced local Modules, builds only required local source targets, generates TypeScript JSON Schemas, packages and verifies local Modules, resolves missing or constraint-invalid dependency lock entries, installs exact locked content, generates Module facades and compiles all Assemblies. Existing lock selections that still satisfy their constraints are preserved; a newer Registry release does not trigger an implicit upgrade. Explicit `module update` remains the version-refresh operation.

`neuron module add`, `module install`, `module build`, `module pack`, `module verify` and `module install --global` remain available for explicit dependency editing, restoring packages, publishing, inspection and debugging. They are not a mandatory sequence for a normal project build. Users may edit `neuron.config.yaml` directly or import discovered local Modules from Assembly source.

Lock version 1 records optional project identity; each direct/transitive Module; requested constraint; exact version; Registry/source identity; release/asset identity; archive and packaged-manifest digests; dependency edges; and every Executor ID/runtime/protocol/platform artifact digest required by the host/build matrix. It contains no timestamps, credentials, absolute machine paths or mutable latest pointers.

Canonical ordering: Module keys and nested maps lexicographically; dependency arrays sorted by Module ID; platform arrays sorted by platform key. Write a sibling temporary file, flush and fsync where supported, validate by reading it back, then atomically replace. On resolution failure preserve previous lock bytes exactly. Build/install consumes exact lock entries and never performs SemVer upgrade. Only explicit add/update changes selected versions.

## 6. Assembly IR and scope semantics

Canonical IR is a versioned source-independent DAG plus structural invocation scopes.

- Parent/child containment defines lifecycle/scope ownership, not data dependency.
- Data edges exist only when structured params/conditions/results references point to another invocation's declared value.
- Siblings without data edges are eligible for parallel execution; declaration order never creates an edge.
- References are recursively extracted from nested objects and arrays. Multi-source fan-in is multiple incoming edges and waits for all required sources.
- Fan-out and deep descendants are first-class.
- Cycles, missing references, duplicate IDs, ambiguous symbols, incompatible types and illegal scope crossings fail with stable diagnostic codes and source locations.
- Detached Capability policy creates a child execution boundary. Parent results and parent-scope joins cannot depend on detached outputs. Detached work may consume materialized parent inputs but cannot create a parent wait edge.
- Compiler receives no closures/functions/runtime proxy objects; SDK references lower to stable IDs and paths.

## 7. Fixed Capability policy

The SDK owns one fixed contract; unknown keys are rejected:

```ts
type CapabilityPolicy = {
  execution?: { mode?: "wait" | "detach"; timeout?: string };
  retry?: {
    policy?: "none" | "fixed" | "exponential";
    maxAttempts?: number;
    initialBackoff?: string;
    maxBackoff?: string;
  };
};
```

Defaults: mode `wait`; no Capability-level timeout; retry `none`; `maxAttempts=1` including the initial attempt. Durations use a strict positive Go-duration-compatible grammar without calendar units. `maxBackoff` is valid only for exponential retry. `initialBackoff` is required for fixed/exponential retry when attempts exceed one. Proposed maximum attempts: 10.

Timeout bounds the whole invocation lifecycle including retry delays, not each attempt. Cancellation and timeout stop retries. Until a structured retryability contract is approved and implemented, policy retries ordinary invocation errors as the current engine does; do not imply transient-only retry behavior. Detached work is a separately tracked child execution; parent completion does not wait and parent outputs cannot reference it.

Policy is Capability definition data and contributes to Assembly identity. N.O.R.E.'s deployment-level durable wait deadline, maximum lifetime and timer polling remain separate. Executor params contain business input only.

## 8. Executor protocol V1

Semantic protocol identifier: `neuron/executor/v1`. Transport is a separate field.

| runtime.kind | transport | Lifecycle | V1 |
|---|---|---|---|
| process | stdio-json | One process, one request/response, then exit | Required |
| process | grpc | Persistent initialized worker/pool | Required |
| wasm | stdio-json | Fresh WASI instance per request; compiled module may be cached | Required |
| wasm | grpc | Not supported by current WASI Preview 1 backend | Not required |

JSON and gRPC share operation identity, input/output schema fingerprints, structured errors, retryability, deadlines, cancellation, invocation/attempt/delivery identity, idempotency context and resume/suspend semantics.

The one-shot process contract is one UTF-8 JSON request on stdin and exactly one JSON response on stdout. Stdout is protocol-only; stderr is diagnostic. The response matches request identity and contains exactly one result or structured error. N.O.R.E. validates params before dispatch and successful results before downstream use.

Persistent gRPC is a long-lived process worker. It advertises exact Module/Executor/artifact identity and its operation table before readiness, then supports multiple registered operations, health, cancellation, deadlines, concurrency/backpressure and graceful shutdown. Official SDKs are optional helpers; the protobuf service is the public contract and any language with a compatible gRPC implementation may implement it directly. A shell script is not expected to be a gRPC server.

The legacy CapabilityRuntime service remains available for already-installed packages during migration. New Module Executors use the new multi-operation service. A compatibility adapter may map a legacy single-handler runtime only through an explicit operation mapping; never infer mappings from a legacy capabilities list.

## 9. Migration matrix

| Current V1 implementation | V1 evolution treatment |
|---|---|
| `runtime.json` / `CapabilityRuntime` | Preserve and read through the current package reader; explicit conversion emits a new Module package. Never reinterpret the file as a Module manifest. |
| CapabilityRuntime archive | Preserve bytes/digest; explicit conversion emits a new Module package and new identity/digest. |
| `capabilityRuntimes` config | Deterministic migration to `modules`; preserve original until atomic write succeeds and report unresolved mappings. |
| Project `modules.localRoots` / legacy local-root spelling | Rename to `modules.localModules`; preserve normalized paths and report roots that do not resolve to Module manifests. | 
| Project top-level `builtins` access configuration | Migrate to `permissions`; keep runtime resource ceilings under `runtime.limits` and preserve prior effective restrictions. |
| `.neuron/capabilityRuntimes.json` | Import only when exact package/artifact digests are known; otherwise require explicit re-resolution and confirmation. |
| Existing build records | Read with the current reader; retain exact artifact references; never rewrite in place. |
| Existing CapabilityRuntime protocol | Keep the current service available for installed packages during the V1 transition; new Executor packages use `neuron/executor/v1`. |
| Durable executions | Continue using original registered Assembly/build artifact and historical generation; no in-place graph/policy rewrite. |
| Old CLI commands | Temporary deprecated aliases with replacement diagnostics; remove only after the V1 migration window and dependent projects are handled. |
| Existing TypeScript SDK | Evolve the SDK in place; preserve source compatibility where existing projects require it and document any intentional migration. |

## 10. Isolation and public interfaces

Every subsystem owns one cohesive responsibility, its canonical model and validation. Cross-subsystem access uses a documented public interface at real package, process, plugin or extension boundaries. Implementation types remain private.

Required boundaries include document codecs/loaders, canonical domain models, TypeSchemaCompiler, JSON Schema validator, Assembly source adapters/compiler/IR, Module builder, packager, Registry, Resolver, Installer, Store, Executor Runtime, transport adapters and CLI orchestration.

The dependency graph is acyclic. Assembly compiler/IR does not import Registry/network/Installer/process launch/WASM host code. N.O.R.E. does not import Module source-build tooling or Registry clients. TypeScript Compiler API types do not escape the TypeScript schema adapter. Transport adapters do not own business validation or retry policy. One authoritative implementation owns manifest decoding, path normalization, SemVer, schema validation, canonicalization, digest calculation, protocol encoding and environment construction.

Do not introduce interfaces for every helper. Interfaces represent stable subsystem boundaries and have contract tests/versioning rules. Cross-layer calls use explicit request/result/error models; mutable internal structs are not shared across packages. Adding a language, transport or hosting backend must not require rewriting Module contracts, Assembly IR or unrelated runtimes.

## 11. Security invariants

Registry metadata, manifests, schemas, archives, build output and Executor code are untrusted. Digest verification proves byte identity against an expected digest, not publisher authenticity/provenance. Credentials never enter manifests, lockfiles or build artifacts. Extraction rejects absolute/traversal paths, duplicate normalized paths, symlinks/reparse points, hardlinks, special files, path collisions and resource-exhaustion attacks. Build commands execute only after explicit user action in a controlled, allowlisted environment with bounded resources where enforceable. Installing prebuilt Registry packages never runs build commands. Runtime permissions are enforced by Executor Runtime backends; unsupported controls fail closed or are reported unenforced. Child environments do not inherit daemon secrets by default. WASM measurements are not quotas; limits must be enforced before claiming resource guarantees. Installer stages privately and atomically publishes verified immutable content. Exact lock/build digest is the only executable selection input; N.O.R.E. never resolves floating versions or downloads during execution.

Generation pins/GC remain governed by ADR-005. This ADR does not authorize GC or weaken crash-safe process/descendant lifetime requirements.

## 12. Review blockers

1. Module ID segment length/character policy.
2. Exact JSON Schema Draft 2020-12 V1 keyword/vocabulary and format-assertion profile.
3. TypeScript type mapping, unsupported-type diagnostics and compiler adapter version.
4. RFC 8785 dependency and schema/manifest canonical digest domains.
5. Executor overlay identity, merge/null/array semantics.
6. Executor tree digest encoding and executable-mode/platform metadata.
7. Registry priority, yanked releases and source override UX.
8. Retry attempt bound and duration grammar.
9. Protocol handshake, operation advertisement, idempotency and structured error details.
10. WASI ABI/target support and host capability declaration.
11. Script launcher/interpreter portability and external tool requirements.
12. Environment variable allowlist, secret injection and reserved namespace.
13. Assembly scope lowering and detached-child ownership.
14. Existing single-handler package mapping and its in-V1 compatibility window.
15. Public interface boundaries and dependency-cycle enforcement.
16. Security sign-off for build execution, archive limits and runtime permissions.

Until these are reviewed, this ADR and accompanying schemas are proposals, not accepted public contracts.
