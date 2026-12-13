# Neuron V1 compatibility and migration matrix

- Branch: `compat-map`
- Inspected baseline: `94f600f7a540613aac174853ed092c8ea6073559`
- Related proposal: [ADR-006](../decisions/ADR-006-neuron-v1-module-executor-contracts.md)
- Related decision brief: [Executor operation-table decision brief](./executor-operation-table-decision-brief.md)
- Tracking gate: [Issue #20](https://github.com/neuron-runtime/neuron/issues/20)
- Status: coordinator analysis for Architect, Reviewer and Security; **not an approved migration contract**.
- Product version: Neuron remains V1. This is an in-V1 compatibility transition, not a new major-version track.

## 1. Executive finding

The current CapabilityRuntime system and the proposed Module/Export/Executor system are related, but they are not wire-, identity-, schema-, or package-compatible by renaming fields.

The current package manifest identifies one CapabilityRuntime artifact, its runtime backend, its transports/features, and a list of capability names. Its Execute request identifies an invocation but does not carry a public operation ID. The proposed Module model separates public Exports from executable Executors, permits one Executor to serve multiple named operations, and requires the running Executor to identify and validate those operations.

Consequently:

1. Existing CapabilityRuntime manifests, archives, installed generations, deployment records and durable executions must remain readable and executable during the transition.
2. A legacy package must not be reinterpreted as a Module package. Conversion creates a new package identity and new digest domain; it does not mutate the old artifact.
3. A single-handler legacy runtime can be adapted to one explicitly selected operation. A manifest listing multiple capability names does not prove that its handler implements independently addressable operations.
4. Existing schemas and Assembly build artifacts must be preserved. The current SDK already represents fan-in as separate incoming bindings, while restricting each individual target mapping to one source; this distinction and detached-scope behavior must be preserved rather than guessed.
5. Execution must continue to consume the exact immutable artifacts selected when the Assembly was built. No live execution may silently re-resolve a floating version or switch package format.

This report makes the compatibility implications concrete. It does not approve ADR-006, select the final migration window, or authorize a production loader, protocol, schema or CLI change.

## 2. Evidence baseline from the inspected repository

The matrix below is grounded in these current repository contracts:

- `shared/types/capabilityruntime/manifest.go`: `runtime.json`, `apiVersion: neuron/v1`, `kind: CapabilityRuntime`, one metadata identity/version, runtime backend/entrypoint/protocol, a `capabilities[]` list, feature declarations and platform artifact records. Authoring-time `build` and `artifact` hints are removed from the installed manifest.
- `shared/protocol/capabilityruntime/v1/capability_runtime.proto`: the current gRPC service has Initialize, Execute, Health and Shutdown. Initialize negotiates protocol/features and exchanges metadata. Execute carries params, execution/correlation/attempt/logical-operation identity and optional resume data, but no named Export operation.
- `shared/protocol/capabilityruntime/protocol.go` and the Go SDK: the legacy stdin/stdout JSON transport is one-shot and does not support suspend/resume.
- `packages/executor-sdks/golang/capabilityruntime.go`: Go exposes one Execute or ExecuteWithRequest handler per served runtime. Serve supports the gRPC worker path and the stdin/stdout JSON path.
- `packages/executor-sdks/dotnet/src/Neuron.Executor/ExecutorHandler.cs`: .NET exposes one Execute delegate. Its server uses the current gRPC service; it does not implement the legacy stdin/stdout JSON transport.
- `shared/types/capabilityruntime/resolved.go`: the current frozen dependency record is `ResolvedCapabilityRuntime`, carried under `resolved_capabilityRuntimes`. It records runtime type, requested/resolved version, registry, digest, launch information, features and capabilities. N.O.R.E. consumes frozen records; it does not resolve or install packages during execution.
- `packages/assembly-sdks/typescript/src/manifest.ts`: current Assembly output is `apiVersion: neuron/v1`, `kind: Assembly`, a Capability list and structured bindings, with optional Assembly params/result contracts. Each Capability includes its CapabilityRuntime declaration, params/results and optional config. Value references are structured.
- `packages/assembly-sdks/typescript/src/capability.ts`: the current per-Capability execution settings are `runtimeConfig.execution` and `runtimeConfig.retry`. The Assembly builder supports multi-source fan-in by emitting one incoming Binding per source Capability. Its narrower restriction is per mapping: one target parameter mapping may reference at most one Capability, so a single value mapping that combines two Capability results is rejected.
- `docs/MIGRATION.md`: documents existing project-config and TypeScript SDK transitions from the pre-Phase-16 layout. It is not a CapabilityRuntime-to-Module migration guide and does not establish the compatibility rules in this report.

The proposed side is described by ADR-006 and the draft source/package/lock schemas. Those documents remain proposals pending issue #20 approval.

## 3. Compatibility classifications

| Classification | Meaning | Required behavior |
|---|---|---|
| Preserve/read | Existing data can continue to be consumed by the current implementation. | Keep the current reader/runtime path; do not rewrite the artifact. |
| Deterministic with explicit mapping | A converter can produce a repeatable result after a human supplies missing identity or semantic information. | Require a mapping file/CLI input, show a dry-run plan, and make output deterministic. |
| Conditional adapter | A compatibility adapter can bridge a narrow, explicitly declared legacy shape. | Require an unambiguous one-operation mapping and preserve old transport limitations. |
| Manual migration | Current data lacks information required by the proposed contract. | Block automatic conversion and explain the missing information. |
| Prohibited implicit conversion | Reinterpretation would change identity, execution semantics, trust or durability. | Fail closed; retain the old record or require an explicit new build/release. |

No conversion class below means that the proposed contract is already approved.

## 4. Detailed compatibility matrix

| Area | Current V1 shape | Proposed V1 shape | Migration rule | Classification |
|---|---|---|---|---|
| Logical Assembly unit | Capability remains the named logical operation in an Assembly. | Capability remains the logical unit; it binds to an Export or a Neuron built-in. | Preserve Capability identity. Do not rename a Capability to Executor. Update only the implementation reference after it has an approved Export mapping. | Preserve/read |
| External package identity | CapabilityRuntime manifest uses `metadata.name` and `metadata.version`; names can use the current runtime naming grammar (for example, colon-separated names). | Module uses a canonical scoped ID such as `@scope/name` plus SemVer. | Require an explicit old-runtime identity → Module ID mapping. Do not mechanically replace colons with slashes or derive scope/repository identity from an artifact path. Check collisions before conversion. | Deterministic with explicit mapping |
| Package manifest | `runtime.json`, `kind: CapabilityRuntime`, current API version. One manifest describes one runtime artifact and its capability-name list. | Source `neuron.module.yaml` and packaged `neuron.module.json`; Module owns Export declarations, dependency requirements and Executor targets. | Keep the old parser. Emit a new manifest only through an explicit pack/conversion operation. Never parse `runtime.json` as `neuron.module.json`, even if fields happen to look similar. | Preserve/read; explicit conversion |
| Archive layout | CapabilityRuntime archive contains `runtime.json` and referenced artifacts at archive root; archive identity is tied to the existing format and digest. | Module archive contains the packaged manifest, Executor artifacts and proposed provenance records. | Repackage from verified source/artifacts. The resulting archive and manifest digests are new. Keep original archive bytes available for old locks, deployments and rollback. | Prohibited implicit conversion |
| Legacy capability list | `capabilities[]` is a list of capability names served by one runtime package. | Module Exports each have a stable name, schema and explicit Executor/operation route. | Treat the old list as advertised names, not proof of distinct operation dispatch. Require a per-name mapping and author confirmation. Do not generate one distinct operation ID per legacy capability automatically. | Manual migration |
| Legacy handler dispatch | Go Handler has one Execute or ExecuteWithRequest function; .NET ExecutorHandler has one Execute delegate. Execute does not receive a named operation ID. | One Executor may route multiple operation IDs; each Export selects one operation. | The safe adapter default is one explicitly declared compatibility operation (for example, `execute`) for a legacy handler. Multiple Exports may share that operation only when the owner explicitly confirms they are semantic aliases and their schemas are compatible. Otherwise split/modify the implementation and publish a new Executor. | Conditional adapter; otherwise manual |
| Runtime backend | Manifest `runtime.type` selects a backend such as process, WASM, container or remote; current support is checked by the runtime/host. | Executor Runtime is the distinct host/backend concept; it starts, supervises, limits and stops an Executor. | Preserve the backend choice as host metadata when supported. Do not relabel the executable itself as the backend. Unsupported backend features must be reported, not silently downgraded. | Conditional adapter |
| Entrypoint/build metadata | Runtime entrypoint is relative to the installed package root. Optional source `build.command` and `artifact.path` are authoring hints and are stripped from installed manifests. | Source Executor targets have controlled build commands, working directories, runtime kind, protocol and entrypoint; package manifests contain immutable artifacts, not source build instructions. | Resolve and validate every legacy path against the source/package root. Do not execute a legacy build command during discovery or installation. Conversion/build is an explicit user action in a controlled environment with environment allowlisting and resource limits. | Deterministic with explicit mapping; security approval required |
| Platform artifacts | `platforms` maps host platform keys to artifact names and optional SHA-256 values; release validation requires checksums. | Each Executor has platform-specific artifact records and an Executor content digest; Module package and packaged-manifest digests are separate. | Retain original platform bytes and verify existing checksums. Recompute the new digest domains from the converted package; never copy the old package digest into a new Executor digest field. | Conditional adapter |
| Artifact and generation identity | Current resolved record freezes runtime type/version/registry/digest and runtime launch information. Generation pinning is tied to the installed runtime generation. | Proposed identity separates Module package, packaged manifest, Executor content and Executor generation identities. | Keep old generation identity stable for every existing deployment. New Module installs get new catalog/generation identities and pins. Do not alias identities merely because the executable bytes happen to match; CAS deduplication is allowed only after the new digest contract is approved and verified. | Preserve/read; explicit new identity |
| Frozen deployment data | Execution config carries `resolved_capabilityRuntimes`; N.O.R.E. consumes exact frozen records without registry resolution or installation. | Build/lock records pin exact Module versions, package/manifest digests and each required Executor artifact/generation. | Keep reading legacy records. A converted build record must contain a complete explicit Module/Executor mapping and verifiable new digests. Never fill missing data with `latest`, current registry state or an unpinned local path. | Preserve/read; manual when incomplete |
| Project dependency configuration | Existing project config uses the current `capabilityRuntimes` shape. Existing filename discovery remains `neuron.config.json|yaml|yml`. | Proposed project config declares Modules and uses root-level `neuron.modules.lock`. | Keep file names and parse the old shape during the transition. Convert each dependency through an explicit identity/source map. Write the new config/lock atomically only after resolution and validation succeed; preserve the previous bytes on failure. | Deterministic with explicit mapping |
| Dependency lock/catalog | Current runtime pins/build metadata can include `.neuron/capabilityRuntimes.json` and frozen runtime records. | `neuron.modules.lock` is proposed as the sole mutable project Module dependency lock; build records may retain its digest but are not a second mutable catalog. | Import old pin data only when the exact package/artifact identities and digests are present and verifiable. If not, produce a dry-run unresolved list and require an explicit re-resolution decision. Never silently upgrade or overwrite the last valid lock. | Deterministic only with complete digests; otherwise manual |
| Registry/resolution | Current CapabilityRuntime resolution selects runtime packages using existing registry/source behavior. | Registry supplies candidates; Resolver applies Module requirements, priorities and the exact lock; Installer verifies/materializes exact bytes. | Keep the old resolver path for old projects/records. Do not share old and new resolution rules implicitly. A Module version with conflicting digests across sources must fail under the proposed immutable-identity rule. | Preserve/read; new resolver only after approval |
| Wire protocol | Current gRPC protocol is `neuron/capability-runtime-v1`; Go also supports one-shot `neuron/capability-runtime-v1-json`. Initialize negotiates protocol/features; Execute carries invocation data; Health and Shutdown manage lifecycle. | New Module Executors use proposed `neuron/executor/v1` semantics and handshake identity/operation metadata. The current CapabilityRuntime service remains supported during transition. | Keep the old service and transport adapters for installed legacy packages. Never infer that a legacy Initialize response advertises Module ID, Executor ID, operation table or schema fingerprints; those values must come from a trusted frozen compatibility descriptor. | Conditional adapter |
| Invocation operation identity | Current Execute has execution ID, correlation ID, attempt ID, logical operation ID, params and resume data, but no public Export operation ID. | Proposed request identifies the Executor operation and retains invocation/attempt/delivery identity and resume context. | Map only the explicitly configured legacy default operation. Preserve the distinction between public operation ID and logical invocation ID. Do not overload `logical_operation_id` as the operation name. | Conditional adapter |
| Error and retry semantics | Current response exposes a controlled error string; current runtime policy retry behavior is not a stable structured error taxonomy. | Proposed protocol uses structured errors with stable codes and retryability classification. | Translate legacy error text to a clearly marked legacy/unknown classification. Do not infer transient retryability from message text. Preserve current attempt-count and retry defaults until an approved compatibility rule says otherwise. | Conditional adapter |
| Features, suspend and resume | gRPC Initialize advertises features such as concurrent, streaming, cancellation and suspend. Execute supports additive resume data when negotiated. The JSON one-shot transport does not support suspend/resume. | New Executor protocol negotiates supported features with explicit operation/identity conformance. | Preserve old feature negotiation when invoking old artifacts. Do not advertise a capability on behalf of a legacy JSON runtime that it cannot implement. Translate suspend/resume only on the gRPC path where it was actually negotiated; keep the JSON limitation visible. | Conditional adapter |
| Go SDK | Current Go SDK exposes a single Handler and supports gRPC worker mode or stdin/stdout JSON mode. | New SDK surface must expose named Executor operations and the approved new protocol. | Provide a compatibility package/adapter while existing projects use the current SDK. Do not change the existing Handler's meaning in place. A new handler model must make operation registration explicit and test both transports as applicable. | Conditional adapter |
| .NET SDK | Current .NET ExecutorHandler exposes a single Execute delegate and gRPC transport. | New SDK surface must register named operations and implement the new protocol handshake. | Preserve the current gRPC server for old packages. Add a parallel compatibility layer or explicitly versioned handler surface after approval. Do not claim JSON transport support in .NET without implementing and testing it. | Conditional adapter |
| Export schemas | Current runtime manifest does not own params/results schemas. Assembly Capability manifests carry ports/rules, and SDK schema declarations can be type-only or runtime schema forms. | Each Module Export owns canonical params/results JSON Schema; generated SDK types and runtime validators derive from the same schema. | Extract schemas from existing Assembly/build metadata only where runtime rules are complete and consistent. Type-only declarations do not necessarily preserve runtime validation. Compare all uses of the same legacy capability across Assemblies; if definitions differ or are erased, require an author-supplied schema. | Manual unless schema evidence is complete |
| Assembly representation | Current Assembly manifest lists Capabilities and structured binding mappings/value references; params and results are optional. | Proposed canonical Assembly IR is a source-independent DAG with structural invocation scopes and explicit dependency edges. | Preserve existing registered/build manifests and their interpreter. Recompile only when the source can be lowered without changing dependency or scope semantics. Do not mutate historical Assembly bytes. | Preserve/read; conditional recompile |
| Fan-out/fan-in and scopes | Current SDK supports independent roots/fan-out and multi-source fan-in by emitting one incoming Binding per source. Each individual target parameter mapping may reference at most one source Capability. Detach is expressed in per-Capability runtime configuration. | Proposed IR supports multi-source fan-in, deep descendants and structural scopes; detached work has explicit child-execution semantics. | Preserve the existing separate incoming-binding representation and all-required join behavior. Do not flatten it into declaration order or combine distinct source references into one mapping. Keep the one-source-per-target-mapping constraint explicit. Detached execution boundaries require separate tests for parent joins, cancellation, durable restart and child ownership. | Conditional preservation |
| Per-Capability policy | Current SDK calls the settings `runtimeConfig` on the CapabilityRuntime declaration; fields include execution mode/timeout and retry policy/attempts/backoff. | Proposed API moves the fixed policy to `Capability.policy(...)`, structurally separate from Module export metadata and Executor params. | Convert the field values explicitly, preserving defaults and meaning. `maxAttempts` is total invocations, including the initial attempt; timeout bounds the whole invocation including retries/backoff. Do not move policy into Module Export or Executor params. Do not reinterpret retryability until a structured error contract exists. | Deterministic with explicit mapping; semantic approval required |
| Deployment-level wait policy | N.O.R.E. owns deployment-level durable wait deadlines, maximum lifetime and timer polling separately from per-Capability settings. | Same separation is required by the proposed contract. | Keep deployment-level settings in the deployment/engine configuration. Never merge them into Capability.policy or Executor params during conversion. Preserve exact persisted wait/timer state for in-flight executions. | Preserve/read |
| Built-ins | SDK core names include `neuron:core:set`, `http`, `command` and `filesystem`; these run in-process and are not registry-installed packages. | Neuron built-ins remain shipped by Neuron and are not external Module dependencies. | Keep built-ins outside Module resolution and lock entries. Map only through an explicit built-in descriptor/catalog. Do not wrap a built-in as a downloadable Module merely to fit a uniform data shape. | Preserve/read |
| Durable executions | Existing persisted executions and build/deployment artifacts refer to current Capability/CapabilityRuntime identities and generation pins. | New executions refer to Module/Export/Executor identities and exact immutable generations. | Existing executions continue on their original graph/build and pinned runtime generations until completion/retention policy permits cleanup. No in-place identity rewrite, package replacement, or generation collection while an old execution can still reference the generation. | Prohibited implicit conversion |
| CLI commands and public SDK | Existing commands and TypeScript APIs are documented in current guides; the repository already has a separate pre-Phase-16 migration guide. | Project/CLI/API terminology evolves toward Module, Export and Executor while Neuron remains V1. | Prefer temporary deprecated aliases with precise replacement diagnostics. Keep old aliases until the supported V1 migration window and dependent projects are addressed. Add new API entry points without changing the behavior of existing calls silently. | Deterministic with explicit migration |
| Provenance, credentials and trust | Legacy package metadata/checksums provide existing integrity signals, but they do not automatically satisfy the proposed provenance/authenticity contract. | Proposed package records have explicit provenance and security boundaries; digest verification proves byte identity, not publisher authenticity. | Preserve existing verification claims exactly; do not upgrade a checksum into a publisher-authentication claim. Credentials stay out of manifests, locks, archives and logs. The installer never launches untrusted legacy or Module code just to inspect metadata. | Manual/security review |

## 5. Explicit single-handler compatibility adapter boundary

A compatibility adapter can reduce the migration burden without pretending that the old and new protocols are identical.

The narrow safe shape is:

1. The installer/host reads the old manifest using the legacy parser and verifies its package/artifact using the old integrity rules.
2. A trusted, frozen compatibility descriptor records the explicit Module/Export/Executor mapping, legacy package identity/digest, selected platform artifact, legacy protocol and the chosen compatibility operation.
3. The adapter exposes the legacy handler as one named operation only. Its default operation name must be part of the approved contract, not inferred from an Export name.
4. The adapter translates new invocation identity into the old request fields without conflating operation ID with execution ID, attempt ID or logical operation ID.
5. The adapter preserves the exact feature limitations of the selected transport. The JSON path remains one-shot and non-suspending.
6. The adapter reports identity/schema/operation information from the trusted descriptor. It does not claim that the old binary advertised metadata it never sent.
7. A mismatched or incomplete descriptor fails closed before dispatch. No fallback to a different package/version/operation is permitted.

A legacy package whose manifest lists multiple capability names is **not** automatically eligible for this adapter. It can be adapted only after the owner declares whether those names are equivalent aliases for one handler or supplies a real operation-aware implementation. If names represent different behavior, build and publish a new Executor that receives and dispatches explicit operation IDs.

## 6. Conversion output and failure contract

A future converter should be explicit, dry-run-first and idempotent.

### Required inputs

- The exact legacy runtime manifest and archive/install identity.
- A mapping from each legacy runtime identity to a Module ID.
- A mapping from each legacy capability name to an Export name, schema source and Executor operation.
- A declaration of whether multiple capability names are semantic aliases or need separate operation implementations.
- The supported runtime backend/transport mapping.
- Exact artifact digests and platform coverage.
- Any missing Export params/results schema, policy defaults or source overrides.

### Required dry-run output

- Every source package and artifact selected, with verified legacy digest.
- Every Module, Export and Executor identity that would be emitted.
- The explicit mapping from legacy capability names to operation IDs.
- Schema provenance and any incomplete/type-only schema warnings.
- Runtime/transport and feature compatibility, including JSON suspend limitations.
- Existing lock/build/durable records that cannot be converted exactly.
- Security warnings for legacy build commands or untrusted metadata.
- A clear list of blockers; no output package is produced while blockers remain.

### Failure behavior

- Unknown or conflicting identity mapping: fail without changing files.
- Missing/invalid legacy artifact digest where exact bytes are required: require explicit re-resolution; do not invent a digest.
- Multiple capabilities with no operation mapping: fail closed.
- Missing Export schema or conflicting schema definitions: require author input.
- Unsupported backend/protocol feature: fail or keep the legacy execution path; never silently downgrade.
- Lock resolution or package verification failure: preserve previous lock/package state exactly.
- Converter interruption: leave old packages and records intact; publish new content only after validation and atomic staging succeeds.

The converter must not mutate the old archive, installed directory, current build record or durable execution. A converted Module is a new immutable package with a new identity.

## 7. Phased V1 migration sequence

| Phase | Work | Exit condition |
|---|---|---|
| A. Contract approval | Approve ADR-006, the operation-table recommendation, schemas, policy, identity/digest rules, adapter boundary and compatibility window. | Architect, Reviewer and Security sign-off; issue #20 acceptance criteria met. |
| B. Read compatibility | Add tests/fixtures proving old manifests, archives, frozen records and active generations remain readable. No write migration. | Old projects and durable executions continue to use their exact frozen artifacts. |
| C. New-format side-by-side | Add approved Module readers/builders/installers/protocol path alongside the legacy CapabilityRuntime path. | Both formats have separate parsers, identities, digest domains and tests. |
| D. Explicit conversion | Implement dry-run-first converter and compatibility descriptor. Require explicit mappings for all ambiguous semantics. | Deterministic, idempotent conversion with no unresolved operation/schema/identity blockers. |
| E. Project adoption | Migrate config/lock/build output for selected projects. Keep compatibility aliases and old packages available. | Converted projects build reproducibly from exact locks and execute after restart. |
| F. Deprecation decision | Review real migration coverage and the supported V1 transition window. | Explicit decision to retain or remove any legacy read/CLI/API path; no removal by assumption. |

No production code changes in Phases B-F are authorized by this report. They depend on Phase A approval.

## 8. Required migration and compatibility tests

1. Golden legacy source manifest, packaged archive, install record and frozen deployment record fixtures continue to parse and resolve through the legacy path.
2. A one-capability legacy gRPC package executes through the compatibility adapter and preserves params, result, timeout, execution/correlation/attempt/logical-operation IDs and resume behavior.
3. A Go legacy JSON package executes as one-shot and rejects/does not advertise suspend behavior.
4. The .NET legacy SDK continues to use gRPC; tests must not imply JSON support.
5. A legacy manifest with multiple capability names and no explicit operation map is rejected by the converter.
6. An explicit multi-name alias map is accepted only when operation/schema equivalence is declared and validated.
7. A genuinely multi-operation legacy implementation requires a new explicit dispatch implementation; operation IDs are passed through and tested.
8. Missing, conflicting, type-only and runtime-complete Export schemas produce distinct diagnostics.
9. `runtimeConfig` conversion preserves wait/detach, timeout scope, retry policy and total-attempt counting; deployment wait/timer policy remains separate.
10. Built-in descriptors never produce registry lock entries or external install attempts.
11. Old and new digest domains are tested independently; converting a package never changes the recorded digest of the original package.
12. A converted lock/build is reproducible from exact package/artifact digests and never selects a floating version at execution time.
13. Interrupted conversion preserves the old lock, package, build record and current installed generation.
14. Durable executions survive a host restart while retaining the exact legacy build and generation they started with.
15. Assembly fixtures cover single-source graphs, fan-out, multi-source fan-in through separate incoming bindings, rejection of a single mapping that combines multiple sources, and detached child scopes.
16. Cross-language Go/.NET protocol fixtures agree on identity, operation, feature and structured-error semantics after the new protocol is approved.

## 9. Decisions still required from the contract owners

- The exact legacy compatibility operation identifier and whether one operation may be shared by explicitly equivalent Exports.
- Whether old multi-capability packages receive a supported adapter window or must be rebuilt as Modules.
- The required Module ID mapping source for old colon-separated runtime names.
- Whether schema extraction from Assembly manifests is sufficient for any legacy project, and how type-only declarations are handled.
- The compatibility guarantees for old gRPC and JSON transports, including suspend/resume, feature negotiation and retry classification.
- The exact lock import rules when old pin records lack one of the new digest domains.
- How long old CLI commands, SDK declarations, package readers and installed generations remain supported.
- The owner-approved security controls for executing legacy source build commands during explicit conversion.

## 10. Scope and approval boundary

This report is documentation/review work only. It does not modify production runtime code, SDK public APIs, protocols, package readers, schemas, installation behavior, lockfile behavior or durable execution records.

ADR-006 remains proposed. The operation-table design remains a recommendation. Issue #20 remains open until the designated Architect, Reviewer and Security owners approve the complete contract and required deliverables. Neuron remains V1 throughout the transition.
