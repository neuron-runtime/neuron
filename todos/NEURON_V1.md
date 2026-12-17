# Neuron V1 — Architecture Evolution and Delivery Roadmap

> **Status:** Planned. This is an implementation backlog and public-contract proposal, not a statement that V1 behavior already exists.
>
> **Out of scope:** Neuron Studio. No Studio implementation, design, integration, UI or release tasks belong to this roadmap.

This roadmap is intentionally broader than a rename. It replaces the current Capability Runtime package model with a versioned Module and Executor model, establishes a machine-wide deduplicated store, makes project builds lockfile-driven, introduces operation-aware Executors, and replaces the current TypeScript graph-composition surface with typed invocation references.

---

## 1. Decisions and non-negotiable invariants

### 1.1 Canonical domain terminology

| Concept | V1 name | Meaning |
|---|---|---|
| Logical operation in an Assembly | **Capability** | A typed unit of work invoked by an Assembly. It is not an executable binary. |
| Installable package | **Module** | A versioned package containing a manifest, public exports, dependency metadata and one or more Executor artifacts. |
| Executable implementation | **Executor** | An implementation that serves one or more named operations through the Neuron Executor protocol. |
| Public Module operation | **Export** | A stable typed operation exposed by a Module and mapped to an Executor plus an operation identifier. |
| Host/backend | **Executor Runtime** or existing Provider concept | The mechanism that hosts an Executor, such as process or WASM. It is not the Executor itself. |
| Running host worker | **Executor Instance / Worker** | A live realization of an Executor in a selected runtime backend. |
| Distribution source | **Registry** | Answers where versions and immutable packages can be obtained. |
| Selection engine | **Resolver** | Applies constraints and lock state to decide which exact Module package is required. |
| Installation mechanism | **Installer** | Verifies and materializes immutable Module/Executor content into the store. |
| Machine content store | **Global Store** | Immutable content-addressed objects shared between projects and terminal invocations. |

**Do not rename Capability to Executor.** Capability remains the logical Assembly concept. Its implementation is selected through a Module export.

**Do not conflate Executors with Providers.** Process, WASM, Container and Remote are hosting/runtime backends. They start and supervise Executors; they are not distributable application Modules. Review whether the internal Provider type should eventually be named Executor Runtime, but keep that as a separate decision and never use Executor for both sides of the boundary.

### 1.2 Module identity and repository mapping

- A Module has a scoped package identity such as **@acme/custom-shipping**.
- The default GitHub mapping is exactly **@acme/custom-shipping → acme/custom-shipping**.
- The Module identity does not encode a nested source directory, Git path or Executor directory.
- One GitHub repository represents one Module identity and one version stream by default.
- A Module repository may contain multiple Executor source directories and build targets. The source manifest enumerates those targets; the packer builds them and publishes them together in one Module release archive.
- Executor source directory names are internal build-target identifiers. They are not additional Module identities and are not appended to a GitHub repository name.
- A registry may support explicit source overrides, but the override must map a complete Module ID to an owner/repository or local source. Do not infer an ambiguous subdirectory identity.

### 1.3 Project configuration and lockfile

Project configuration retains the `neuron.config.yaml` and `neuron.config.json` filenames. Every Neuron-owned document uses a lowercase `kind` and versioned `apiVersion`.

- Global user configuration: `apiVersion: neuron/config/v1`, `kind: user-config`.
- Project configuration: `apiVersion: neuron/project/v1`, `kind: project`.
- Assembly source/canonical document: `apiVersion: neuron/assembly/v1`, `kind: assembly`.
- Module manifest: `apiVersion: neuron/module/v1`, `kind: module`.
- Optional Executor overlay: `apiVersion: neuron/executor/v1`, `kind: executor`.
- Module lock: `apiVersion: neuron/module-lock/v1`, `kind: module-lock`.
- Provider runtime descriptor (if retained as a separately installed host artifact): `apiVersion: neuron/provider/v1`, `kind: provider-runtime`.

A nested `runtime.kind` is a different field: it selects a hosting backend such as `process` or `wasm`. Third-party tool manifests are not Neuron documents and do not receive Neuron kinds.

The canonical dependency lockfile is **neuron.modules.lock**, stored at the project root. It is the sole mutable project dependency pin source. Retire `.neuron/capabilityRuntimes.json` as an independent dependency catalog after migration. Build records may record the lock digest and exact immutable Module/Executor digests but must not become a second mutable dependency source.

### 1.4 Core architectural rules

**Public simplicity is a primary V1 product requirement.** The common project workflow must be achievable with one `neuron build` command. Users must not need to understand internal Resolver/Installer/Store stages, write repetitive Export routing, declare default protocol/runtime fields, or manually sequence local Module build/package/verify/install commands. Low-level controls remain available for publishers and advanced users, but they are not mandatory public ceremony. Prefer strong defaults and generated metadata over asking every project or Executor author to repeat implementation details. Do not trade away deterministic locks, schema validation, artifact verification or security for convenience.


- Source loaders produce a canonical Assembly representation. The compiler remains independent of TypeScript, YAML, GitHub and filesystem package layout.
- The compiler consumes typed Capability definitions and structured value references. It does not download, install, verify or launch an Executor.
- Registries discover and retrieve packages. Resolvers choose versions. Installers verify/materialize packages. Stores own immutable content. Executor Runtime backends host and execute Executors.
- A Module manifest is package metadata, not executable code. TypeScript imports expose typed metadata references; they never import native executables or run Executor code in the Node build process.
- The global store is content-addressed. Module names and versions are catalog identities; immutable package and Executor bytes are deduplicated by digest.
- Every executed artifact is selected by an exact digest from the project lock/build artifact, not by re-resolving a floating version inside N.O.R.E.
- External Executors are untrusted code. A GitHub release is a distribution source, not proof of authenticity.
- A registry cache hit is not proof that bytes are valid. Verify the stored object against its digest before treating it as reusable.
- Replacement is transactional. Never delete the last-known-good Module or Executor before a replacement has passed validation and can be atomically activated.
- Garbage collection is reachability- and pin-based. Time-to-live and file modification time are not proof that code is unused.
- Declaration order in TypeScript does not imply execution order. Dependencies are derived from explicit result/parameter references and structural invocation scopes.
- Fan-out, deep descendants and multi-source fan-in are first-class graph features.
- The public SDK uses factory functions. Definition classes and graph internals remain implementation details.
- Every subsystem has one cohesive responsibility and a documented public interface at real package, process, plugin or extension boundaries. Internal implementation types remain private.
- Keep dependency direction acyclic. Assembly compilation does not import Registry, Installer, process launch or WASM hosting; N.O.R.E. does not import Module build tooling or Registry clients.
- One authoritative implementation owns manifest decoding, schema validation, path normalization, SemVer, canonicalization, digest calculation, protocol encoding and environment construction.
- TypeScript Compiler API types remain isolated behind the TypeSchemaCompiler adapter; they do not leak into canonical Module models, Assembly IR or N.O.R.E.
- Do not create interfaces for every helper. Public interfaces represent actual subsystem boundaries and have contract tests and compatibility rules.
- Executor SDKs are optional. A valid Executor may be a native binary, script, managed application or WASM module and must not require a Neuron SDK.
- Executor application handlers must not inspect Neuron protocol versions, runtime kinds, transport names or reserved environment variables. The host adapter owns envelope negotiation and lifecycle; SDK helpers hide it. The SDK-free one-shot JSON contract remains intentionally small.
- Do not expose implementation-only protocol, transport or backend selection as required Module authoring fields. The builder derives process/WASM metadata from artifact/build-target information; one-shot JSON is the default.
- Do not introduce a global steps object, bind(), after(), positional chaining, dependency-name strings or callback mapping APIs as replacements for the current DSL.

### 1.5 Canonical architecture

~~~text
Project source
  ├── neuron.config.yaml
  ├── neuron.modules.lock
  ├── Assembly TypeScript/YAML
  └── local Module source directories
          │
          ▼
Language loader / TypeScript SDK build adapter
          │
          ▼
Canonical Assembly IR (source-language independent)
          │
          ▼
Validation + DAG compilation
          │
          ▼
Build artifact with exact Module / Executor digest references
          │
          ├──────────── Registry: discover and retrieve
          ├──────────── Resolver: select exact locked package
          ├──────────── Installer: verify and materialize
          ▼
Machine-wide content-addressed store
          │
          ▼
N.O.R.E. Executor Runtime backend
  ├── Process
  ├── WASM
  ├── Container (when implemented)
  └── Remote (when implemented)
          │
          ▼
Executor worker routes Module export operation
          │
          ▼
Invocation result / error / suspension
~~~

---

## 2. Target project and Module layouts

### 2.1 Project layout

~~~text
release-pipeline/
├── neuron.config.yaml
├── neuron.modules.lock
├── package.json
├── tsconfig.json
├── assemblies/
│   ├── release-gate.ts
│   ├── release-publish.ts
│   └── upstream-status.ts
├── modules/
│   └── release-automation/
│       ├── neuron.module.yaml
│       ├── README.md
│       ├── executors/
│       │   ├── release-domain/
│       │   │   ├── go.mod
│       │   │   ├── cmd/executor/main.go
│       │   │   └── internal/release/
│       │   └── repository-client/
│       │       ├── go.mod
│       │       └── main.go
│       └── tests/
│           └── module-contract.test.ts
├── fixtures/
│   └── release.json
└── .neuron/
    ├── manifest/
    ├── builds/
    ├── generated/
    │   └── modules/
    │       └── @acme/release-automation/
    │           ├── index.d.ts
    │           └── index.js
    └── cache/
~~~

The generated facade under .neuron/generated/modules is metadata and type-resolution material only. It is not a second copy of the Module's Executor binaries. Project build records refer to immutable content in the machine store.

The project package manager continues to manage ordinary JavaScript dependencies. Neuron must not silently overwrite pnpm/npm-owned node_modules contents or replace an existing tsconfig.json. The Module facade resolver must be integrated with TypeScript and Jiti through a managed, reproducible resolution layer.

### 2.2 Module source repository layout

A standalone Module repository can look like this:

~~~text
custom-shipping/
├── neuron.module.yaml
├── README.md
├── LICENSE
├── executors/
│   ├── shipping-core/
│   │   ├── neuron.executor.yaml  # optional Executor-only override
│   │   ├── go.mod
│   │   ├── cmd/executor/main.go
│   │   └── internal/shipping/
│   └── label-renderer/
│       ├── go.mod
│       └── cmd/executor/main.go
├── schemas/
│   └── shared.json
├── tests/
│   ├── contract/
│   └── integration/
└── dist/
    └── generated by neuron module pack
~~~

One Module may expose several operations from one Executor, and may package additional Executor targets for operations with different deployment/runtime requirements.

Example:

- shipping.reserve and shipping.cancel both route to Executor shipping-core, using different operation identifiers.
- shipping.render-label routes to Executor label-renderer.
- All exports belong to Module @acme/custom-shipping.
- One GitHub release for the Module contains the Module manifest and all platform artifacts for both Executors.

### 2.3 Example project configuration

~~~yaml
apiVersion: neuron/project/v1
kind: project
name: release-pipeline
version: "2.0.0"
lang: typescript

assemblies:
  - name: release-gate
    entry: assemblies/release-gate.ts
    default: true
  - name: release-publish
    entry: assemblies/release-publish.ts
  - name: upstream-status
    entry: assemblies/upstream-status.ts

modules:
  dependencies:
    "@acme/release-automation": "^1.4.0"
  localModules:
    - "./modules"
  registries:
    - name: local
      url: "./modules"
    - name: github
      url: "https://api.github.com"
  defaultRegistries:
    - local
    - github

runtime:
  workers:
    max: 4
  limits:
    maxFileReadBytes: 1048576
    maxCommandOutputBytes: 65536
    maxHTTPResponseBytes: 262144
    defaultTimeout: "20s"

permissions:
  filesystem:
    roots: ["fixtures"]
  command:
    allowedExecutables: ["/usr/bin/env"]
  http:
    allowedHosts: ["api.github.com"]
~~~

Configuration details:

- modules.dependencies contains human-maintained version constraints. The lockfile resolves them to immutable exact packages.
- modules.localModules lists local Module source directories or discovery globs. Each entry resolves to a Module root (or a directory whose immediate child directories contain Module roots). The conventional ./modules directory is discovered automatically when present.
- modules.registries declares available package sources.
- modules.defaultRegistries supplies deterministic priority for dependencies without explicit source policy.
- Relative paths are resolved from the directory containing the selected neuron.config.*.
- permissions configures project-granted access for Neuron-provided host operations; it is not a list of Executor kinds. Runtime resource ceilings belong under runtime.limits.
- Project runtime settings and permissions remain project concerns. They are not copied into Module Executor packages unless they are part of the Executor's declared portable contract.
- A local Module discovered under modules.localModules can satisfy an Assembly import without a separate neuron module add step. Registry dependencies are declared in modules.dependencies or added with the convenience CLI.

---

## 3. Module manifest, Executor overlays and package contract

### 3.1 One Module document

`neuron.module.yaml` and `neuron.module.json` are alternate serializations of the same document, using `apiVersion: neuron/module/v1`, `kind: module`, one field model and one JSON Schema. They are not separate source and package manifests and there is no `ModulePackage` kind/schema.

Exactly one of the two files may exist at a Module root. Both present is an error. YAML is the default authoring format; JSON is supported as an alternative. Both decode to one canonical Module model and canonical manifest digest.

Packaging writes the same Module document as `neuron.module.json`, with resolved artifact paths, platform targets and verified digests populated. The archive contains that one manifest, all declared artifacts, generated schema resources and optional provenance. It does not introduce a second manifest type. Build instructions remain in the source document for authoring but are not executed by consumers installing a prebuilt archive.

### 3.2 Executor overlay

The Module's `executors.<id>` entry is the default Executor configuration. An optional `neuron.executor.yaml` or `neuron.executor.json` uses `apiVersion: neuron/executor/v1` and `kind: executor`; it overlays only the matching Executor's build, artifact, runtime, launcher, platform and environment declarations.

It cannot override Module identity/version, dependencies, Exports, schemas, routes or operation IDs.

Merge rules are deterministic: recursively merge objects; arrays replace; missing fields inherit; explicit null is rejected unless the field schema permits it; then validate the effective result. Freeze the resolved configuration into the packaged Module manifest. N.O.R.E. never searches for authoring overlays at execution time.

### 3.3 Export and Executor contract

Every Export has a stable public name, exactly one input contract and one output contract. Use one Module-level `types: ./contracts.ts` source and refer to ordinary exported TypeScript type names:

```yaml
types: ./contracts.ts
defaultExecutor: release-core

exports:
  validateRelease:
    input: ValidateReleaseParams
    output: ValidateReleaseResult
  aggregateArtifacts:
    input: AggregateArtifactsParams
    output: AggregateArtifactsResult
    executor: release-aggregate
```

The common case is one Executor: omit `defaultExecutor` and per-Export `executor`; the sole Executor is used automatically. With multiple Executors, set `defaultExecutor` once and override only Exports routed elsewhere. The operation ID defaults to the Export name; use an explicit `operation` only for an existing implementation whose handler name differs. Non-TypeScript Modules use inline JSON Schema objects or local schema references in the same `input`/`output` positions. Do not require nested `typescript: { source, export }` objects on each Export.

Every Executor has a stable Module-local ID, source or prebuilt artifact declaration, optional build recipe, artifact output, optional launcher/interpreter, platform target and runtime environment requirements. Build is optional: support compiler-built artifacts, manually built artifacts and build-free scripts/prebuilt binaries. Never infer artifact output from a language name or file extension alone.

The default build/package flow derives runtime metadata: native executables and launched applications use the process backend; recognized WASI targets/artifacts use the WASM backend. The packaged manifest and lock record the resolved backend/ABI. Authors do not normally set `runtime.kind`, protocol version or transport manually. V1 protocol semantics are fixed; one-shot JSON is the default transport.

### 3.4 JSON Schema as the only cross-language data contract

JSON Schema Draft 2020-12 is the authoritative representation for Export params and results. Use ordinary JSON Schema, not a Neuron-specific schema DSL. The common authoring form uses `type`, `properties`, `required`, `additionalProperties`, `items`, `enum`, bounds, lengths and patterns. Larger contracts use local packaged `$ref` resources only; no remote schema retrieval at runtime.

TypeScript Module authors may reference an exported interface/type by source file and symbol. A TypeScript Program/TypeChecker adapter generates Draft 2020-12 JSON Schema at build time. Interfaces are erased at runtime, so runtime reflection is not acceptable. Require `strictNullChecks`; resolve imports/re-exports; support JSON-compatible primitives, literals, object properties, optional properties, arrays, tuples, records, unions, supported intersections, enums and recursive named types using local `$defs`/`$ref`. Reject unsupported constructs such as `any`, `unknown`, `undefined`, `bigint`, `symbol`, functions, methods and arbitrary class instances unless an explicit JSON Schema is supplied. Do not silently widen unsupported types.

TypeScript schema builders are optional. Type/interface declarations automatically generate schemas; builders remain available for composite Assembly contracts and checked runtime refinements. An Export-backed Capability inherits its generated static types and exact runtime schema; it does not restate them. A refinement cannot change field types, widen accepted params, weaken result guarantees or alter required/optional fields.

V1 validator profile:

- Dialect: Draft 2020-12; unknown dialects/vocabularies are rejected.
- `properties` validates present members; only `required` makes a member mandatory.
- Optional and nullable are independent. Null must be explicitly permitted with a null type/union; missing is not null.
- `additionalProperties: false` rejects undeclared members. Defaults do not insert values and validation performs no coercion.
- `items`, array bounds, enum/const, numeric bounds, string lengths and ECMA-262 patterns have identical cross-language semantics.
- `oneOf`, `anyOf`, `allOf`, `not`, formats and custom keywords are supported only as explicitly listed in the versioned profile and conformance corpus. Format assertion is fixed by policy; unlisted formats are annotations.
- `$defs` and `$ref` are local to packaged schema resources. Resolve and validate references at Module build/pack; reject network, traversal and unresolved references.
- Canonicalize schema documents using RFC 8785 after approved normalization. Preserve semantically ordered arrays. Fingerprints use SHA-256 with dialect/profile domain separation; params and results have separate fingerprints.
- Build validates schema syntax/profile/references. Assembly compilation performs static compatibility checks where possible. N.O.R.E. validates actual params before dispatch and successful results before downstream use. Executor-side validation is optional.
- A shared valid/invalid JSON instance corpus must pass in every first-party validator. Cover required/optional/nullable, additional properties, numeric boundaries, Unicode, regex, recursive refs, combinators, formats, defaults, duplicate keys and malformed JSON.

### 3.5 Runtime, transport, scripts and WASM

The V1 semantic protocol is fixed as `neuron/executor/v1`; it is not a user-selected per-Executor option. One-shot JSON over stdin/stdout is the default transport. The build/packaging pipeline records the resolved process/WASM backend and ABI metadata from build-target and artifact information. The source Module should not require a `runtime.kind`, `protocol` or `transport` declaration for the normal case.

| Resolved backend | Default transport | V1 lifecycle |
|---|---|---|
| Process (native, managed, script) | One-shot JSON | Fresh process, one request/response, exit |
| WASM/WASI | One-shot JSON | Fresh WASI instance per request; compiled module may be cached |
| Process (advanced worker mode) | Persistent gRPC | Optional long-lived worker, multiple operations |
| WASM/WASI | gRPC | Not required; current WASI Preview 1 backend has no gRPC socket transport |

One-shot JSON uses stdin/stdout; stdout is protocol-only and diagnostics go to stderr. The host adapter validates the full envelope and Export schemas. Business handlers receive the operation and typed params and return a result or structured error; they do not inspect protocol versions, runtime kinds or transport names. A one-Export Executor may omit operation dispatch and simply process its params. A multi-Export Executor dispatches on the Export name (or an explicit advanced operation alias).

Persistent gRPC is an optional advanced process-worker mode. The SDK owns protocol negotiation, identity metadata, readiness, health, deadlines, cancellation, concurrency/backpressure and graceful shutdown behind its server helper. Business handlers register operations and do not branch on a socket variable or transport mode. Direct implementation of the gRPC service remains possible for advanced users; it is not the expected path for ordinary Executors. A shell script is normally a one-shot Executor.

WASM uses the same one-shot JSON contract through WASI stdin/stdout. The current WASI Preview 1 backend does not support persistent gRPC. WASM artifact identity includes target and WASI ABI/profile; a generic `wasm32-wasi` label is insufficient when ABI generations or host imports differ.

Scripts are first-class process artifacts. Declare an explicit interpreter/launcher and arguments. A POSIX shell script is not Windows-portable without a supported shell environment. Declare external tool requirements and fail clearly when unavailable.

### 3.6 Build and platform artifact contract

Build is optional. Support (1) Neuron-managed local build, (2) manually built artifact at the declared output path, and (3) build-free script/prebuilt artifact. All converge on the same verification and packaging process.

Use command plus argument array, controlled working directory and explicit build-environment allowlist; do not interpolate shell strings by default. Build scripts and compiler plugins are arbitrary code and run only after explicit local build action. Installing a prebuilt Registry package never executes its build command.

Native artifacts identify OS, architecture and ABI/runtime requirements. WASM artifacts identify target, WASI ABI and imports/capabilities. Script artifacts identify host OS and interpreter requirements. Managed apps declare external runtime or self-contained deployment. A Module may package several platform artifacts; selection is deterministic and unsupported targets fail rather than falling back.

Artifact records include normalized relative path, target identity, digest, executable mode and launcher/runtime requirements. Archive, Module manifest, schema and Executor tree digests are separate domains. Tree identity includes normalized paths, file types, executable permissions and bytes.

### 3.7 Environment contract

Separate build environment, Executor application environment and Neuron-reserved runtime environment.

- Build variables are explicitly allowlisted and used only during local build.
- Application variable names/requirements may be declared in the Module; actual values come from deployment/project configuration or secret providers.
- Reserved runtime variables use `NEURON_EXECUTOR_*`; exact names are versioned in the protocol contract.
- Invocation data belongs in protocol envelopes, not environment variables.
- User variables cannot override reserved names. Child processes receive a clean allowlisted environment; daemon secrets are not inherited by default.
- Never package secret values or emit them in logs, locks, manifests or errors.
- The same environment policy applies to one-shot JSON and persistent gRPC workers. WASM receives only explicitly granted environment values.

### 3.8 Package validation

The builder, packager, Registry and Installer validate:

- API version, lowercase document kind and the single-manifest rule.
- Module ID and exact SemVer.
- Unique Export names, Executor IDs and Executor-local operation IDs.
- Every Export-to-Executor and Export-to-operation route.
- Overlay identity, deterministic merge and post-merge schema validation.
- Schema dialect/profile, local references and params/results presence.
- Source and artifact path confinement; reject absolute/traversal paths, symlink/reparse escapes, special files, duplicate normalized paths and case collisions.
- Every required platform artifact, digest and executable mode.
- Runtime kind, transport, WASI ABI and launcher compatibility.
- Archive digest, canonical manifest digest and each Executor tree digest as distinct values.
- Package identity matching the requested Module ID/version.

Digest verification proves byte identity, not publisher authenticity. Provenance/signature policy is separate.


## 4. Registry resolution and neuron.modules.lock

### 4.1 Responsibilities

A Registry answers which Module versions exist, returns immutable metadata for an exact version, identifies the canonical archive/content and supplies source/release identity. A Registry does not choose a version to satisfy a dependency range.

The Resolver chooses the version satisfying every requested constraint, decides which configured Registry/source is authoritative, resolves the transitive dependency graph and determines whether exact content is already stored locally.

The Installer downloads or reads the exact package, verifies its digests and archive structure, reconciles the manifest and commits immutable content atomically.

The Store determines whether the exact Module or Executor digest exists, verifies that it is complete, tracks all references and pins, and determines whether it may be collected.

### 4.2 Registry sources

Initial adapters:

1. **Local Registry** — directory-backed Module catalog for local development, offline work and CI.
2. **GitHub Registry** — release-driven distribution. By default @scope/name resolves to repository scope/name.
3. **Future adapters** — OCI/ORAS or other registries can implement the same contract; do not couple the Resolver to GitHub or a particular package manager.

For GitHub, repository lookup uses the complete Module ID or explicit source override. A release tag corresponds to one exact Module version. Release metadata must expose package digest information without requiring every binary to be downloaded merely to compare candidate versions. Legacy release assets may be read through a bounded migration adapter, but the V1 path must not continue the current runtime.json fallback model.

A same-version release with a changed digest is an integrity conflict. It must never silently replace an installed immutable package.

### 4.3 Resolver algorithm — dependency selection

This path is used by neuron module add and neuron module update.

1. Parse the full scoped Module identity and optional SemVer constraint. The parser must distinguish the leading @scope marker from an optional version suffix.
2. Read the requested dependency and source/Registry policy from neuron.config.*.
3. Query configured registries in deterministic priority order for candidate versions and immutable metadata.
4. Validate candidate versions and package metadata before selection.
5. Apply SemVer selection in the Resolver, not in the Registry.
6. Exclude prereleases by default unless the constraint or explicit option requests them.
7. Select the highest compatible stable version by default. Exact version requests select only that version.
8. If multiple registries provide the same Module version, compare immutable package digests. A different digest for the same Module/version is not a harmless mirror difference; fail or require an explicit source/trust decision.
9. Apply deterministic Registry priority only when candidate identity and digest are consistent.
10. Resolve transitive dependencies recursively; detect cycles; produce a stable dependency graph and lock order.
11. Write neuron.modules.lock atomically only after the complete graph has resolved and every chosen package digest is known.
12. If selection fails, preserve the previous valid lockfile byte-for-byte.

### 4.4 Resolver algorithm — locked install/build

This path is used by neuron module install and neuron build.

1. Read and validate neuron.modules.lock before contacting a Registry.
2. Resolve exact Module ID, version, package-manifest digest, archive digest and Executor content digests from the lock.
3. Look up the exact package in the machine-wide store. Verify its recorded digest and actual content before accepting a hit.
4. If the package is already present, do not download it, re-extract it, copy its binaries or create a second installed directory. Reuse its immutable store path and add only the required reference metadata.
5. If the archive is absent but all required canonical manifest and Executor content objects already exist by digest, reconstruct the local view using those objects. Do not re-download existing Executor bytes.
6. If some required objects are absent, fetch only missing objects when the Registry supports safe digest-addressed retrieval. If the Registry publishes only one package archive, download it once and reuse already-present Executor content objects during materialization.
7. Verify archive digest, package manifest digest, every extracted Executor digest and final installed-tree identity.
8. Stage new objects separately and publish atomically. Do not expose partially installed packages to a build or direct invocation.
9. Under --offline, never access a Registry. Missing exact content results in an explicit lockfile/digest error; it must not choose a different installed version.
10. A project build does not opportunistically upgrade a SemVer range. Only an explicit module add/update action changes the selected version in the lock.

### 4.5 Deduplication identity and policy

| Identity | Example key | Purpose |
|---|---|---|
| Module package | Module ID + version + package digest | Versioned package/source identity |
| Canonical Module manifest | SHA-256 of normalized manifest | Export and dependency metadata |
| Archive | SHA-256 of compressed archive bytes | Transfer integrity |
| Executor artifact/tree | SHA-256 of canonical installed Executor tree | Reusable executable content |
| Executor generation | Module/Executor logical identity + version + content digest | Lifecycle, active pointer and pin scope |
| Operation | Module export name + Executor operation ID | Selects the handler for an invocation |

Required behavior:

- Installing a Module whose package digest is already in the store must not download or re-install it.
- Installing a Module whose archive digest differs but whose normalized Executor content digests are already present must reuse the existing Executor objects.
- Two Modules that share an identical Executor content digest must point to one global content object.
- Several exports mapped to the same Executor must not result in multiple binary installations or worker pools solely because export count is greater than one.
- Several projects using one Module must not clone its binary content into project directories.
- A global install and a project install of the same locked package must refer to the same immutable content.
- Same Module/version with different content digest must be represented as a distinct immutable generation only under an explicit policy; it must never overwrite or invalidate an already locked/running generation.
- The current ResolveMany deduplication by only logical type is insufficient. Deduplication must include Module identity, version constraint, source policy and digest as applicable. Conflicting requirements must be merged or rejected, never silently ignored.

### 4.6 neuron.modules.lock contract

The lockfile must be rooted alongside neuron.config.*, deterministic, canonical, diff-friendly and atomically written. It must not contain timestamps, transient paths, credentials or machine-specific absolute paths. It must include direct/transitive constraints, exact resolutions, Registry/source, release/asset identity, archive/manifest digests, dependency graph and every Executor artifact digest needed to execute the Module.

Proposed shape:

~~~yaml
lockVersion: 1
project:
  name: release-pipeline
  version: "2.0.0"

modules:
  "@acme/release-automation":
    requested: "^1.4.0"
    version: "1.4.0"
    source:
      type: github
      repository: "acme/release-automation"
      release: "v1.4.0"
      asset: "acme-release-automation-1.4.0.neuron-module.tar.gz"
    registry: github
    archive:
      sha256: "sha256:..."
    manifest:
      sha256: "sha256:..."
    dependencies: {}
    executors:
      release-domain:
        protocol: neuron/executor/v1
        artifacts:
          linux-amd64:
            sha256: "sha256:..."
          darwin-arm64:
            sha256: "sha256:..."
      repository-client:
        protocol: neuron/executor/v1
        artifacts:
          linux-amd64:
            sha256: "sha256:..."
~~~

Final schema may use JSON or YAML, but it must support the same fields and canonical semantics. Do not store only a version string: the lock must identify the exact bytes required to execute the Module.

### 4.7 Build and registration freeze

- neuron build uses the lock to produce a closed set of Module exports and exact Executor digests for every Assembly.
- The registered Assembly/build artifact references exact Module and Executor content identities.
- N.O.R.E. receives frozen runtime requirements and never performs Registry selection or package downloads.
- Build records may retain their immutable Assembly artifact and lock digest for historical recovery; they must not create a second authoritative dependency pin file.
- Historical durable executions continue to reference the exact artifact generation they were created with, even after the project updates its lockfile.

---

## 5. Global Module / Executor store and cache hygiene

### 5.1 Target store layout

Proposed machine-wide layout:

~~~text
~/.neuron/
├── config.yaml
├── modules/
│   ├── catalog/index.json
│   ├── references/projects/
│   └── generated/
├── store/
│   └── sha256/
│       ├── 0a/<digest>/
│       └── f1/<digest>/
├── executors/
│   └── generations/
│       └── <module-or-executor-key>/<version>/
│           ├── active.json
│           └── <content-digest>/install.json
├── providers/
└── cache/
    ├── downloads/
    ├── builds/
    ├── manifests/
    └── typescript/
~~~

The exact physical layout can change during implementation, but the semantic separation cannot:

- CAS objects are immutable bytes/content trees.
- Module catalog entries map logical Module/version/source identity to a verified manifest/package digest.
- Executor catalog entries map Module exports to Executor identity and one immutable artifact digest per platform.
- Project references are small metadata relationships, not binary copies.
- Build/download/TypeScript caches are regenerable and are not the Module store.
- Provider/Executor Runtime artifacts remain separate from application Module/Executor content unless the architecture decision explicitly changes that boundary.

### 5.2 Idempotent install and reuse

The installation path must expose one authoritative operation equivalent to EnsureObject(digest, source).

- Compute or validate the expected digest before materializing content.
- Check the global CAS for that exact digest before download, extraction, copying or installation.
- Validate the existing install record and actual content hash; a catalog row alone is not enough.
- Return the already installed immutable path when a verified object exists.
- Do not copy Executor binaries into project folders or another Module package directory.
- If a new Module references an Executor digest already stored, only add the Module/export reference metadata.
- Use per-digest concurrency locks so simultaneous installs of the same digest converge on one object.
- Stage into a private temporary directory, verify all files, then atomically publish the immutable object and update catalog references.
- If a stage fails, remove only the incomplete stage. Do not damage an active generation.
- Detect truncated, corrupt or mismatched objects and fail closed; quarantine only through a documented repair flow.
- Record size, platform, digest, source, verification state and install origin so users can inspect the store.

### 5.3 Local Module install without a project

The following must work from any directory and must not load a project config:

~~~bash
neuron module install --global ./modules/custom-shipping
~~~

Semantics:

1. Resolve the source path to an absolute path.
2. Read and validate its neuron.module.yaml.
3. Build every declared Executor target for the requested host or configured platform matrix.
4. Create the canonical packaged manifest and Module archive.
5. Verify all archive and Executor digests.
6. Check whether the Module package and each Executor content digest already exist in the global store.
7. Reuse verified objects; do not duplicate/copy an Executor already installed by digest.
8. Register the Module/version/export catalog entries globally.
9. Report which Module/package/Executor content was newly added and which content was reused.
10. Do not change a current project lockfile because the command is global and project-independent.

An explicit global local install should make the Module available for direct invocation from another terminal and for a project to lock as a dependency. The global catalog must record that it was locally built/installed, and distinguish this from a GitHub release.

### 5.4 Cache clean versus garbage collection

**Cache cleanup** removes regenerable material only: abandoned download staging, rebuildable build intermediates, regenerable TypeScript facade/build caches and temporary extraction directories not owned by an active transaction. It must not delete verified immutable Module or Executor objects merely because they are old.

**Garbage collection** removes immutable content only after a full reachability and consumer-lifetime check. It must be conservative, dry-run by default and explicitly applied.

---

## 6. TypeScript Assembly SDK V1 — target public API

This section is a public contract proposal. It replaces the existing Capability(name), runtime(), withParams(), bind() and callback connect() authoring surface. It is not a claim that the V1 methods already exist.

### 6.1 Main API

The public factories are Assembly() and Capability(). A leaf Capability binds to a typed Module export with **.implementation(moduleExport)**. Use implementation rather than using: it describes the exact relationship being declared and does not suggest a generic provider, adapter or policy selection.

A Capability definition attaches its N.O.R.E.-managed, per-Capability execution policy with **.policy(capabilityPolicy)**. This is a fixed SDK-owned contract. It is not an Executor configuration, not Capability input, and not an invocation option. Do not expose a user-defined schema for it.

Graph construction uses invoke(capabilityDefinition, inputMap). If a third argument is retained for conditional invocation, it contains only control-flow conditions such as when/message; it never contains execution policy.

A directly implemented Capability inherits its params and results from the Module export. Authors do not repeat those types or schemas. paramsSchema(...) and resultSchema(...) remain available for composite Capability contracts and for runtime validation/refinement that is checked against an inherited leaf contract.

Definition classes remain internal. The public surface exports factory functions, schema builders and TypeScript contract types; users do not instantiate internal graph classes.

### 6.2 Naming and identifiers

- A top-level const variable name is the default logical identifier for a Capability definition or invocation.
- The build compiler uses the TypeScript Compiler API and symbol resolution to infer that name. It does not use runtime function-name reflection.
- Id("...") optionally overrides the inferred ID. It is required when the declaration has no unambiguous lexical identifier, such as inline definitions, certain destructuring patterns or generated declarations.
- The explicit ID is a stable logical key in the canonical IR. It must be unique in its declared Assembly/composition scope.
- Name inference must be based on TypeScript AST and TypeChecker symbols, not regex or source-text scanning.
- An ambiguous inferred identifier is a compile error with a precise source location and a hint to add Id(...).

### 6.3 Typed Module imports and TypeScript type-to-schema generation

A Module is imported through its normal scoped package specifier, for example:

```ts
import { validateRelease } from "@acme/release-automation";

const validate = Capability("validateRelease")
  .implementation(validateRelease);
```

The import is a generated Module facade, not an import of the Go/Rust/C#/script/WASM implementation. The facade resolves from the exact Module entry in `neuron.modules.lock` and exposes the Export's static params/results types, normalized JSON Schemas, Module identity/digest and stable Executor/operation reference. Its `index.d.ts` describes the types; its small `index.js` exports declarative descriptors only. It contains no Executor binary, does not spawn a process and does not execute the Module implementation.

During `neuron build`, Neuron generates the facade under `.neuron/generated/modules/@scope/name/`. The TypeScript Program/TypeChecker resolver and the Jiti Assembly loader receive the same lockfile-backed package-resolution map. This is a compiler/loader integration, not a runtime import of a native artifact. Neuron must not mutate user-owned `node_modules`, replace `package.json` or overwrite `tsconfig.json`. For editor support, the same generated map must be exposed through the supported TypeScript language-service integration or a generated tsconfig overlay; raw `tsc` without that integration cannot be assumed to understand generated Neuron package specifiers.

TypeScript interfaces/type aliases are erased at runtime. The SDK must not depend on runtime reflection. A separate public `TypeSchemaCompiler` interface accepts a TypeScript project/source and exported type symbol and returns a normalized Draft 2020-12 schema plus diagnostics. The TypeScript Program/TypeChecker implementation is an isolated adapter pinned to a tested compiler version. Compiler API and AST types do not escape that adapter.

Support imported/re-exported types, generics where they can be concretely instantiated, recursive named types, primitives, literals, object properties, optional properties, explicit null unions, arrays, tuples, records, unions, supported intersections, enums and JSDoc annotations. Require `strictNullChecks`. Reject unsupported JSON representations (`any`, `unknown`, `undefined`, `bigint`, `symbol`, functions, methods and arbitrary class instances) with source-located diagnostics unless an explicit JSON Schema is provided. Never silently widen a type.

For non-TypeScript Modules, authors write ordinary JSON Schema directly. Both authoring paths produce the same canonical schema representation and fingerprints.

Schema builders are optional. A TypeScript type/interface reference generates the schema automatically; authors do not duplicate it with a builder. Builders remain for composite Capability contracts and checked runtime refinements. An Export-backed leaf inherits the exact Export type and schema through `.implementation(moduleExport)`.

The built-in SDK surface remains available through `import * as neuron from "@neuronruntime/sdk/core"`. Built-in descriptors are graph metadata, not JavaScript calls that execute native code during Assembly compilation.

### 6.4 Invocation tree and parallel execution semantics

An Assembly is a root invocation scope. A Capability definition may itself describe a reusable composite scope. An invocation reference returned by invoke() can also create descendants.

1. Invoking sibling Capabilities under the same parent creates sibling nodes.
2. Siblings without data dependencies may execute in parallel. Declaration order does not serialize them.
3. Each sibling invocation can contain multiple descendants.
4. Structural parent/child containment establishes scope ownership and lifecycle. It does not create data dependencies between siblings.
5. A plain object input map creates typed data dependencies from every referenced InvocationRef result/params value.
6. One invocation may consume values from multiple sibling branches. This is true multi-source fan-in, not a special join API or string dependency list.
7. The compiler extracts every reference recursively from nested objects and arrays, then creates the canonical DAG edges.
8. A graph with cycles, unresolved references, duplicate IDs, invalid scope edges or incompatible value types fails compilation.
9. No implicit source order, global step table, callback mapper, bind(), after() or after: ["..."] is permitted.
10. Invocation references are local values in the Assembly source. The graph compiler serializes their stable identities and paths; the runtime does not receive JavaScript objects or closures.

Execution policy is attached to the Capability definition, not to the invocation handle. Reusing one Capability definition reuses its declared policy. If the same Module export needs different execution policies, define separate Capability definitions with separate .policy(...) declarations.

### 6.5 Complete illustrative rewrite of the existing release-gate example

The following is the target V1 shape for examples/release_pipeline/assemblies/release-gate.ts. It is illustrative only; it is not yet committed as runnable SDK code.

It demonstrates standard @scope/name imports, the preferred neuron namespace for built-ins, Capability() without a string name, implementation(...), per-Capability policy(...), inherited Module export contracts, optional Id(...), a composite Capability definition with descendants, parallel branches, multi-source fan-in, conditional invocation and a detached descendant. It has no global steps object, bind(), callback mapper or invocation-level execution policy.

~~~
import { Assembly, Capability, string, number, boolean, list } from "@neuronruntime/sdk";
import * as neuron from "@neuronruntime/sdk/core";

import {
  loadProjectConfig,
  validateRelease as validateReleaseExport,
  aggregateArtifacts,
  simulateDeployment,
} from "@acme/release-automation";

// A leaf Capability inherits its params/result types and runtime schemas
// from the typed Module export. No duplicate leaf schema is required.
const loadConfig = Capability()
  .implementation(loadProjectConfig)
  .policy({
    execution: {
      mode: "wait",
      timeout: "10s",
    },
  });

const validateRelease = Capability()
  .implementation(validateReleaseExport)
  .policy({
    execution: {
      mode: "wait",
      timeout: "30s",
    },
    retry: {
      policy: "exponential",
      maxAttempts: 3,
      initialBackoff: "250ms",
      maxBackoff: "5s",
    },
  });

const aggregateReleaseArtifacts = Capability()
  .implementation(aggregateArtifacts)
  .policy({
    execution: {
      mode: "wait",
      timeout: "30s",
    },
  });

// Neuron-shipped operations are typed descriptors, not Registry Modules.
const readFile = Capability()
  .implementation(neuron.filesystem.read)
  .policy({
    execution: {
      mode: "wait",
      timeout: "5s",
    },
  });

const inspectWorkspace = Capability()
  .implementation(neuron.command.run)
  .policy({
    execution: {
      mode: "wait",
      timeout: "10s",
    },
  });

const recordApproval = Capability().implementation(neuron.set.value);

const deployRelease = Capability()
  .implementation(simulateDeployment)
  .policy({
    execution: {
      mode: "detach",
      timeout: "60s",
    },
  });

// A composite Capability is a scope of its own. It has no single Executor;
// its public params and result are defined by its descendants.
const releaseChecks = Capability()
  .Id("release-checks")
  .paramsSchema({
    document: string().min(1, "Release document must not be empty"),
  });

const releaseValidation = releaseChecks.invoke(validateRelease, {
  document: releaseChecks.params.document,
});

const artifactAggregation = releaseChecks.invoke(aggregateReleaseArtifacts, {
  document: releaseChecks.params.document,
});

const releaseChecksDefinition = releaseChecks.result({
  validation: releaseValidation.result,
  artifacts: artifactAggregation.result,
});

// Assembly is the root invocation scope.
const releaseGate = Assembly()
  .Id("release-gate")
  .paramsSchema({})
  .resultSchema({
    release_id: string(),
    version: string(),
    approved: boolean(),
    artifact_digest: string(),
    check_count: number(),
    validation_checks: list(string()),
    workspace_exit_code: number(),
  });

// Load the project descriptor configuration.
const projectConfig = releaseGate.invoke(loadConfig, {});

// Invocation references also expose invoke(). The descriptor read is a child
// of projectConfig and uses its typed result fields.
const descriptor = projectConfig.invoke(readFile, {
  path: projectConfig.result.descriptor.path,
  operation: projectConfig.result.descriptor.operation,
  format: projectConfig.result.descriptor.format,
});

// This composite invocation expands its own descendant graph.
const checks = descriptor.invoke(releaseChecksDefinition, {
  document: descriptor.result.content,
});

// Workspace inspection is an independent sibling of the composite checks.
const workspace = descriptor.invoke(inspectWorkspace, {
  command: "/usr/bin/env",
  args: ["printf", "release gate evaluated"],
  failOnNonZeroExit: true,
  timeout: "5s",
  maxOutputBytes: 4096,
  // This timeout is an argument of command.run. It is distinct from
  // inspectWorkspace.policy.execution.timeout, which N.O.R.E. enforces.
});

// Approval consumes data from both independent branches. The third argument
// is a conditional guard, not execution policy.
const approval = descriptor
  .invoke(
    recordApproval,
    {
      release_id: checks.result.validation.release_id,
      version: checks.result.validation.version,
      check_count: checks.result.validation.check_count,
      approved: checks.result.validation.passed,
      artifact_digest: checks.result.artifacts.manifest_digest,
      workspace_exit_code: workspace.result.exit_code,
    },
    {
      when: checks.result.validation.passed,
      message: "release descriptor validation failed",
    },
  )
  .Id("record-approval");

// This child is detached by deployRelease.policy(...). It is not part of the
// synchronous Assembly result and its result must not be referenced below.
const deployment = approval.invoke(deployRelease, {
  release_id: checks.result.validation.release_id,
  artifact_digest: checks.result.artifacts.manifest_digest,
});

export default releaseGate
  .result({
    release_id: checks.result.validation.release_id,
    version: checks.result.validation.version,
    approved: approval.result.approved,
    artifact_digest: checks.result.artifacts.manifest_digest,
    check_count: checks.result.validation.check_count,
    validation_checks: checks.result.validation.checks,
    workspace_exit_code: workspace.result.exit_code,
  })
  .toManifest();
~~~

**SDK review requirements for this example:**

- Confirm that .implementation(...) inherits the exact Module export params/result types and runtime schemas, including nested objects, arrays, optional fields and nullable fields.
- Ensure leaf authors do not need to redeclare an imported export's paramsSchema or resultSchema.
- Define how optional paramsSchema/resultSchema declarations add runtime validation rules while remaining type-compatible with the inherited Module export contract.
- Define the composite Capability's public params/result contract and ensure its result mapping is finalized and immutable.
- Define whether Id(...) is chainable on Capability definitions and InvocationRefs, and ensure it is applied before manifest identity/fingerprint generation.
- Ensure the compiler extracts references from every field of the approval map, including nested values.
- Verify sibling branches really execute concurrently when there are no edges between them.
- Verify the composite invocation waits for required descendant outputs and propagates branch failures correctly.
- Verify the join waits for every required source result and cannot remain pending forever.
- Define conditional invocation behavior when validation fails.
- Ensure policy is attached to the Capability declaration, is absent from Executor params, and is never supplied through invoke(...).
- Ensure detached branches cannot supply values to the parent Assembly result or to a parent-scope join.
- Extend schema constraint builders with an optional custom message, for example string().min(1, "Release document must not be empty"). The message is runtime validation metadata and does not replace TypeScript compiler diagnostics.
- Ensure optional and nullable fields retain their exact TypeScript types and runtime schema behavior.

### 6.6 Per-Capability execution policy

The public method is **Capability().policy(...)**. The method belongs to a Capability definition, whether that definition is bound to a Module export or describes a composite scope. It is not a third argument to invoke(), not part of the Module export descriptor and not input to the Executor.

The SDK owns one fixed CapabilityPolicy contract. Users do not create a schema for these fields:

~~~
type CapabilityPolicy = {
  execution?: {
    mode?: "wait" | "detach";
    timeout?: string;
  };
  retry?: {
    policy?: "none" | "fixed" | "exponential";
    maxAttempts?: number;
    initialBackoff?: string;
    maxBackoff?: string;
  };
};
~~~

The final TypeScript API should reject unknown keys, invalid mode/policy values, malformed durations, invalid attempt counts and incompatible retry combinations at authoring/build time. N.O.R.E. remains authoritative when resolving and enforcing the effective policy.

The current contract and defaults are:

- execution.mode accepts wait or detach. Omitted means wait.
- execution.timeout is a duration such as "5s" or "30m". Omitted means no Capability-level deadline was declared; the selected Executor Runtime backend applies its own invocation bound.
- retry.policy accepts none, fixed or exponential. Omitted means no retry.
- retry.maxAttempts counts total attempts including the first. The default is one. A retry policy without maxAttempts therefore still performs one attempt under the current defaults.
- retry.initialBackoff is the delay before each fixed retry or the first exponential retry.
- retry.maxBackoff caps exponential growth. It is meaningful only for exponential retry.
- execution.timeout bounds the entire invocation attempt sequence, including retries and backoff, not each attempt independently.
- The current engine retries ordinary invocation errors while the caller and invocation contexts remain active; cancellation and timeout stop retries. Do not document the present behavior as retrying only errors marked transient. Any future retry-classification change requires a separate engine contract and tests.
- detach is a lifecycle boundary. N.O.R.E. moves the Capability and its downstream branch into a separately tracked child execution that can outlive the parent. Bindings and contracts are preserved, but the parent does not wait for detached results. The compiler rejects parent Assembly results and parent-scope joins that read values from a detached branch.
- Do not expose resources or resource budgets in this API until an Executor Runtime backend actually enforces them. The current shared Resources type is an empty extension point.
- If the same Module export needs different policies, create separate Capability definitions that bind to that export and declare different policies. The Module export and installed Executor remain unchanged.

N.O.R.E. owns default resolution. The SDK emits only fields the author declared. N.O.R.E. applies omitted defaults when building the execution plan; those resolved defaults are not written back into the registered Assembly and do not change its deployment hash. A declared Capability policy is Assembly definition data, not Module package identity.

There is a separate deployment-level ExecutionPolicy inside N.O.R.E. for durable wait deadlines, maximum execution lifetime and timer-poll operation. Assembly authors do not declare that deployment policy. Do not conflate it with the per-Capability policy exposed by the TypeScript SDK.

### 6.7 Executor contract inheritance and schema messages

A Module Export owns the authoritative params/results JSON Schemas. Generated TypeScript facades expose corresponding static types and runtime schema metadata. `Capability().implementation(moduleExport)` inherits both automatically; leaf authors do not restate them.

`paramsSchema(...)` and `resultSchema(...)` are optional for Export-backed leaves and remain available for composite Capability contracts or explicit runtime refinements. A refinement must be checked against the inherited schema and cannot widen accepted params, weaken result guarantees, change field types or alter required/optional/nullability semantics.

Builder constraint methods may accept an optional diagnostic message, for example `string().min(1, "Document must not be empty")`. Messages are serializable runtime-validation metadata; they do not alter inferred TypeScript types or replace compiler diagnostics.

JSON Schema profile, TypeScript mappings, local references, canonical fingerprints and cross-language validation requirements are normative in [Modules and Executors](../docs/MODULES.md#json-schema-is-the-cross-language-contract).

## 7. CLI target surface

| Command | Purpose |
|---|---|
| neuron build | From a project root, build required local Modules, materialize exact dependencies, generate schemas/facades and compile all Assemblies. |
| neuron module list | List globally installed or project-locked Modules; distinguish those views. |
| neuron module inspect <module> | Show version, source, digest, Exports, dependencies and Executor artifacts. |
| neuron module add <module>@<range> | Query registries, select a compatible version and update neuron.modules.lock. |
| neuron module install | Materialize exact lockfile entries; use cache first. |
| neuron module install --global <path> | Build/package/verify/install a local source Module machine-wide without project config. |
| neuron module update [module] | Explicitly query registries and update selected lock entries. |
| neuron module remove <module> | Remove project dependency/lock reference; do not directly delete shared content. |
| neuron module build <path> | Explicitly build declared local Executor targets. |
| neuron module pack <path> | Package already-built/verified artifacts into one Module archive. |
| neuron module verify <path-or-ref> | Verify source manifest, archive, manifest and every artifact. |
| neuron module publish <path> | Publish archive, checksum and optional provenance. |
| neuron executor list | List installed Executor artifacts and their Module/Export references. |
| neuron executor inspect <executor> | Inspect digest, runtime kind, protocol, platform, generation and pins. |
| neuron run | Run the configured/default Assembly. |
| neuron run <assembly> | Run a named Assembly. |
| neuron run -m <module> -e <export> | Directly invoke one installed Module Export without an Assembly project. |
| neuron cache inspect / clean | Inspect or remove regenerable caches only. |
| neuron gc --dry-run / --apply | Plan then explicitly apply safe immutable-content collection. |

### 7.1 Normal project workflow

The normal project workflow is deliberately one command:

~~~bash
# From the project root: discover dependencies, build local Modules,
# generate schemas/facades, verify artifacts and compile Assemblies.
neuron build

# Run the configured default Assembly or name one explicitly.
neuron run
neuron run release-gate
~~~

`neuron build` is the project orchestrator. It discovers Modules referenced by Assembly imports and configured dependencies, discovers local sources under `modules.localModules` (including the conventional `./modules` directory), builds required local Executor targets, generates TypeScript-derived JSON Schemas, packages and verifies local Modules, resolves missing or constraint-invalid dependency entries, installs exact locked artifacts, generates TypeScript Module facades and compiles all configured Assemblies. It reports work performed, reused from the content-addressed store and skipped.

This does not mean every build re-resolves every dependency. Existing lock selections that still satisfy project constraints remain pinned. A newer Registry version is not selected merely because it exists; use `neuron module update` to intentionally refresh versions. A remote Module is installed from its prebuilt immutable package; its build scripts are never run by the consumer. Only local source Modules may have declared targets built.

A project may declare a Registry dependency under `modules.dependencies`, import that Module through a normal TypeScript package specifier, or use a discovered local Module. A Registry import requires a declared version constraint; the bare package specifier never implies `latest`. `neuron module add` is a convenience for writing the dependency and lock entry; it is not the only supported way to make a Module available.

### 7.2 Explicit Module lifecycle commands

These commands remain public for Module authors, CI/release workflows, global installation, inspection and troubleshooting. They are not a required sequence for project users:

~~~bash
# Resolve and add a Registry dependency explicitly.
neuron module add @acme/custom-shipping@^1.2.0

# Restore exact lock entries.
neuron module install
neuron module install --offline

# Build, package and verify a local Module for publishing.
neuron module build ./modules/custom-shipping
neuron module pack ./modules/custom-shipping --out ./dist
neuron module verify ./dist/custom-shipping.neuron-module.tar.gz

# Install a local source Module globally, without requiring a project.
neuron module install --global ./modules/custom-shipping

# Inspect exact installed artifacts.
neuron module inspect @acme/custom-shipping
neuron executor list
~~~

`neuron module build` explicitly builds declared local targets. `neuron module pack` packages already-built artifacts and never compiles implicitly. `neuron module verify` verifies source/package structure, manifest, artifacts and digests. `neuron module install` materializes exact lock entries, while `--global` is an explicit machine-wide local install operation. Installing a prebuilt package never executes its build instructions.

### 7.3 Direct Export invocation and maintenance

~~~bash
# Directly invoke an Export from any working directory.
neuron run -m @acme/custom-shipping -e reserve --params-file ./reserve.json --json

neuron cache inspect
neuron cache clean --dry-run
neuron gc --dry-run
~~~

Flag semantics are fixed: `-m/--module` selects the Module; `-e/--export` selects its public Export. **`-e` does not select an Executor.** One Executor may implement several Exports, and the Export identifies the schema and operation route. Direct invocation uses exact verified installed digests and never downloads, resolves or installs implicitly.

### 7.4 Legacy command transition

- Replace top-level neuron add/remove with neuron module add/remove.
- Replace neuron capability-runtime with neuron module and neuron executor groups according to the actual responsibility.
- Replace neuron run --capability-runtime with neuron run -m MODULE -e EXPORT.
- Do not silently repurpose neuron install --provider. Provider/Executor Runtime installation is a different lifecycle concern.
- Keep deprecated aliases only where migration requires them; emit exact replacement commands and define their removal condition.
- CLI help, JSON output, exit codes, examples and documentation use the same terminology.

## 8. Ordered implementation phases

Each phase contains independent checkboxes, but phases are ordered by dependency. Do not begin dependent implementation before its prerequisite contract is reviewed. Work may be parallelized only when ownership scopes do not overlap and shared contracts are already approved.

### Phase 0 — Architecture decisions, contracts and migration boundaries

The normative Executor independence, manifest, JSON Schema, environment, platform, transport and isolation contracts are documented in [docs/MODULES.md](../docs/MODULES.md). Keep that document and this roadmap consistent; do not duplicate implementation-specific details here.

**Tracking issue:** [#20 — Freeze the Module, Executor, Capability, and Assembly contracts](https://github.com/neuron-runtime/neuron/issues/20)

- [ ] **0.1 — Record the V1 domain glossary and ownership boundaries.** Define Module, Export, Capability, Executor, Executor Runtime/Provider, Executor artifact, package, Registry, Resolver, Installer, global store, worker and invocation reference. Add a decision table for every current use of Capability Runtime and Provider so later renames preserve the correct concept.
- [ ] **0.2 — Approve Module identity rules.** Specify validation and normalization for scoped IDs such as @acme/custom-shipping; reject malformed scopes, path traversal, uppercase normalization ambiguity and invalid separators. Define the default GitHub mapping to one owner/repository and explicitly forbid nested source paths from changing Module identity.
- [ ] **0.3 — Specify the single Module manifest contract.** Define one versioned schema for the mutually exclusive neuron.module.yaml and neuron.module.json serializations. Both use the same apiVersion, kind, fields and canonical model; the archive retains that Module document. Define how packaging populates resolved artifact records without introducing a second ModulePackage schema. Include Export schemas, operation IDs, Executor targets, dependencies, protocol/runtime metadata and platform artifacts.
- [ ] **0.4 — Specify the Module dependency lockfile.** Ratify neuron.modules.lock as the sole project dependency lock. Define direct/transitive entries, source identity, exact version, archive digest, manifest digest, Executor artifact digests, deterministic ordering and atomic update behavior.
- [ ] **0.5 — Define the Registry contract.** Specify version discovery, exact package metadata lookup, digest-addressed artifact retrieval, authentication, error taxonomy, Registry priority and source identity. A Registry must not apply SemVer selection on behalf of the Resolver.
- [ ] **0.6 — Define Resolver selection semantics.** Decide exact/range/floating behavior, stable versus prerelease preference, multiple registries, yanked versions, duplicate version/different digest conflicts, source override precedence and transitive dependency cycles.
- [ ] **0.7 — Define content identity and deduplication keys.** Separate Module package, archive, manifest, Executor artifact/tree, Executor generation, operation and active installation identities. Specify exactly when two Modules can share one Executor store object.
- [ ] **0.8 — Define the canonical Assembly DAG and invocation scope model.** Specify how structural parent/child scope differs from data dependency, how sibling parallelism works, how nested descendants are represented, and how multi-source fan-in is compiled from typed value references.
- [ ] **0.9 — Define detached execution and fan-in constraints.** Align the graph contract with N.O.R.E.'s detached sub-execution behavior. Define which references can cross execution scopes and reject any parent join that waits on work detached from the parent.
- [ ] **0.10 — Define the Executor protocol V1 contract.** Specify operation routing, initialization, operation discovery, structured errors, retryability, timeouts, cancellation, suspend/resume, idempotency IDs, health, shutdown, concurrency and compatibility adapters.
- [ ] **0.11 — Define the TypeScript compiler contract.** Specify compile-time identifier inference using AST symbols/TypeChecker, optional Id(...), Module facade resolution, Jiti integration and diagnostics for ambiguous identifiers/references.
- [ ] **0.12 — Define compatibility and migration policy.** Create a table for old project config, old project pins, old build records, old runtime manifests, old archives, old protocol, existing durable executions, CLI aliases and old public SDK. Preserve historical runtime generations and registered Assembly artifacts.
- [ ] **0.13 — Review architecture and security before code changes.** Confirm the compiler remains Registry-independent; source paths and archive extraction are safe; downloaded executables are verified before execution; credentials never enter package manifests/lockfiles; and runtime permissions are enforced at the execution boundary.
- [ ] **0.14 — Publish acceptance criteria and implementation ownership.** Break decisions into versioned RFC/ADR documents, assign non-overlapping source scopes and define focused plus full CI checks for each phase.

**Phase exit gate:** reviewed and approved domain model, schemas, protocol versioning plan, DAG semantics, compatibility matrix and security design. No new competing Module/Executor representation may be implemented before this gate.

### Phase 1 — Rename Capability Runtime to Executor across the codebase

**Tracking issue:** [#21 — Rename Capability Runtime to Executor](https://github.com/neuron-runtime/neuron/issues/21)

- [ ] **1.1 — Inventory every old domain identifier.** Search Go packages, shared types, N.O.R.E. contracts, protobuf, TypeScript SDK, .NET/Go SDKs, CLI, configuration, environment variables, manifests, scripts, CI, release assets, docs and examples. Classify each occurrence as executable concept, logical Capability, runtime backend, Provider, legacy data or historical text.
- [ ] **1.2 — Rename the application package boundary.** Move application/capabilityruntime to the approved Executor package path. Rename source interfaces, models, requirements, packages, installed records, resolved records, store interfaces, Installer, Registry, verifier, downloader, observer, errors and tests.
- [ ] **1.3 — Rename internal CLI package and runtime controller.** Rename application/internal/cli/capabilityruntime and application/internal/runtimectl responsibilities to Module/Executor names where appropriate. Separate Module lifecycle from Executor artifact inspection/build if their responsibilities differ.
- [ ] **1.4 — Rename shared public types.** Replace CapabilityRuntime-named types in shared/types with Module/Executor-aware types. Keep Capability fields for logical Assembly capabilities. Remove stale aliases after migration is proven.
- [ ] **1.5 — Rename N.O.R.E. integration contracts.** Update nore/internal/contracts, planner structures, plugin request metadata, executor resolution interfaces, runtime configuration field names and runtime error terminology. Keep N.O.R.E. independent of GitHub/Registry clients.
- [ ] **1.6 — Rename environment variables and metadata.** Introduce Executor-specific environment variables for protocol, Module identity, Executor identity, operation identity and digest. Document any legacy environment variable support and the exact removal release.
- [ ] **1.7 — Rename SDK packages and APIs.** Rename Go/.NET SDK public types, packages, README content and generated symbols. Ensure SDK docs call the executable implementation an Executor and preserve the distinction from the hosting backend.
- [ ] **1.8 — Rename manifest and archive terminology.** Replace old runtime.json/CapabilityRuntime naming in the V1 Module/Executor path with the Phase 0 approved manifest. Do not interpret an old manifest as a V1 manifest without a versioned adapter.
- [ ] **1.9 — Refactor project configuration types.** Rename the Go config field and YAML key from capabilityRuntimes to modules. Preserve the neuron.config.* filename and implement a deterministic old-key migration or deprecation path.
- [ ] **1.10 — Review Provider terminology separately.** Decide whether the existing Provider contract remains the Executor Runtime backend or whether it should be renamed to an explicit backend type. Do not merge Provider artifacts with Module package artifacts and do not call a Provider an Executor.
- [ ] **1.11 — Regenerate code and update tooling.** Regenerate protobufs, C# bindings, Go code, package references, workspace metadata, release scripts, build tags and generated docs from their source definitions.
- [ ] **1.12 — Perform a semantic search review.** Run case-sensitive and case-insensitive repository searches. Every remaining old-name match must be historical text, a deliberate compatibility adapter for existing runtime packages, a test fixture or an explicit migration note.
- [ ] **1.13 — Run package, workspace and CI checks.** Compile and test all touched modules, verify generated files, run module-integrity checks, build CLI/N.O.R.E. and run the complete project validation script.

**Phase exit gate:** active source and product surfaces use Executor/Module terminology consistently; legacy paths remain only behind explicit compatibility boundaries; Capability and Provider semantics remain correct.

### Phase 2 — Versioned Executor protocol and multi-operation routing

**Tracking issue:** [#22 — Multi-operation Executor protocol](https://github.com/neuron-runtime/neuron/issues/22)

- [ ] **2.1 — Introduce a V1 Executor protobuf service.** Define the new Executor service/package and generated namespaces. Do not change the fully qualified existing service in place if that would break installed executables.
- [ ] **2.2 — Add the operation identity to invocation requests.** Every Execute request must identify which exported operation is being invoked. Choose one canonical operation identifier and validate it against the Executor's advertised operation table.
- [ ] **2.3 — Add Module and Executor identity to initialization.** Handshake must carry Module identity/version, Executor ID, exact immutable content digest, protocol version and feature metadata required for safe routing.
- [ ] **2.4 — Implement Go SDK operation registration.** Replace the single-operation handler restriction with a typed routing registry/map. Each registered operation declares input/result contract and handler; Executor process lifecycle remains process-scoped.
- [ ] **2.5 — Implement .NET SDK operation registration.** Provide equivalent operation registration and routing, with strongly typed handlers and matching error semantics.
- [ ] **2.6 — Extend JSON Executor transport.** Include operation identity, protocol and exact execution context in the JSON request envelope. Keep JSON and gRPC behavior equivalent.
- [ ] **2.7 — Preserve suspension and recovery semantics.** Carry logical operation ID, attempt ID, delivery ID, resume input and stable business idempotency context through operation routing.
- [ ] **2.8 — Define structured errors and retry classification.** Add machine-readable error codes and retryability; distinguish transport failure, application failure, cancellation, timeout, unsupported operation and invalid input.
- [ ] **2.9 — Validate operation discovery and handshake.** Reject unknown/duplicate operations, wrong Module/Executor identity, unsupported protocol features and mismatched digest before executing user code.
- [ ] **2.10 — Define worker concurrency.** Separate Executor worker-pool capacity from per-operation concurrency, and define fairness/backpressure when multiple operations share a process.
- [ ] **2.11 — Add legacy single-handler adapter.** Map an old single-handler Executor to one explicit default operation only through the approved migration contract. Do not guess an operation name for a multi-export package.
- [ ] **2.12 — Wire N.O.R.E. planner and runtimes.** Pass the frozen operation ID through the plugin, process/WASM runtime, IPC and Executor request path. Ensure worker-pool keys include exact Executor digest, not only logical name/version.
- [ ] **2.13 — Add protocol conformance suites.** Test two or more operations in one worker, different schemas, concurrent routing, unknown operation, malformed identity, cancellation, timeout, health, shutdown, suspend/resume and protocol mismatch on both SDKs.
- [ ] **2.14 — Add cross-language fixtures.** Use one Go and one .NET implementation to verify that the protocol is language-neutral and that generated clients/servers interoperate.

**Phase exit gate:** one long-lived Executor process routes several independent operations correctly over every supported transport, with typed contracts and a documented compatibility adapter for existing runtime packages.

### Phase 3 — Module manifests, multi-Executor packaging and registry artifacts

**Tracking issue:** [#23 — Module manifests and multi-Executor releases](https://github.com/neuron-runtime/neuron/issues/23)

- [ ] **3.1 — Implement strict Module manifest parsing.** Accept exactly one of neuron.module.yaml or neuron.module.json at the Module root. Validate both against the same schema, normalize them to the same canonical model, and reject both-present, malformed, unknown or unsupported fields.
- [ ] **3.2 — Populate the packaged Module manifest.** Serialize the same Module document as neuron.module.json with resolved artifact paths, platform targets and verified digests populated. Do not define a separate ModulePackage kind, apiVersion or schema; preserve the same manifest contract in the archive.
- [ ] **3.3 — Implement multi-target source discovery.** Resolve every Executor source path relative to the Module root, reject escapes, and ensure one repository can include several Executor subdirectories without turning them into independent Module identities.
- [ ] **3.4 — Implement deterministic target builds.** Build each target through a controlled build runner with declared working directory, environment allowlist, toolchain and output path. Avoid executing arbitrary build scripts from outside the Module root.
- [ ] **3.5 — Support platform matrices.** Build/select artifacts for supported operating systems and architectures. Define how WASM targets differ from process targets and how unsupported host platforms are reported.
- [ ] **3.6 — Validate Executor operation tables.** Compare each public Module export with the Executor's operation registration and schema. The packer must fail if the manifest exports an operation that the Executor does not serve.
- [ ] **3.7 — Implement canonical archive creation.** Pack the Module manifest, all declared Executor artifacts and required metadata into one archive with normalized paths, deterministic file ordering and safe permissions.
- [ ] **3.8 — Separate digest domains.** Compute the archive byte digest, canonical Module manifest digest and per-Executor installed content digests. Never substitute one digest for another.
- [ ] **3.9 — Harden archive extraction.** Reject absolute paths, parent traversal, unsafe symlinks/reparse points, duplicate entries, special files, unexpected root layouts and oversized/exhaustion attacks. Extract only into a controlled staging directory.
- [ ] **3.10 — Add module pack and verify.** Implement source-directory pack, archive pack inspection and verification commands with machine-readable output, actionable diagnostics and stable exit codes.
- [ ] **3.11 — Implement release metadata contract.** Use one Module version tag and one canonical archive asset per release. Publish SHA-256 sums and optional Sigstore/provenance. Keep release asset names deterministic.
- [ ] **3.12 — Implement local Registry catalog.** Support generated local package catalogs for offline work. Ensure local Registry entries expose the same version/manifest/digest contract as GitHub.
- [ ] **3.13 — Implement GitHub Module Registry adapter.** Map @scope/name to scope/name, list release candidates, fetch exact package assets and digest metadata, and reject repository/manifest identity mismatch.
- [ ] **3.14 — Remove the old GitHub path inference from the V1 flow.** Do not map colon-separated type segments to hyphen-joined repositories or treat an Executor source subdirectory as a Registry identity.
- [ ] **3.15 — Test complete distribution round trips.** Build a Module with two Executor targets and several exports, pack it, publish to a test/local Registry, resolve it, verify the archive and execute every exported operation.

**Phase exit gate:** a Module repository with multiple Executor targets produces one verifiable immutable archive; local and GitHub Registry adapters expose the same package contract.

### Phase 4 — Registry resolution, deterministic dependency graph and lockfile

**Tracking issue:** [#24 — Registry resolution and neuron.modules.lock](https://github.com/neuron-runtime/neuron/issues/24)

- [ ] **4.1 — Implement scoped Module reference parsing.** Support Module IDs and optional version/range syntax without confusing the leading @ scope marker with the version separator. Add exhaustive malformed-input tests.
- [ ] **4.2 — Replace CapabilityRuntime requirement types with Module requirements.** Requirements carry Module identity, requested SemVer range, optional Registry/source policy and dependency origin. Executor identity is obtained from Module exports, not from the Assembly dependency field.
- [ ] **4.3 — Implement Registry candidate discovery.** Ask each configured Registry for version metadata, package manifest digest, archive digest and source identity. Bound pagination, rate retries and untrusted release metadata.
- [ ] **4.4 — Implement Resolver-owned SemVer selection.** Select the highest compatible stable version by default, support exact/range constraints, explicit prerelease opt-in, deterministic Registry priority and version conflict diagnostics.
- [ ] **4.5 — Enforce immutable version identity.** If two sources claim the same Module/version with different package digests, stop and report the conflicting registry/source/digests. Do not pick one silently.
- [ ] **4.6 — Resolve transitive dependencies.** Traverse Module dependency constraints, merge compatible ranges, detect cycles and produce one canonical exact dependency graph. Reject incompatible constraints with a useful path showing which dependencies introduced the conflict.
- [ ] **4.7 — Implement the lockfile schema and parser.** Create neuron.modules.lock with schema version, project identity, requested constraints, exact Module versions, source/Registry, release/asset identity, archive/manifest digests, transitive edges and Executor artifact digests.
- [ ] **4.8 — Implement atomic lock updates.** Resolve the entire graph first; validate every selected record; write a temporary file and atomically replace the lock. Preserve the previous valid lock on any failure.
- [ ] **4.9 — Implement module add/update selection commands.** These are the explicit operations allowed to query registries for newer candidates and mutate the selected version in the lock.
- [ ] **4.10 — Make module install lock-first.** It must materialize exact locked content. It must not reselect a newer installed version that merely satisfies a broad range.
- [ ] **4.11 — Make build lock-only by default.** A build with a valid lock and complete store must not contact a Registry. Missing lock entries produce a clear instruction to add/update; a missing exact digest produces a clear install/restore error.
- [ ] **4.12 — Add offline semantics.** --offline disables all Registry access and uses only exact lock identities plus verified local store content. No fallback to floating or alternate versions is allowed.
- [ ] **4.13 — Replace type-only ResolveMany deduplication.** Dedup by Module/package identity and compatible constraints/source policy. Merge equivalent requirements; reject conflicting ones. Preserve all required Module exports and Executor digests.
- [ ] **4.14 — Make force/reinstall non-destructive.** Download and verify candidate content while the previous generation remains available; atomically publish new metadata only after commit. Never delete the old generation as a precondition to reinstall.
- [ ] **4.15 — Produce an explainable resolution report.** Show requested range, selected exact version, chosen Registry, package digest, cache result, reused/new Executor objects, transitive dependencies and why each choice was made.
- [ ] **4.16 — Remove duplicate project pin storage.** Migrate .neuron/capabilityRuntimes.json into neuron.modules.lock. Make build records reference a lock digest and exact immutable dependency identities rather than updating a second pin catalog.
- [ ] **4.17 — Test no-network lock installs.** Instrument Registry clients so tests fail on any request during successful locked installation/build with required content present.
- [ ] **4.18 — Test dependency resolution edge cases.** Cover multiple registries, exact/range/floating requests, prereleases, yanked release policy, conflicting digest, duplicate direct/transitive dependencies, SemVer conflict, cycles, malformed lock and offline missing content.

**Phase exit gate:** locked installs are deterministic and offline-capable; only explicit add/update operations perform version selection; lockfile updates are atomic and reviewable.

### Phase 5 — Global content-addressed store, deduplication, inventory and cache hygiene

**Tracking issue:** [#25 — Global content-addressed Module and Executor stores](https://github.com/neuron-runtime/neuron/issues/25)

- [ ] **5.1 — Design the store index and immutable object layout.** Implement a platform-safe global CAS with digest-sharded storage, separate Module catalog, Executor content index and project reference records. Define migration from the current per-type/version Capability Runtime store.
- [ ] **5.2 — Preserve existing generation safety.** Carry forward immutable generation directories, active pointers, per-version locking and transactional replacement. Do not discard old generations that are referenced by registered Assemblies or durable executions.
- [ ] **5.3 — Implement digest-level ensure/reuse.** Before download, extraction, copying or installation, check the actual CAS object and verify its digest. Return the existing immutable path on a valid hit.
- [ ] **5.4 — Deduplicate Executor content across Modules.** When two Module exports or two Modules reference identical Executor tree digests, register multiple references to the same object. Do not clone binary trees into per-Module or per-project paths.
- [ ] **5.5 — Deduplicate repeated Module installs.** Installing the same Module/version/archive digest into another project adds only the project reference/lock relationship. It must not download, extract or reinstall the archive.
- [ ] **5.6 — Reuse partial package content.** If the package archive is not cached but individual required Executor objects and the canonical manifest are available and verified by digest, reconstruct metadata references without retrieving existing binaries.
- [ ] **5.7 — Add per-digest transaction locks.** Ensure concurrent projects installing the same object converge on one committed object. Avoid partial directories, duplicate catalog rows and races with active readers.
- [ ] **5.8 — Quarantine and repair corrupt objects.** Detect digest mismatch, missing install record, malformed catalog reference and unexpected files. Do not silently repair by trusting a new source; provide explicit verify/repair actions.
- [ ] **5.9 — Implement global installation metadata.** Record Module identity, exact version, source, archive/manifest digest, Executor IDs and digests, platform availability, size, install origin, verification state, references and active generation.
- [ ] **5.10 — Implement project reference tracking.** Record which project lockfiles reference which Module/package digests so global GC can establish reachability. Treat unreadable, missing or unmounted project references conservatively; never infer that inaccessible means unused.
- [ ] **5.11 — Implement module install --global.** Make neuron module install --global ./modules/custom-shipping work outside a project and produce a global catalog entry. Reuse already-present Module and Executor digests and report each cache hit/miss.
- [ ] **5.12 — Implement inventory and inspection.** Provide list/inspect output that shows logical Module versions, source, exact digests, exported operations, Executor targets, platform artifacts, active/pinned state and disk usage. Distinguish global and project views.
- [ ] **5.13 — Separate regenerable cache roots.** Move build cache, download cache, TypeScript facade cache and temporary extraction data under clearly scoped cache roots. Never call immutable installed Modules “cache”.
- [ ] **5.14 — Implement cache inspect and clean.** Add dry-run and explicit apply modes, scoped cleanup, in-progress transaction detection and exact bytes-to-be-removed reports. Cache cleaning must never remove immutable Module/Executor objects or live build inputs.
- [ ] **5.15 — Add store performance tests.** Measure archive download avoidance, extraction avoidance, Executor binary reuse, concurrent installation, store size across multiple projects and cold/warm build times.
- [ ] **5.16 — Test rollback and crash safety.** Interrupt installs at download, extract, verify, CAS publish, catalog update and project-reference update boundaries. The previous valid Module/Executor must remain usable.

**Phase exit gate:** a Module or Executor digest is stored once and reused across projects and Modules; inventory is inspectable; cleanup cannot invalidate immutable content.

### Phase 6 — TypeScript Assembly SDK V1, Module facades and typed DAG compilation

**Tracking issue:** [#26 — Typed invoke graphs and Module facades](https://github.com/neuron-runtime/neuron/issues/26)

- [ ] **6.1 — Approve the final SDK signatures.** Specify type parameters and overloads for Assembly, Capability, implementation, Capability.policy, invoke, InvocationRef.result, inherited params/results, schema refinement and conditional invocation. Execution policy must not be an invoke option. Keep factories as the public entry point and classes internal.
- [ ] **6.2 — Implement Capability() without a required name.** Use TypeScript compile-time symbol inference to obtain the local variable identifier. Provide optional Id("...") for stable overrides and ambiguous expressions.
- [ ] **6.3 — Implement Assembly().Id(...).** Support optional Assembly identity override and ensure it is reflected consistently in manifest IDs, build fingerprints and diagnostics.
- [ ] **6.4 — Implement implementation(moduleExport).** Store an immutable Module/export reference and infer the Capability's params/results directly from the export contract. The method must not execute code or load a binary into the TypeScript process.
- [ ] **6.5 — Implement built-in descriptors.** Replace string-named runtime declarations with typed operation descriptors under the existing SDK core subpath. Support the namespace import form import * as neuron from "@neuronruntime/sdk/core" and define filesystem, command, HTTP and set operation contracts as first-party exports.
- [ ] **6.6 — Implement invoke() on Assembly scope.** The root Assembly scope can create one or more top-level invocation nodes with typed input maps. Any optional third argument is reserved for conditional/control-flow metadata, never execution policy.
- [ ] **6.7 — Implement invoke() on Capability/composite scope.** A Capability definition can define reusable descendants; an instantiated Capability invocation can create its own child invocations. Define which parts are reusable templates and which are unique invocation nodes.
- [ ] **6.8 — Implement invoke() on InvocationRef.** Return a typed stable reference whose result path exposes the exact result schema of the invoked Module export. The handle must support further descendants without creating implicit ordering between siblings.
- [ ] **6.9 — Implement structured input maps.** Accept typed object/array/literal values and nested InvocationRef result references. Recursively record each reference as a dependency edge. Reject callbacks, arbitrary expressions and untyped runtime closures.
- [ ] **6.10 — Implement parallel sibling scheduling semantics.** Sibling invocations with no reference/condition dependency can execute concurrently. Do not serialize them based on source file declaration order or builder call order.
- [ ] **6.11 — Implement descendant trees and fan-in.** Support multiple children under one parent, branching at any depth, and downstream invocation inputs that combine results from multiple sibling branches.
- [ ] **6.12 — Implement graph correctness checks.** Detect cycles, unresolved refs, duplicate IDs, invalid field paths, type mismatch, invalid cross-scope dependency, unsupported detached joins and impossible execution prerequisites.
- [ ] **6.13 — Implement TypeScript AST-based identifier inference.** Use the TypeScript Compiler API Program/SourceFile/TypeChecker/Symbol model to identify the variable declaration bound to a Capability factory. Handle import aliases, symbol aliases, namespace imports, shadowing, re-exports and destructuring. Do not use regular expressions or Function.name.
- [ ] **6.14 — Make inference failure explicit.** Report source file/line/column and suggest Id(...) whenever a stable identifier cannot be inferred unambiguously. Never emit random or source-order-based IDs.
- [ ] **6.15 — Implement Module type facades.** Generate typed Module package surfaces from the exact locked manifest and export table. Ensure each export's TypeScript params/results and runtime schemas derive from the same versioned Module contract.
- [ ] **6.16 — Integrate TypeScript module resolution.** Make standard @scope/name imports resolve to generated facades. Keep editor/type-check resolution aligned with the lockfile and CLI build resolution.
- [ ] **6.17 — Integrate Jiti build-time resolution.** The current SDK build path evaluates Assembly entrypoints using Jiti. Add a managed resolver/alias plugin that resolves the same Module facade without inventing @modules and without importing native Executor artifacts.
- [ ] **6.18 — Avoid mutating user package configuration.** Do not overwrite node_modules, pnpm lockfiles or tsconfig.json. Provide a generated config overlay and documented editor integration/managed path mapping that preserves user settings.
- [ ] **6.19 — Establish the TypeScript compiler dependency contract.** The SDK currently treats TypeScript as a development dependency. Ensure the CLI/compiler has a supported TypeScript API version available at build time without relying on accidental transitive dependencies in the consuming project.
- [ ] **6.20 — Implement Capability.policy(policy).** Attach a fixed, SDK-owned CapabilityPolicy to the Capability definition. Include only currently supported execution.mode, execution.timeout and retry fields. Do not accept a user schema, put the policy in Module export metadata, pass it to Executor params or expose it through invoke(...).
- [ ] **6.21 — Preserve and specify N.O.R.E. policy semantics.** Resolve omitted defaults in N.O.R.E.; preserve wait/detach scope behavior, invocation-wide timeout and total-attempt retry counting. Document current retry eligibility accurately and do not claim resource limits are supported while RuntimeResources remains empty.
- [ ] **6.22 — Add schema inheritance and refinement tests.** Prove that leaf Capability params/results are inherited from Module exports, custom runtime schemas remain type-compatible, and misspelled/unknown fields or incorrect field types fail TypeScript/build validation.
- [ ] **6.23 — Add optional schema validation messages.** Support an optional message argument on individual schema constraints, serialize it as runtime validation metadata and verify that it does not affect inferred types.
- [ ] **6.24 — Add type-level tests.** Prove required/optional/nullable input fields, deeply nested result types, multiple Module exports, built-in descriptors, fan-in maps, policy values and invalid assignments are caught by TypeScript.
- [ ] **6.25 — Add AST/compiler tests.** Cover aliasing, shadowing, duplicate symbols, destructuring, no identifier, explicit Id override, generated source and source-map diagnostics.
- [ ] **6.26 — Add runtime DAG and policy tests.** Verify sibling parallel execution, descendant branching, multi-source joins, failure propagation, conditional invocation, cancellation, retries, detach, detached result rejection and deterministic serialization.
- [ ] **6.27 — Keep the example rewrite outside production APIs until verified.** Use the release-pipeline Assembly as the flagship API fixture, but only document/commit runnable SDK behavior after type tests and end-to-end tests pass.

**Phase exit gate:** standard Module package imports type-check and evaluate through the build tool; leaf Capability types are inherited from Module exports; policy is a fixed per-Capability N.O.R.E. contract; complex graph composition uses local typed InvocationRefs without global steps/bind/after/callback APIs.

### Phase 7 — CLI command migration and project lifecycle

**Tracking issue:** [#27 — Module/Executor CLI, direct invoke, cache and GC](https://github.com/neuron-runtime/neuron/issues/27)

- [ ] **7.1 — Create the neuron module command group.** Implement list, inspect, add, install, update, remove, verify, pack, publish, outdated and dependency tree operations with consistent JSON/text output.
- [ ] **7.2 — Implement project add/update.** Add selects a compatible version and writes the lock. Update is the only routine command that intentionally checks registries for newer compatible versions.
- [ ] **7.3 — Implement lock-first module install.** Read the lock, reuse exact CAS entries first and download only missing content. Add offline mode and verbose resolution/reuse diagnostics.
- [ ] **7.4 — Implement global local Module install.** Support the exact command neuron module install --global ./modules/custom-shipping from any directory. It must not require or mutate a project config/lock.
- [ ] **7.5 — Implement Module pack/verify/publish.** Wire packaging and release metadata to the command surface. Publish one canonical Module archive and checksums per version.
- [ ] **7.6 — Create the neuron executor command group.** List and inspect Executor artifacts, operation tables, runtime kind, protocol, platform artifacts, digest, active generation and pins.
- [ ] **7.7 — Implement direct Module Export invocation through neuron run -m MODULE -e EXPORT.** Resolve the Export's params/results schemas, Executor ID and operation ID; validate input/output and use the exact locally installed artifact digest.
- [ ] **7.8 — Make direct invocation project-independent.** Skip neuron.config.* discovery and Assembly build. It must work from a terminal outside any Neuron project. By default it must not fetch/install packages; missing local content directs users to an explicit install command.
- [ ] **7.9 — Add global/project inventory views.** Make it obvious whether a Module is globally available, locked by the current project, referenced by another project or only present in the download/build cache.
- [ ] **7.10 — Refactor old top-level add/remove commands.** Move functionality to neuron module add/remove, with a deprecation period only if required for compatibility.
- [ ] **7.11 — Refactor capability-runtime commands.** Move package operations to neuron module and artifact operations to neuron executor; remove the misleading combined command once the migration window closes.
- [ ] **7.12 — Add explicit direct Module mode to neuron run.** Retire neuron run --capability-runtime in favor of neuron run -m MODULE -e EXPORT; preserve Assembly neuron run semantics.
- [ ] **7.13 — Keep Provider lifecycle separate.** Review neuron provider and neuron install --provider against the final Executor Runtime naming. Do not reuse Module commands for Provider/backend installation.
- [ ] **7.14 — Implement cache inspect.** Show cache category, path, object key, size, age, owner/transaction status and whether content is regenerable.
- [ ] **7.15 — Implement cache clean.** Default to dry-run, accept explicit cache scopes, require apply for deletion, refuse active transactions and never touch installed Module/Executor CAS objects.
- [ ] **7.16 — Implement safe gc command surface.** Default dry-run. Require --apply for destructive actions and render every candidate, reference source, digest and skip reason.
- [ ] **7.17 — Add command contract tests.** Test help, stable exit codes, argument parsing, project-independent behavior, offline mode, JSON output, stale lock, package conflict and refusal to remove active/pinned artifacts.

**Phase exit gate:** user-facing Module/Executor lifecycle is discoverable; direct invocation works without a project; cache clean and immutable GC remain distinct operations.

### Phase 8 — Generation pin completion and guarded garbage collection

**Tracking issue:** [#25 — Global content store and guarded GC](https://github.com/neuron-runtime/neuron/issues/25)

This phase is gated by the current runtime lifecycle work. Do not treat the existence of pin APIs or a passing direct-worker test as proof that all descendants are safe to collect.

**Current implementation context:** ADR-005 remains proposed and GC remains disabled. The repository contains shared runtimepin primitives, independent Unix pin fork/transfer support, Unix direct-worker pin ownership through the Go SDK, Windows Job Object containment tests and validated Windows generation reacquisition through the Go SDK. These protections must be preserved and extended. They do not by themselves prove descendant ownership or authorize cross-platform GC.

- [ ] **8.1 — Re-read ADR-005 and latest runtime lifecycle code before implementation.** Refresh the repository state and inspect current process worker, runtimepin, Go SDK pin validation, Windows Job Object and provider pool code. Update this roadmap/ADR only when the verified implementation state changes.
- [ ] **8.2 — Define exact consumer ownership for each backend.** Process workers must retain a generation pin for as long as they can read/execute the artifact. WASM adapters must hold the pin for the full compiled-module/instance lifetime. Container/remote backends need their own reference/lease model before being GC eligible.
- [ ] **8.3 — Prove Unix pin transfer ownership.** Preserve the independent open-file-description behavior and descriptor handoff. Validate type/version/digest identity inside the worker before artifact access; fail closed on missing/invalid descriptor; retain the descriptor through worker shutdown.
- [ ] **8.4 — Prove Windows launch containment.** Preserve suspended-start/Job Object requirements where used. Verify Job Object assignment and kill-on-close behavior across every process startup/error path. Ensure generation reacquisition happens before artifact access and uses validated store identity, not lock path alone.
- [ ] **8.5 — Prove descendant containment or pin ownership.** An Executor worker may launch subprocesses. Either prevent descendants from outliving the worker/host through supported OS containment, or make each process that can access the artifact hold an independently validated pin. If neither is guaranteed, GC stays disabled for that backend/platform.
- [ ] **8.6 — Add platform-specific acceptance gates.** Validate Linux, macOS/BSD and Windows separately. A Linux process-group or descriptor test does not prove behavior on Windows or other Unix systems. Keep unsupported platforms disabled.
- [ ] **8.7 — Implement atomic generation acquisition.** Acquire the per-version lock, resolve the authoritative active digest, acquire a shared pin for that exact digest, validate the generation/install record, then release the version lock and return the lease.
- [ ] **8.8 — Implement collection under the agreed lock order.** Collector takes version lock first, skips active digest, then requests a nonblocking exclusive generation pin. Never reverse the lock order or unlink persistent pin files.
- [ ] **8.9 — Implement typed collection results.** Report deleted, retained-active, retained-in-use, referenced-by-lock/build/execution, invalid and failed generations separately. Never hide malformed metadata or treat errors as an empty candidate list.
- [ ] **8.10 — Implement reference reachability.** Include global explicit installations, project lockfiles/reference records, immutable Assembly/build artifacts, non-terminal durable executions, active Executor instances, active worker pools and generation pins.
- [ ] **8.11 — Treat unknown project references conservatively.** A missing/unmounted/unreadable project root is not proof that its Module is unused. Require explicit project unregister/forget or an operator-confirmed prune action before dropping unresolved reference roots.
- [ ] **8.12 — Separate Module CAS GC from Executor generation GC.** Removing a Module catalog reference must not delete a shared Executor object still referenced by another Module, project lock or historical build. Executor generation collection must separately honor worker pins and N.O.R.E. durable execution artifacts.
- [ ] **8.13 — Keep dry-run as the default.** Add neuron gc --dry-run; destructive collection requires neuron gc --apply. Include the full candidate plan, reclaimed byte estimate, retained reasons and exact digests.
- [ ] **8.14 — Make GC restartable.** Test interruption before/after exclusive pin, active pointer check, catalog update and object deletion. Re-running GC must be idempotent and must never delete active or newly pinned objects.
- [ ] **8.15 — Add adversarial process tests.** Test abrupt daemon/N.O.R.E. termination, worker crash, descendant spawn, process exit race, host restart, close ordering, pool sharing and pin-release failure. Ensure no process can access an unpinned object after the collector is allowed to delete it.
- [ ] **8.16 — Keep collection disabled when a proof is missing.** Feature-gate per runtime backend and OS. Do not replace missing proof with a TTL, mtime, process name or best-effort cleanup heuristic.
- [ ] **8.17 — Validate end-to-end with active/durable work.** Start an execution, replace a Module/Executor generation, run collection, restart N.O.R.E., recover the execution and prove its exact historical content remains available until the execution and worker references end.

**Phase exit gate:** GC is enabled only on individually certified backend/OS combinations. Any platform or runtime backend without proven crash-safe consumer lifetime remains retain-only.

### Phase 9 — Project migration, examples, documentation, CI and release readiness

**Tracking issue:** [#28 — Migrate projects, examples, docs and CI](https://github.com/neuron-runtime/neuron/issues/28)

- [ ] **9.1 — Migrate the release-pipeline example.** Convert the existing four local runtime targets into one or more Module repositories with declared Executor targets and typed exports. Migrate all three Assemblies to the new invoke API and standard Module imports.
- [ ] **9.2 — Keep the full example as the API conformance project.** The release gate must exercise fan-out, multiple descendant branches, multi-source fan-in, typed result mapping, built-ins and an explicit condition. The publish Assembly must exercise detach/retry and truthful parent dispatch acknowledgement.
- [ ] **9.3 — Migrate Assembly SDK E2E coverage.** Update local Executor invocation, core built-ins, multiple Assemblies, durable work, detached execution and restart recovery to use Module/Executor contracts.
- [ ] **9.4 — Add a multi-Executor Module fixture.** One Module repository must build multiple Executor targets; at least one Executor must expose multiple operations so the E2E suite proves both forms of reuse.
- [ ] **9.5 — Migrate all public documentation.** Rewrite Modules/Executors, architecture, getting started, installation, CLI, TypeScript SDK, Go/.NET SDK, protocol, configuration, Registry, troubleshooting and migration pages. Search for old terms and either update or clearly mark historical/current-runtime references.
- [ ] **9.6 — Document the project config and lock contract.** Explain the retained neuron.config.* filenames, modules config section, neuron.modules.lock, deterministic install/build and explicit update behavior.
- [ ] **9.7 — Document global Module use.** Demonstrate neuron module install --global ./modules/custom-shipping, global inspection, direct invoke from a different working directory and project reuse of the same global content.
- [ ] **9.8 — Implement migration tooling.** Convert old project capabilityRuntimes config, .neuron/capabilityRuntimes.json, source references and runtime package metadata to V1 lock/Module/Executor forms where possible. Preserve unknown cases and emit actionable manual migration diagnostics.
- [ ] **9.9 — Preserve historical execution artifacts.** Do not rewrite immutable registered Assembly artifacts or remove legacy Executor generations while non-terminal durable executions may still depend on them. Keep a compatibility reader for the retention window approved in Phase 0.
- [ ] **9.10 — Update release workflows and naming.** Publish renamed Go/.NET Executor SDK packages, Module package format, CLI binaries and protocol artifacts. Ensure GitHub release names/tags and package metadata match the V1 domain model.
- [ ] **9.11 — Update CI test matrices.** Include Go workspace tests, TypeScript type/compiler tests, .NET Executor SDK tests, protocol generation checks, module pack/verify, local Registry install, GitHub Registry integration where credentials permit, platform process lifecycle and offline lock/install tests.
- [ ] **9.12 — Run full project validation.** Run ./scripts/script.sh and all applicable CI jobs against the current repository state. Do not mark any phase done based only on a local focused test or an issue being closed.
- [ ] **9.13 — Verify offline and cache reuse claims.** Use Registry request recording and file/digest instrumentation to prove that a second project reuses the same package/Executor store objects without download, extraction or binary copying.
- [ ] **9.14 — Verify direct invoke and global install.** Run the documented global install from outside a project, inspect the global catalog and invoke several Module exports without loading neuron.config.*.
- [ ] **9.15 — Verify graph semantics under load.** Prove multiple child Executors run concurrently, descendants branch independently and multi-source fan-in waits for the correct inputs without introducing serialization from source order.
- [ ] **9.16 — Verify cross-platform safety.** Run all supported OS process/worker lifecycle, generation lease, store locking and GC acceptance suites. Explicitly report any platform where GC remains disabled.
- [ ] **9.17 — Review security and supply chain.** Review Module manifest parsing, Registry metadata, digest verification, provenance/signature handling, path extraction, build command execution, process isolation, filesystem/network permissions, environment variables and secret handling.
- [ ] **9.18 — Remove obsolete implementation paths.** After migration and compatibility windows are verified, delete superseded pre-Module implementation code, stale aliases, duplicate pin files, old examples and dead configuration fields. Do not leave both models active without a written compatibility reason.
- [ ] **9.19 — Publish a V1 migration/release checklist.** Include package versions, supported protocol matrix, config and lock changes, global store migration, old artifact retention, rollback strategy and known platform gates.

**Phase exit gate:** all supported examples, commands, SDKs and CI workflows use the V1 Module/Executor model; offline/reuse behavior is measured; Studio remains untouched.

---

## 9. Cross-phase test and acceptance matrix

Each phase must add tests at the layer that owns the behavior. End-to-end tests do not replace lower-level contract tests.

| Area | Required evidence |
|---|---|
| Naming/migration | Semantic search, compatibility reader tests, old/new config and manifest fixtures |
| Module manifest | Schema validation, unknown/duplicate export, dependency, path and artifact mismatch tests |
| Packaging | Deterministic archive, multiple Executor targets, archive digest, content digest, hostile extraction tests |
| Registry | Local Registry contract, GitHub release lookup, pagination, authentication, missing release/asset and digest conflict tests |
| Resolution | Exact/range/prerelease, deterministic Registry priority, transitive constraints, cycle and conflict tests |
| Lockfile | Atomic update, stable ordering, malformed lock, no-network install, offline missing digest |
| Store | CAS hit/miss, no-copy reuse, cross-Module dedup, concurrent installation, corruption, rollback and crash interruption |
| Protocol | Multi-operation, operation mismatch, cross-language, cancellation, retryable error, suspend/resume, health and shutdown |
| TypeScript SDK | Type tests, AST name inference, explicit Id, Module facade, Jiti resolution, graph diagnostics |
| Assembly graph | Parallel siblings, multiple descendants, fan-in from 2+ branches, cycles, detached scope and result propagation |
| CLI | Help, stable exit codes, structured output, direct invoke without config, global install, offline and conflict behavior |
| Cache/GC | Cache-only cleanup, dry-run, active/pinned protection, reference reachability, interrupted collection |
| Runtime lifecycle | Unix/Windows/macOS-specific consumer pinning, abrupt parent death, descendants, shared worker pool and restart |
| Migration | Old project config and package fixtures migrate without deleting historical execution artifacts |
| CI | Full ./scripts/script.sh, all CI jobs and platform build/test matrix |

### Required performance measurements

Do not claim that the new package manager is faster without measurements. Record cold Module install time and bytes downloaded, warm install time when archive digest exists, install time when only Executor content objects remain, second-project install time for an already stored Module, Executor build/startup and invocation latency, disk usage when Modules share Executors, and GC planning/collection throughput.

The key performance acceptance is not merely a short command duration: verified content already present by digest must not be downloaded, extracted or copied again.

### V1 resource-budget evidence collection

- [x] Validate the read-only corpus measurement tool and its CI release-candidate report job. The measurement tool passed 11 Python audit tests and both push/PR CI workflows; both .NET workflows passed. Release CI measured the five platform candidates and uploaded the JSON report artifact 16738836254. This completes the measurement-tool/CI integration only, not the published-release or workload evidence below.
- [ ] Collect published V1 package archive and installed-tree measurements for every supported platform when release assets exist.
- [ ] Collect representative Assembly Request/Response sizes by transport and workload shape; do not substitute schema fixtures for workload distributions.
- [x] Add and validate a reproducible CI WASI fixture profile: module/request/stdout/stderr bytes, initial and sampled linear memory, compilation/execution timings, cache presence and four-way fixture concurrency. Revalidated: push CI 49280802716 and PR CI 49280810701 passed all eight jobs; .NET push/PR 49280802705 and 49280810732 passed. Profile artifact 16746309604 contains nine observations, including the checked-in release example and clearly separated synthetic stress cases. This is not production workload or host-capacity evidence.
- [ ] Collect the same WASI measurements from representative application modules and supported host deployments; profile samples must not be treated as production distributions or memory ceilings.
- [ ] Measure supported-host install/download/worker/WASI concurrency, disk and memory profiles.
- [ ] Review p50/p95/p99/maximum results with Security, Architect and Reviewer before selecting any default or absolute host ceiling.

CI release candidates are useful repeatable build evidence, but they are not a published release corpus or a supported production workload envelope. The audit tool does not select limits and does not authorize runtime enforcement.

---

## 10. Explicit current-state findings this roadmap must address

These are source observations from the inspected repository, not claims that V1 behavior is already implemented.

1. **Current source packages still use CapabilityRuntime naming.** The primary implementation lives under application/capabilityruntime; internal CLI code lives under application/internal/cli/capabilityruntime; shared contracts and N.O.R.E. integration also carry the old naming.
2. **Current Module documentation combines a logical Capability and its Capability Runtime into a loose “module” concept.** V1 must define a package as Module and its executable implementations as Executors with public operation exports.
3. **Current GitHub mapping is colon-path based.** The existing GitHub Registry derives owner/repository from the runtime type and joins trailing logical-name segments. That is not the desired @scope/name → owner/repo Module mapping.
4. **The current package is runtime-centric.** It reads runtime.json, packages one runtime manifest plus platform binaries and has legacy fallback behavior. V1 must make the Module manifest authoritative and support multiple Executor targets in one archive.
5. **Current protocol has no operation identifier on ExecuteRequest.** A manifest listing several capabilities does not itself route multiple operations through a single process. Protocol and Go/.NET SDK routing must change before multi-operation packaging can be considered complete.
6. **Current Resolver has different floating and pinned behavior.** Floating requirements query registries, while exact/range requirements may reuse installed versions. V1 must distinguish explicit dependency selection from exact lock materialization.
7. **Current ResolveMany deduplicates only by logical type.** Different version constraints or source policies can be collapsed. V1 must merge compatible requirements or reject conflicts.
8. **Project pins are duplicated.** .neuron/capabilityRuntimes.json and build records both carry resolved runtime identity. The new lockfile must become the one dependency lock source.
9. **Global immutable generations already exist.** V1 should evolve the current store rather than replace it with a simpler copy-based installer. Preserve transactionality, active pointers, pins and last-known-good replacement semantics.
10. **Current TypeScript SDK exposes the graph composition primitives the new API intends to remove.** Current Capability definitions are created with names and runtime declarations; CompositionNode/Composition and bind/connect APIs should be replaced by typed local InvocationRefs and explicit mappings.
11. **The TypeScript SDK already exposes @neuronruntime/sdk/core.** Reuse this supported package subpath for builtin descriptors; do not add a fictitious import alias.
12. **Current TS build evaluates entrypoints through Jiti.** Module facade imports must resolve in that build path and in the TypeScript type checker. A runtime-only Resolver is not enough.
13. **Direct invocation already has a project-independent path.** Current CLI supports direct runtime invocation through neuron run --capability-runtime; V1 should make this a first-class neuron run -m MODULE -e EXPORT mode that names a public Module Export.
14. **Runtime generation GC remains gated.** ADR-005 is still proposed and GC remains disabled. The current implementation includes important Unix worker pin transfer and Windows Job Object/validated pin reacquisition work, but descendants and all-platform lifetime proof must still be completed before collection can be enabled.

---

## 11. Completion policy and coordination

- Keep this file as the ordered V1 roadmap. Update phase task status only when work is actually reviewed and verified.
- The issue links track broad delivery packages; the detailed checklists in this file remain the acceptance checklist. Close an issue only when its acceptance criteria are met with evidence.
- Do not mark work done because code was written, a change was submitted, a CI run was started or a task was delegated.
- Before each phase, refresh the repository state and inspect intervening changes. The repository is active; do not overwrite concurrent work or update files from stale content.
- Coordinate edits against the current authorized work context. Do not switch development targets or create additional work streams unless explicitly instructed.
- Keep source-code ownership, architecture/security sign-off and documentation ownership aligned with AGENTS.md and .agents/ownership.yaml.
- Use CI as the primary validation surface where available, and run the full project validation script at phase gates. Report exact job/run evidence.
- Never reduce tests, remove regression coverage or weaken security checks just to obtain a green CI run.
- Do not enable Executor generation GC on a platform until its process/descendant pin and crash-containment acceptance tests pass.
- Keep the V1 work independent of Neuron Studio. No Studio feature, API, UI, task or implementation belongs in this roadmap.

## 12. Linked GitHub issues

1. [#20 — Freeze the Module, Executor, Capability, and Assembly contracts](https://github.com/neuron-runtime/neuron/issues/20)
2. [#21 — Rename Capability Runtime to Executor across the codebase](https://github.com/neuron-runtime/neuron/issues/21)
3. [#22 — Add multi-operation Executor protocol and operation routing](https://github.com/neuron-runtime/neuron/issues/22)
4. [#23 — Define Module manifests and multi-Executor pack/release artifacts](https://github.com/neuron-runtime/neuron/issues/23)
5. [#24 — Implement registry resolution and neuron.modules.lock](https://github.com/neuron-runtime/neuron/issues/24)
6. [#25 — Build global content-addressed Module and Executor stores](https://github.com/neuron-runtime/neuron/issues/25)
7. [#26 — Replace the TypeScript Assembly SDK with typed invoke graphs and Module facades](https://github.com/neuron-runtime/neuron/issues/26)
8. [#27 — Refactor CLI for modules, executors, direct invoke, cache and GC](https://github.com/neuron-runtime/neuron/issues/27)
9. [#28 — Migrate projects, examples, docs and CI](https://github.com/neuron-runtime/neuron/issues/28)
