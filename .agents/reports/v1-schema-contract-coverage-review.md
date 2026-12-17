# V1 schema contract coverage review

> **Current-state addendum — 2026-12-17 (branch `runtime-profile`, head at review time `0042ebdba6e13bd5fab4b0362612853c2174907e`)**
>
> This report's findings below are a historical snapshot of commit `ca7d94d93d4d4a1e739ba64b64600fe4d0262bfe`; do not read them as a description of the current schema implementation. The current V1 contract work changed several of the reviewed details:
>
> - There is now one `schemas/neuron.module.schema.json` for source and packaged Module documents. The former separate `neuron.module.package.schema.json` is intentionally not part of the current contract. The schema CI validates both source and packaged fixtures against the same schema.
> - The current semantic validator resolves each Export through its explicit Executor, Module default, or single-Executor default; rejects missing/ambiguous Executor routes; rejects duplicate operation IDs within an Executor; enforces TypeScript-symbol versus inline-JSON-Schema mode; rejects non-local schema references; requires packaged runtime artifacts; and requires a WASI ABI for each WASM artifact.
> - The current fixture set exercises valid source/package documents and negative cases for missing Executor, duplicate operation, remote schema reference and missing WASI ABI. The WASI missing-ABI case is intentionally rejected by semantic validation, not the structural JSON Schema command.
> - The current Module runtime schema supports only `process` and `wasm`; therefore the old remote-entrypoint finding is not an active V1 schema gap. Revisit it only if a remote backend is proposed.
> - The current schema still constrains dependency requirements to non-empty strings rather than a fully specified SemVer range grammar. Cross-language SemVer parsing/resolution conformance remains open.
> - The current validator does **not** prove that a live Executor's handshake operation set exactly matches the derived Export operation set. That requires the approved protocol/handshake contract and runtime conformance tests; do not imply the current structural/semantic fixtures establish it.
> - The current schema/fixture suite does not by itself establish canonical serialization/digest test vectors, package artifact cross-reference integrity, archive path collision behavior, or a provenance allowlist. These remain review topics where applicable.
> - Issue #20 still requires Architect, Reviewer and Security approval. The current schema CI passing is implementation evidence, not contract ratification.
>
> The historical findings and validation references below are retained for traceability. Use this addendum as the current disposition until a reviewed, source-backed follow-up supersedes it.
>
> ---


- Branch: `v1-schema`
- Reviewed commit: `ca7d94d93d4d4a1e739ba64b64600fe4d0262bfe`
- Related decision: [ADR-006](../decisions/ADR-006-neuron-v1-module-executor-contracts.md), still proposed
- Tracking gate: [Issue #20](https://github.com/neuron-runtime/neuron/issues/20)
- Status: review findings recorded; no architecture decision is approved by this report.

## Executive assessment

The new CI gate establishes that the three proposed JSON Schemas compile in Ajv strict Draft 2020-12 mode and that representative valid/invalid fixtures behave as expected. The route validator establishes that each Export names an Executor present in the same manifest. This is useful structural validation, but it is not yet a complete implementation of the contract deliverables in issue #20 or the stronger invariants written in ADR-006.

The remaining gaps are contract-definition gaps, not failures in the passing CI run. They should be resolved during architecture review before the schemas are treated as a stable V1 public contract.

## Findings

### High: required contract schemas are not present

Issue #20 explicitly calls for versioned schemas for Assembly IR, protocol envelopes and the fixed Capability policy, in addition to source/package manifests and lockfiles. The current CI validates only:

- `schemas/neuron.module.schema.json`
- `schemas/neuron.module.package.schema.json`
- `schemas/neuron.modules.lock.schema.json`

There are no corresponding Assembly IR, Executor protocol envelope or Capability policy schemas in the reviewed change. ADR-006 describes these contracts in prose, but prose is not machine-checkable compatibility surface.

**Disposition:** add these schemas only after the relevant architecture choices are approved; do not invent schema details in the coordinator lane.

### High: Export operation routing is only partially validated

`scripts/validate-module-routes.mjs` checks that `exports.*.executor` exists in `executors`. It does not validate that the referenced `operation` is advertised by that Executor. The source and package schemas also contain no Executor operation table against which that reference could be checked.

ADR-006 §3 and §8 require package verification to check every Export route against the Executor's advertised operation table and reject missing/duplicate operations. The present tests prove Executor existence, not operation compatibility.

**Disposition:** Architect and Security must decide where the authoritative operation table lives (packaged manifest, signed/hashed runtime metadata, or handshake-only discovery) and how package-time verification obtains it. Then extend the schema and semantic validator to enforce the chosen contract.

### Medium: dependency requirement strings are not constrained consistently

The source manifest requires dependency values to be non-empty strings, but does not constrain them to the proposed SemVer requirement grammar. The packaged manifest and lockfile accept dependency values as arbitrary strings, including empty strings. The lockfile's `requested` requirement is only constrained by `minLength: 1`.

ADR-006 §2.3 requires deterministic SemVer 2.0.0 range semantics. JSON Schema cannot by itself implement the complete resolver semantics, but it can reject empty/malformed requirement syntax or the project can define a separate canonical parser and fixture suite.

**Disposition:** define the accepted requirement grammar and parser contract before adding regex approximations. Use one shared conformance corpus across Go and TypeScript rather than independently maintained regexes.

### Medium: remote entrypoint semantics are under-specified

The source schema requires an entrypoint string but only applies relative-path constraints to process/WASM/container runtimes. The packaged schema similarly allows a remote runtime entrypoint to be an arbitrary string and does not require it to be non-empty in the unconditional property. This may be intentional if remote entrypoint means a URI or service identity, but ADR-006 does not define its grammar.

**Disposition:** specify the runtime-kind-specific entrypoint type: relative artifact path for local runtimes, and an explicit URI/service identifier grammar for remote runtimes. Do not treat remote strings as filesystem paths.

### Medium: fixture coverage does not establish schema parity or canonicalization

The current 14 fixture checks cover important malformed examples and semantic Executor existence, but do not demonstrate:
- identical source/package Export params/results schema semantics;
- stable canonical serialization or digest calculation;
- cross-language SemVer parsing and dependency resolution;
- package artifact/manifest cross-reference integrity;
- duplicate normalized archive/artifact paths or case-collision behavior.

These are not all JSON Schema responsibilities. They require semantic validators and deterministic test vectors.

**Disposition:** split validation into structural schema tests, semantic manifest/package tests, and cross-language canonicalization/resolver conformance tests. Keep digest verification separate from schema validation.

### Low: the package provenance object is unconstrained

The packaged schema currently permits any object under `provenance`. That avoids prematurely freezing provenance fields, but also means arbitrary fields and credential-bearing data can enter a packaged manifest unless another layer rejects them. ADR-006 states credentials must never enter manifests or lockfiles.

**Disposition:** decide a minimal allowlisted provenance structure and explicitly reject secret-bearing fields, or omit provenance until its contract is approved. Add negative fixtures for credentials once the structure is settled.

## Validation evidence

- Main CI run [49110192778](https://github.com/neuron-runtime/neuron/actions/runs/49110192778): all six jobs passed, including the V1 schema contracts, module integrity, TypeScript SDK and durable-recovery validation, Go workspace, Windows runtime-store tests and release build matrix.
- .NET workflow run [49110192740](https://github.com/neuron-runtime/neuron/actions/runs/49110192740): passed.
- Schema CI ran Ajv strict Draft 2020-12 validation and all 14 positive/negative fixtures, then passed the semantic route validator.

These results validate the reviewed code at the stated commit. They do not close issue #20 or approve ADR-006.

## Recommended review sequence

1. Architect decides operation-table ownership and remote entrypoint semantics.
2. Architect and Security settle SemVer requirement grammar, provenance allowlist and digest/canonicalization inputs.
3. Reviewer checks that source/package/lock schemas encode the approved contract without contradictory constraints.
4. Add Assembly IR, protocol-envelope and Capability-policy schemas after those contracts are accepted.
5. Extend semantic fixtures and Go/TypeScript conformance tests; keep all production runtime changes behind issue #20 approval.

## Explicit non-decisions

This review does not approve ADR-006, alter the public V1 runtime/protocol, authorize Phase 1 implementation, or enable generation garbage collection. Existing CapabilityRuntime compatibility and the ADR-005 crash-safe pinning gate remain in force.
