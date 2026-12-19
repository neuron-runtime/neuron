# V1 schema contract alignment follow-up

- Date: 2026-12-17
- Branch: `v1-schema-contracts`
- Parent: `runtime-profile`
- Tracking gate: [Issue #20](https://github.com/neuron-runtime/neuron/issues/20)
- Related issues: [#23 Module manifests](https://github.com/neuron-runtime/neuron/issues/23), [#24 registry and lock](https://github.com/neuron-runtime/neuron/issues/24), [#26 TypeScript Assembly SDK](https://github.com/neuron-runtime/neuron/issues/26)
- Status: proposed contract artifacts and CI fixtures only; ADR-006 remains proposed.

## Why this follow-up exists

The updated V1 issues and architecture documentation define one Module document serialized as YAML or JSON, with `apiVersion: neuron/module/v1` and `kind: module`. They also define Export `input` and `output` contracts, optional `defaultExecutor` routing, and a separate optional Executor overlay. The previous schema artifacts instead defined distinct source and `ModulePackage` documents, used uppercase kinds, and required per-Export `executor`, `operation`, `params` and `results` fields.

Those older artifacts were inconsistent with the current proposal and could not be used as reliable evidence for the updated contract.

## Changes in this branch

- Replaced the separate source/package Module schema pair with one `schemas/neuron.module.schema.json` for the same Module document in source and packaged states.
- Enforced the current document identity: `neuron/module/v1` and `kind: module`.
- Modelled Export `input` and `output` as either TypeScript symbol references or Draft 2020-12 schema documents; TypeScript symbol references are required when Module-level `types` is present.
- Made Export routing fields optional and added the Module-level `defaultExecutor` field.
- Allowed build-free/prebuilt artifact declarations and packaged target artifact records, with path and SHA-256 shape constraints.
- Added process/WASM runtime metadata and the V1 transport compatibility constraint: WASM uses `stdio-json`; persistent gRPC is process-only.
- Updated the Module lock schema to require `apiVersion: neuron/module-lock/v1` and `kind: module-lock`.
- Added a versioned Executor overlay schema requiring `apiVersion: neuron/executor/v1`, `kind: executor`, and Module/Executor identity.
- Replaced stale fixtures with source and packaged examples validated by the same Module schema; added negative structural and semantic cases.
- Extended semantic validation to resolve default/explicit Executor routes, reject ambiguous multi-Executor routing, reject duplicate operation IDs within one Executor, enforce TypeScript-symbol versus inline-schema authoring mode, require packaged artifact records when runtime metadata is present, and reject remote/traversing schema references.
- Updated the documentation to use Export `input`/`output` terminology while retaining protocol `params` and result values where they describe the wire envelope.

## Validation boundaries

JSON Schema validation checks structural shape and supported keyword constraints. The semantic script checks cross-field rules that JSON Schema alone does not prove. Neither check proves:

- that a TypeScript symbol exists or compiles to the declared schema;
- that a local schema reference resolves to an included resource;
- that an artifact exists, has the declared bytes/mode, or matches its digest;
- that YAML and JSON decode to the same canonical Module model/digest;
- that an archive is safe to extract or deterministic;
- that a running Executor implements the operation table;
- that Go, TypeScript and .NET validators have identical runtime semantics.

Those remain separate builder, packager, protocol, canonicalization and cross-language conformance requirements. The branch does not add production loaders or activate the Module architecture.

## Still open under issue #20

- Assembly IR, Executor protocol-envelope and fixed Capability-policy schemas remain absent pending their architectural decisions.
- Operation advertisement and exact handshake comparison still require Architect, Reviewer and Security approval; this branch validates unique declared routes but does not claim runtime conformance.
- The full SemVer range parser, registry resolution, digest-domain canonicalization, provenance/authenticity and migration policy remain separate contracts.
- The TypeSchemaCompiler implementation and cross-language schema validator implementation remain unimplemented.

Issue #20 must remain open until the required approvals and evidence are recorded. Neuron remains V1.
