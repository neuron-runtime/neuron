# Neuron V1 contract closure plan

- Branch: closure-plan
- Inspected baseline: 36c3c2d14c9d74f02abfaa73d34af04fc76b61e1
- Tracking gate: https://github.com/neuron-runtime/neuron/issues/20
- Related proposals: ADR-006; v1-schema-contract-coverage-review.md; executor-operation-table-decision-brief.md; v1-compatibility-migration-matrix.md
- Status: coordinator execution plan; architecture remains proposed and implementation remains gated.
- Product version: Neuron V1. This plan closes a V1 contract gate, not a second major-version track.

## 1. Executive assessment

Issue #20 is not ready to close. Significant draft work exists, but several required contract deliverables are absent and the existing drafts have not received the required Architect, Reviewer and Security approval.

The current state is:

- Drafted: a broad domain/architecture ADR, source Module schema, packaged Module schema, Module lock schema, strict schema CI, representative structural fixtures, a semantic Export-to-Executor existence validator, and focused reports on schema gaps, operation-table ownership and migration compatibility.
- Partially specified: the Module/Export/Executor identity model, dependency and lock semantics, Assembly IR, fixed Capability policy, protocol V1, operation-table validation, digest domains and security invariants.
- Not delivered as machine-checkable contracts: Assembly IR schema, Executor protocol-envelope schema, fixed Capability-policy schema, and a complete Export schema source-of-truth pipeline with generated TypeScript and runtime validators.
- Not approved: ADR-006 and its proposed schemas, the operation-table recommendation, migration policy, compatibility window and security controls.

A passing CI run proves that the checked code and fixtures passed at that commit. It does not prove architecture completeness, resolve remaining design choices, or substitute for owner sign-off.

**Recommendation:** keep issue #20 open and keep all Phase 1+ production implementation blocked until sections 6 and 7 are satisfied. The Architect, Reviewer and Security can resolve the decision register below without speculative code changes.

## 2. Deliverable closure matrix

Statuses mean: Drafted = artifact exists but is not approved; Partial = meaningful content exists with material gaps; Missing = required artifact/pipeline is absent; Review pending = written work exists but required approval has not been recorded. None means approved.

| Issue #20 deliverable | Current artifact/evidence | Status | Remaining closure work | Required owners |
|---|---|---|---|---|
| Architecture decision records defining domain, dependency direction and invariants | ADR-006 covers glossary, layer direction, identities, versioning, packaging, digests, lock, Assembly, policy, protocol, migration and security. ADR-005 governs generation pinning/GC safety. ADR-006 §§1–11; ADR-005 §§1–4. | Drafted; review pending | Resolve section 3 decisions, reconcile ADR wording with current implementation and other artifacts, and record explicit Architect decision, Reviewer approval and Security sign-off. | Architect; Reviewer; Security |
| Versioned source Module schema | schemas/neuron.module.schema.json; strict Draft 2020-12 validation in scripts/validate-module-schemas.sh. Schema declares Export and Executor maps and references JSON Schema for Export params/results. | Drafted; review pending | Confirm Module IDs, dependencies, runtime-specific entrypoints, operation IDs, paths and Export schema placement. Add accepted semantic fixtures and schema-versioning policy. | Architect; Reviewer; Security for trust/path/runtime fields |
| Versioned packaged Module schema | schemas/neuron.module.package.schema.json; strict Draft 2020-12 validation and positive/negative fixtures. | Drafted; review pending | Confirm package/artifact cross-references, provenance allowlist, normalized artifact paths, platform/digest rules, Executor descriptor and operation-table representation. | Architect; Reviewer; Security |
| Versioned Module lock schema | schemas/neuron.modules.lock.schema.json; strict Draft 2020-12 validation and fixtures. | Drafted; review pending | Settle requirement grammar, source/Registry identity, deterministic ordering, conflict behavior, exact artifact/digest fields, atomic update guarantees and legacy pin import. | Architect; Reviewer; Security |
| Versioned Assembly IR schema | ADR-006 §6 describes DAG, structural scopes, references, fan-out/fan-in, detached boundaries and diagnostics. Current TS manifest is packages/assembly-sdks/typescript/src/manifest.ts. | Missing | Decide canonical node/scope/reference identities, edge semantics, join behavior, detached-child rules, diagnostics and evolution strategy; then author the schema and positive/negative golden fixtures. Preserve current fan-in semantics: one incoming Binding per source, with an individual mapping restricted to one source. | Architect; Reviewer |
| Versioned Executor protocol-envelope schema | ADR-006 §8 describes proposed neuron/executor/v1 handshake and invocation. Current protocol is shared/protocol/capabilityruntime/v1/capability_runtime.proto, a legacy CapabilityRuntime service. | Missing | Decide handshake identity, operation advertisement, exact-set semantics, schema fingerprints, invocation/idempotency identities, structured errors, retryability, cancellation, deadlines, feature negotiation, transport bindings and compatibility behavior. Then author versioned envelopes and cross-language fixtures. | Architect; Reviewer; Security |
| Versioned fixed Capability-policy schema | ADR-006 §7 specifies proposed fields/defaults and separates policy from Executor params and deployment-level wait/timer policy. Current TS fields are RuntimeConfig in capability.ts. | Missing | Approve fixed field set, defaulting, duration grammar, total-attempt counting, max attempts, retryability behavior, timeout scope and detach boundary. Add schema and defaults/negative fixtures. | Architect; Reviewer; Security for retry/resource effects |
| One source of truth for Export params/results, generated TS types and runtime validators | ADR-006 §3 proposes JSON Schema Draft 2020-12 as canonical. Current Assembly manifest carries PortManifest arrays; current TS schema builder supports runtime-schema and type-only declarations. | Partial | Decide canonical storage/normalization, generator direction, runtime validator ownership, schema fingerprint/canonicalization, compatibility/refinement rules and behavior for existing type-only declarations. Prove TS and runtime validators consume the same normalized contract. | Architect; Reviewer; Security where validation/trust boundary changes |
| Validation that Capability refinements remain type-compatible with Export contracts | ADR-006 §3 says refinements may narrow accepted inputs and strengthen output guarantees, but may not widen inputs, weaken outputs, add/remove fields or change field types. Current SDK tests are not the complete cross-boundary proof. | Partial; evidence missing | Define variance for input/output schemas, including optional/nullable fields, object properties, arrays, enums, bounds and unknown fields. Add compile-time and runtime positive/negative conformance fixtures. | Architect; Reviewer |
| Explicit incompatibility/migration matrix | v1-compatibility-migration-matrix.md in PR #32 maps manifests, package identities, transports, handlers, build/deployment records, Assembly, policy, built-ins, generation pins, converter boundary and tests. | Drafted; review pending | Review the single-handler adapter, legacy package retention window, explicit conversion inputs, schema recovery, lock import and in-flight durable execution guarantees. Incorporate accepted decisions into ADR-006; keep old records immutable. | Architect; Reviewer; Security |
| Security model covering untrusted code, metadata, digest, paths, credentials, permissions and isolation | ADR-006 §10 contains security invariants; AGENTS.md requires treating executors as arbitrary untrusted code and using runtime isolation. ADR-005 defines crash-safe generation pins/GC preconditions. | Partial; Security sign-off outstanding | Convert prose into a threat/control matrix with trust boundaries, assets, attacker capabilities, mitigations, enforcement owner, failure mode and tests. Settle provenance authenticity vs digest integrity, archive resource limits, path normalization/collision rules, build sandbox/environment allowlist, secret handling, backend permission enforcement, remote trust and runtime isolation. | Security; Architect; Reviewer |

## 3. Decision register that must be closed before schemas freeze

The recommendation column is a discussion aid, not an approved answer.

| Decision | Current position / unresolved ambiguity | Required decision and evidence | Decision owner / reviewers |
|---|---|---|---|
| Domain hierarchy and identity ownership | ADR-006 defines Module, Export, Capability, Executor, Executor Runtime and worker. Module ID grammar and some normalization/collision cases still need explicit approval. | Approve ID grammars, scope, case/Unicode policy, reserved values, canonical encoding and diagnostics. Add common valid/invalid vectors. | Architect; Reviewer; Security |
| Export-to-Executor operation source of truth | ADR-006 requires an advertised operation table; current schemas describe Export operation IDs but no Executor operations array, and the route validator currently checks only that the referenced Executor exists. | Decide authoritative source. The operation brief recommends deriving expected operations from Export declarations and exact comparison against a runtime handshake before readiness. Confirm or replace this proposal. Test missing/extra/duplicate/malformed/wrong-case operations and failure-before-ready. | Architect; Reviewer; Security |
| SemVer requirement grammar and prerelease policy | ADR-006 proposes SemVer 2.0.0 and deterministic highest-compatible selection, but schema strings and parser conformance are incomplete. | Define accepted grammar, prerelease opt-in, build metadata treatment, invalid-range diagnostics and one shared Go/TypeScript corpus. Do not substitute inconsistent regexes for a canonical parser. | Architect; Reviewer |
| Registry precedence and immutable conflicts | Source priority, stable tie-breaks, yanked release behavior and source overrides are proposed but require acceptance as one consistent resolution model. | Approve candidate order, override semantics, same Module/version different digest failure, and behavior when exact locked bytes disappear. Add resolver conflict fixtures. | Architect; Reviewer; Security |
| Digest domains and canonicalization | ADR-006 distinguishes archive, packaged-manifest, Executor tree, package and generation identity; exact tree encoding and platform/mode semantics remain unresolved. | Specify canonical JSON, UTF-8, ordering, file types, executable bit, path normalization, symlink/special-file treatment and digest-domain membership. Publish cross-language golden vectors. | Architect; Security; Reviewer |
| Remote entrypoint semantics | Current schema treats runtime kinds differently, but remote endpoint/service identity grammar is not defined. | Decide URI vs opaque service identity, authority/transport restrictions, credential prohibition, normalization and endpoint trust. Add runtime-kind-specific schema and semantic tests. | Architect; Security; Reviewer |
| Lockfile ownership and mutation | ADR-006 proposes neuron.modules.lock as sole mutable project dependency lock; migration from .neuron/capabilityRuntimes.json is conditional on exact identities/digests. | Approve sole-source rule, canonical ordering, atomic write/readback, conflict handling, removal of duplicate pin sources and unresolved/missing legacy pin behavior. | Architect; Reviewer; Security |
| Export schema/refinement semantics | ADR-006 identifies JSON Schema as canonical, but does not fully define normalization, type-only declarations, generator direction or variance. | Define input contravariance/output covariance rules and test optional/nullable/unknown-field/bounds/enum behavior. Ensure TS types and runtime validation derive from one normalized source. | Architect; Reviewer |
| Assembly DAG, structural scopes and joins | Existing SDK supports fan-in through separate incoming bindings and supports multiple incoming bindings to the same target; one mapping may reference at most one source. ADR-006 proposes structural invocation scopes and all-required references. | Approve canonical IR version, deterministic IDs, edge extraction, join readiness, optional-source handling, conditions, cycles, missing references, detached child ownership, cancellation, cross-scope rules and diagnostics. Add lowering-equivalence fixtures. | Architect; Reviewer |
| Fixed Capability policy | ADR-006 specifies wait/detach, timeout and retry fields, but attempt limits, duration grammar and relation to current error semantics need approval. | Approve defaults, maximum attempts, positive duration grammar, total-attempt vs retry count, timeout across invocation/backoff, retryability fallback and detached scope behavior. Keep deployment wait/timer policy separate. | Architect; Reviewer; Security |
| Executor protocol and transport | ADR-006 §8 proposes identity/operation/schema handshake, invocation identity, structured errors and lifecycle. Legacy gRPC and Go JSON transports differ materially. | Approve fields, wire compatibility, handshake checks, error taxonomy, retryable classification, concurrency/backpressure, cancellation/deadline, health/shutdown, resume and transport parity. Add Go/.NET golden fixtures. | Architect; Reviewer; Security |
| Legacy single-handler compatibility | Current Go and .NET SDKs expose a single Execute handler; legacy Execute does not identify a public operation ID. A manifest's capability-name list does not prove multiple dispatch cases. | Decide whether a default adapter operation is supported, whether multiple Export names may explicitly alias it, what requires a rebuild, and how long legacy handlers remain supported. Never infer operation mappings. | Architect; Reviewer; Security |
| V1 migration and retention window | Matrix recommends preserving old manifests, archives, deployment records and durable executions; actual deprecation period is undecided. | Approve read/adapter/converter window, old-lock import rules, converter UX, old CLI/API aliases, rollback and in-flight execution retention. | Architect; Reviewer; Security |
| Security controls and provenance | ADR-006 says digest verification is not publisher authenticity and credentials do not belong in manifests/locks. Provenance shape and enforcement model are not frozen. | Approve allowlisted provenance, authenticity/attestation, credential exclusion, build sandbox, archive limits, path protections, permissions and isolation. Add negative tests and threat-model review. | Security; Architect; Reviewer |

## 4. Evidence and test layers required for closure

Contract validation must be split into distinct layers. Passing structural schema validation must not be described as proving runtime conformance, authenticity or security.

| Layer | Required evidence | Current evidence / next gap |
|---|---|---|
| Structural schemas | Strict Draft 2020-12 validation for source, package, lock, Assembly IR, protocol and Capability policy; reject unknown fields where contract is closed. | Current CI validates only source/package/lock schemas with Ajv strict mode. Assembly, protocol-envelope and policy schemas remain absent. |
| Semantic manifest validation | Export references existing Executor; operation membership and Module-local identity rules; package/artifact cross-references; dependency grammar; remote/local entrypoint semantics. | Current scripts/validate-module-routes.mjs checks Executor existence only. It does not validate operation implementation/advertisement. |
| Schema source-of-truth conformance | Canonical Export schema produces compatible TS types and runtime validators; Capability refinements obey approved variance. | Current SDK supports builder/runtime schemas and type-only declarations. No complete Module Export generator and cross-boundary variance suite is proven. |
| Canonicalization and digest conformance | Go and TypeScript produce byte-identical canonical manifests, dependency locks and Executor tree digests for shared vectors. | Not established by the current 14 structural/semantic fixtures. |
| Package/install security | Archive traversal, normalized duplicate/case-collision paths, symlinks/reparse points, hardlinks, special files, decompression limits, oversized metadata and atomic replacement tests. | ADR-006 describes invariants; complete adversarial test evidence and approved limits remain outstanding. |
| Protocol conformance | Go and .NET share handshake, identity, operation, schema, error, cancellation, timeout and resume vectors. Mismatch fails before readiness/user-code dispatch. | Current proto and SDKs test the legacy CapabilityRuntime contract; new Executor V1 envelope and conformance suite are absent. |
| End-to-end compatibility | Legacy golden fixtures continue to run against exact frozen builds/generations; new Module path remains separate; explicit converter is deterministic and dry-run-first. | PR #32 provides migration analysis and proposed tests, not an implemented converter/adapter. |
| Durable lifecycle and GC safety | Pins cover every process/descendant capable of using a generation; crash, restart, replacement and collection races are tested per supported OS. | ADR-005 remains the governing safety gate. GC must remain disabled wherever consumer lifetime is not proved. |

## 5. Ownership and review workflow

The repository ownership map assigns .agents/** to the coordinator, while public-contract/module-boundary decisions require Architect sign-off and protocol/runtime/registry/installer/artifact/storage/security-sensitive changes require Security sign-off. Non-trivial changes require Reviewer sign-off. See .agents/ownership.yaml lines 48–50 and 87–97.

| Role | Accountability for issue #20 | Required record |
|---|---|---|
| Architect | Owns domain and contract decisions; resolves the decision register and accepts ADRs/schemas. | Explicit decision/approval on ADR and issue #20, including alternatives rejected and any deferred decisions. |
| Reviewer | Checks internal consistency, scope, compatibility, diagnostics, tests and alignment with AGENTS.md. | Review approval on decision artifacts and the implementation-ready schema/protocol package. |
| Security | Owns security control decisions and sign-off for untrusted code, metadata, artifact integrity, permissions, secrets, build isolation and protocol trust. | Threat-model/control review and explicit sign-off; unresolved high-risk items remain blockers. |
| Coordinator | Maintains ledger, evidence, branch/PR sequencing, decision register and issue gate. Does not substitute for Architect or Security. | Updated ledger, review packet, links and accurate status; no self-approval of architecture. |
| Implementing owners | Implement only after approval, with path ownership and required sign-offs from .agents/ownership.yaml. | Tests, implementation evidence, code review and recorded hand-off. |

No individual reviewer identity is recorded by this plan. Role names in the ownership map are requirements, not evidence that a human has approved the work.

## 6. Recommended execution sequence

| Order | Work package | Output | Exit gate |
|---|---|---|---|
| 1 | Architect decision workshop | Resolve domain/identity, operation-table, SemVer/Registry, digest, lock, Assembly, policy, protocol and migration choices in section 3. | No unresolved normative behavior in ADR-006; accepted decisions linked from issue #20. |
| 2 | Security threat-model review | Threat/control matrix for Registry, build, archive, installer, store, Executor Runtime, remote endpoint, provenance, credentials and crash lifetime. | Security confirms enforcement owners and failure-closed behavior; high-risk gaps have approved mitigations. |
| 3 | Reviewer consistency pass | Cross-artifact review of ADR, source/package/lock schema, Assembly schema, protocol schema, policy schema and migration matrix. | No contradictory names, IDs, versioning, validation, digest, policy or migration rules. |
| 4 | Contract artifact completion | Author the three missing schemas, settle schema source-of-truth/generator pipeline, expand semantic/canonicalization fixtures. | All required artifacts versioned, machine-checkable and reviewed; conformance fixtures pass. |
| 5 | Approval checkpoint | Record Architect, Reviewer and Security approvals; explicitly accept or defer each residual issue with rationale and owner. | Issue #20 acceptance criteria met; no unresolved ambiguity affects later implementation. |
| 6 | Phase 1 implementation authorization | Create a separate implementation plan/PR set for approved contracts only. | Explicit authorization recorded in issue #20; all implementation work remains on feature branches. |

Do not start production Phase 1 renames, Module loader/installer, protocol replacement, lock enforcement, converter or runtime activation logic while steps 1–5 remain open. Test infrastructure may be prepared only where it does not encode an unapproved contract.

## 7. Issue #20 closure checklist

Issue #20 may be closed only when every item below has a reviewable artifact and approval evidence:

- [ ] Canonical domain glossary, identities, normalization and dependency direction approved.
- [ ] SemVer, Registry precedence, immutable digest conflict and lock behavior approved.
- [ ] Source/package/lock schemas approved and semantically validated.
- [ ] Assembly IR schema approved, including structural scopes, fan-out, fan-in, detached ownership and diagnostics.
- [ ] Executor protocol-envelope contract approved, including exact handshake and operation conformance.
- [ ] Fixed Capability-policy schema approved, with defaults and separation from Executor params and deployment wait/timer policy.
- [ ] One canonical Export schema source feeds TypeScript types and runtime validators; refinement compatibility is proven.
- [ ] Migration matrix reviewed; legacy handler mapping, conversion, lock import, retention and in-flight durable execution behavior approved.
- [ ] Security threat/control model approved; enforcement and adversarial tests identify no unowned high-risk control.
- [ ] Reviewer confirms the artifacts are internally consistent and every later implementation issue can follow them without inventing a competing representation.
- [ ] Explicit Architect and Security sign-off is recorded, with Reviewer approval.
- [ ] Neuron Studio remains explicitly outside this initiative.

Until then, issue #20 remains open, ADR-006 remains proposed, schemas remain draft contracts, and no Phase 1 implementation is authorized.

## 8. Evidence references

Primary inspection anchors (file:line) used by this plan:

- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:1-21 — proposal status, owners, gate and decision summary.
- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:34-51 — domain glossary and dependency direction.
- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:52-73 — identity, SemVer and Registry proposal.
- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:74-96 — manifests, schemas and digest domains.
- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:97-117 — lockfile and Assembly IR proposal.
- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:118-147 — Capability policy and Executor protocol proposal.
- .agents/decisions/ADR-006-neuron-v1-module-executor-contracts.md:148-177 — migration, security and review blockers.
- .agents/reports/v1-schema-contract-coverage-review.md:17-68 — missing schemas, operation routing, dependency grammar, remote endpoint, canonicalization and provenance gaps.
- schemas/neuron.module.schema.json:1-189; schemas/neuron.module.package.schema.json:1-187; schemas/neuron.modules.lock.schema.json:1-173 — the three currently proposed schema artifacts.
- scripts/validate-module-schemas.sh:1-28 — current schema fixture validation command set.
- scripts/validate-module-routes.mjs:1-23 — current semantic Export/Executor existence validation.
- packages/assembly-sdks/typescript/src/schema.ts:1-100 and capability.ts:395-446 — runtime schema builder and type-only/runtime schema declaration forms.
- packages/assembly-sdks/typescript/src/manifest.ts:1-137 — current Assembly/Capability/Port manifest representation.
- packages/assembly-sdks/typescript/test/assembly.test.ts:207-255 — current multi-source fan-in behavior and incoming-binding tests.
- shared/protocol/capabilityruntime/v1/capability_runtime.proto:23-136 — current legacy service, Initialize and Execute message shapes.
- shared/types/capabilityruntime/manifest.go:24-65 — legacy manifest/protocol identifiers and package format.
- shared/types/capabilityruntime/resolved.go:3-67 — current frozen CapabilityRuntime identity carried into execution.
- .agents/decisions/ADR-005-capability-runtime-generation-pinning-and-gc.md:18-43 and :85-110 — pin ownership and GC safety requirements.
- .agents/ownership.yaml:48-50 and :87-97 — coordinator ownership and review/sign-off triggers.

Current CI evidence for prior commits is recorded in .agents/ledger.yaml. CI must be checked against the final head of each PR; prior green runs must not be attributed to later documentation commits.
