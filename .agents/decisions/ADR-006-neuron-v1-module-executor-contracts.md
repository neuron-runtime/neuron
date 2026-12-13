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
| Source manifest | `neuron.module.yaml`, API `neuron/module/v1`. |
| Packaged manifest | `neuron.module.json`, API `neuron/module-package/v1`. |
| Protocol | `neuron/executor/v1` for Module Executors; the current CapabilityRuntime service remains supported during the V1 transition. |
| Assembly | Source-independent DAG with structural scopes and explicit value-reference edges. |
| Capability policy | Fixed SDK-owned policy on Capability definition, never Executor params or invoke options. |

## 1. Domain glossary and dependency direction

- **Module**: versioned immutable installable package; owns exports, dependency requirements and one or more Executor build targets.
- **Export**: stable public operation descriptor; owns canonical params/results schemas and routes to exactly one Executor ID plus operation ID.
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

Export names and Executor IDs are Module-local stable ASCII identifiers matching `[a-z][a-z0-9]*(?:[-_.][a-z0-9]+)*`; lowercase only. Operation IDs use the same grammar and are scoped to the Executor's advertised operation table. An Export references exactly one Executor ID and one operation ID. One Executor may advertise multiple operation IDs; several Exports may share one Executor.

Capability/invocation IDs are scope-local and case-sensitive. SDK TypeScript AST symbol inference supplies a default; explicit `Id(...)` is required when inference is ambiguous. Duplicate IDs within a scope fail compilation. Worker, attempt, delivery and invocation IDs are opaque runtime identities and never package identities.

### 2.3 SemVer and Registry behavior

Use SemVer 2.0.0. Exact requirements select exactly that version; ranges use standard SemVer range semantics. Prereleases are excluded unless the range explicitly includes a prerelease or the user opts in. For a range, select the highest compatible stable version. Build metadata does not affect precedence; normalized version text is preserved in the lock.

Registry returns candidates and immutable metadata only. Resolver performs version selection and transitive dependency resolution. Candidate ordering is deterministic by configured Registry priority and stable source identity, but priority cannot resolve a content conflict.

The same Module ID + version MUST have one package digest across sources. If sources report different archive or canonical packaged-manifest digests for that identity, fail with an integrity conflict; never silently select the higher-priority source. An explicit source override is a trust decision and does not rewrite an existing lock. Yanked versions are not newly selected by ordinary add/update; an existing exact lock remains installable if exact bytes remain available. Missing locked bytes are a hard error, never an implicit upgrade.

## 3. Manifest, Export schemas and packaging

Source manifest: `neuron.module.yaml`, `apiVersion: neuron/module/v1`, `kind: Module`. Packaged manifest: `neuron.module.json`, `apiVersion: neuron/module-package/v1`, `kind: ModulePackage`.

Each Export declares params and results exactly once using JSON Schema Draft 2020-12. Generated TypeScript facades derive static types from that schema; runtime validators consume the same normalized schema. Executor SDK registration advertises compatible schema fingerprints. A leaf Capability inherits Export schemas. Optional refinements may only narrow accepted inputs and strengthen output guarantees without changing the declared shape; they may not widen inputs, weaken outputs, add/remove fields or change field types.

Source Executor targets declare source directory, controlled build command/args, working directory, runtime kind, protocol and entrypoint. Paths are relative to Module root and must remain inside it after canonical resolution. Build execution is untrusted and requires a controlled environment, explicit environment allowlist and bounded resources.

Packaged manifests contain normalized metadata and immutable artifact records; source build instructions are omitted. Archive, packaged manifest and each Executor content tree have separate digest domains. Package verification checks every Export route against the Executor's advertised operation table; missing/duplicate operations fail.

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

Protocol identifier: `neuron/executor/v1`; gRPC and JSON transports share semantics.

Handshake/init identity includes protocol/features, Module ID/version, Executor ID, exact content digest, runtime kind and advertised operation table/schema fingerprints. Every invocation names operation ID and carries invocation ID, attempt ID, delivery/idempotency context, structured params and optional resume input. Responses distinguish result, suspension and structured error; errors carry stable code, retryability classification and safe message. Control plane supports cancellation/deadline propagation, health/readiness and graceful shutdown. Concurrency/backpressure is Executor-instance scoped; routing is process-scoped.

Server rejects unsupported protocol/features, mismatched Module/Executor/digest identity, unknown operations, schema mismatch and malformed envelopes before user code. The existing CapabilityRuntime service remains available for already-installed packages. New Module Executors use the `neuron/executor/v1` service. A compatibility adapter may map an existing single-handler runtime package to one explicitly documented default operation; no guessed mapping is permitted for multi-export packages. The two package formats are never parsed as one another.

## 9. Migration matrix

| Current V1 implementation | V1 evolution treatment |
|---|---|
| `runtime.json` / `CapabilityRuntime` | Preserve and read through the current package reader; explicit conversion emits a new Module package. Never reinterpret the file as a Module manifest. |
| CapabilityRuntime archive | Preserve bytes/digest; explicit conversion emits a new Module package and new identity/digest. |
| `capabilityRuntimes` config | Deterministic migration to `modules`; preserve original until atomic write succeeds and report unresolved mappings. |
| `.neuron/capabilityRuntimes.json` | Import only when exact package/artifact digests are known; otherwise require explicit re-resolution and confirmation. |
| Existing build records | Read with the current reader; retain exact artifact references; never rewrite in place. |
| Existing CapabilityRuntime protocol | Keep the current service available for installed packages during the V1 transition; new Executor packages use `neuron/executor/v1`. |
| Durable executions | Continue using original registered Assembly/build artifact and historical generation; no in-place graph/policy rewrite. |
| Old CLI commands | Temporary deprecated aliases with replacement diagnostics; remove only after the V1 migration window and dependent projects are handled. |
| Existing TypeScript SDK | Evolve the SDK in place; preserve source compatibility where existing projects require it and document any intentional migration. |

## 10. Security invariants

Registry metadata, manifests, archives, build output and Executor code are untrusted. Digest verification proves byte identity against an expected digest, not publisher authenticity/provenance. Credentials never enter manifests, lockfiles or build artifacts. Extraction rejects absolute/traversal paths, duplicate normalized paths, symlinks/reparse points, hardlinks, special files, path collisions and resource-exhaustion attacks. Build commands execute only after explicit user action in a controlled environment with pinned/recorded tools where practical. Runtime permissions are enforced by Executor Runtime backends; unsupported controls fail closed or are reported unenforced. Installer stages privately and atomically publishes verified immutable content. Exact lock/build digest is the only executable selection input; N.O.R.E. never resolves floating versions or downloads during execution.

Generation pins/GC remain governed by ADR-005. This ADR does not authorize GC or weaken crash-safe process/descendant lifetime requirements.

## 11. Review blockers

1. Module ID segment length/character policy.
2. JSON Schema Draft 2020-12 and RFC 8785 dependencies.
3. Executor tree digest encoding and executable-mode/platform metadata.
4. Registry priority, yanked releases and source override UX.
5. Retry attempt bound and duration grammar.
6. Protocol handshake, idempotency and structured error details.
7. Assembly scope lowering and detached-child ownership.
8. Existing single-handler package mapping and its in-V1 compatibility window.
9. Security sign-off for build sandbox, archive limits and runtime permissions.

Until these are reviewed, this ADR and accompanying schemas are proposals, not accepted public contracts.
