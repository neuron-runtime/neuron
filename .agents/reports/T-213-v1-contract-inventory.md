# T-213 — Neuron V1 current-state contract inventory

- Branch: `feature/flagship-example-and-runtime-hardening`
- Inspected HEAD: `a8fb14f60d93488c25c2298e28053bead6740d7d`
- Prior baseline: `d3330b508ce9583ff375a952a7d4bd356d1fafb4`
- Status: inventory complete; architecture approval remains open under issue [#20](https://github.com/neuron-runtime/neuron/issues/20).

## 1. User-authored changes since the prior review

The branch advanced by three commits:

- `0f9a7cbb` — add the Neuron V1 architecture roadmap.
- `14330095` — clarify the composite Capability invocation example.
- `a8fb14f6` — align the V1 SDK example with per-Capability policy.

The compare API reports one changed path across this range: `todos/NEURON_V1.md`, added with 1,395 lines. No source implementation changed in these commits. The roadmap explicitly labels itself planned, excludes Neuron Studio, orders implementation behind Phase 0, and links issue #20 as the architecture gate.

## 2. Verified current implementation boundaries

| Concern | Current repository location | Verified current shape |
|---|---|---|
| Shared distributable contract | `shared/types/capabilityruntime/manifest.go` | `neuron/v1`, kind `CapabilityRuntime`, one runtime manifest, capability-name list, one runtime backend declaration and platform artifacts. |
| Shared invocation transport | `shared/types/capabilityruntime/protocol.go` | JSON request carries params and optional resume; response carries result/error/optional suspend. Environment identity is capability-runtime type, version and digest. |
| Application distribution lifecycle | `application/capabilityruntime/**` | Registry, requirement, resolver, package, verifier, installer, install record and store are currently grouped under CapabilityRuntime. |
| Runtime generation lease | `application/capabilityruntime/store/generation.go` | Active and exact-generation acquisition serialize validation and shared pin acquisition with the per-version lock. Exact-generation acquisition checks directory safety and install-record type/version/digest identity. |
| N.O.R.E. integration | `nore/internal/contracts/capabilityruntime.go` and `nore/internal/plugin/**` | N.O.R.E. consumes capability-runtime contracts and hosting/provider integration; registry and installation are application concerns. |
| TypeScript authoring | `packages/assembly-sdks/typescript/src/capability.ts`, `assembly.ts` | Capability definitions and Assembly composition are authoring-time constructs; the Assembly SDK emits `neuron/v1` Assembly manifests with capabilities and bindings. |
| Go Executor SDK (current name) | `packages/executor-sdks/golang/**` | Package still exposes capability-runtime naming and includes worker generation-pin retention/validation. |

## 3. Architecture constraints already established in repository policy

- `AGENTS.md` requires source-language-specific loading to converge on a canonical source-independent representation.
- Compiler code must not perform Registry lookup, download, install or launch work.
- Registry, Resolver, Installer, immutable Store and Executor Runtime are separate responsibilities.
- External executables are untrusted; digest verification is not equivalent to provenance/authenticity.
- Runtime GC cannot be enabled without crash-safe consumer lifetime proof on each supported platform.
- `.agents/ownership.yaml` assigns architecture decisions to the architect role and requires security sign-off for runtime, registry, resolver, installer, artifact, storage, dependency and protocol changes.

## 4. Confirmed roadmap / issue alignment

Issue #20 requires a frozen domain glossary and identities, Module manifest/package schemas, lockfile contract, Registry and Resolver semantics, Assembly DAG and detached-scope semantics, protocol V1, per-Capability policy, migration compatibility and security model. The roadmap Phase 0 checklist covers these decisions and explicitly gates later implementation.

The roadmap's per-Capability policy decision is important: it belongs to the Capability definition and must not be modeled as Module export metadata, invoke parameters or Executor input. It must also remain distinct from N.O.R.E.'s deployment-level wait/timer policy.

## 5. Contract questions that remain unresolved

These are decision inputs, not approved answers:

1. **Module identity:** exact grammar, case policy, Unicode policy, reserved names and canonical encoding for `@scope/name`.
2. **Executor identity:** whether Executor IDs are strictly Module-local, how they are normalized, and how an Export's operation identifier is validated against an Executor's advertised table.
3. **Export schema ownership:** canonical schema language and whether params/results are declared once in the Module manifest and generated into SDK/runtime contracts.
4. **Digest domains:** canonical algorithms/serialization for archive bytes, packaged manifest, extracted Module tree and each Executor artifact/tree; which digest is the stable deduplication key.
5. **Registry conflict policy:** source identity, priority tie-break, yanked releases, prerelease opt-in and same Module/version with different digests.
6. **Lockfile semantics:** direct/transitive graph representation, reproducibility metadata, atomic writes and behavior when a locked source disappears.
7. **Assembly IR:** identity inference, structural scope representation, dependency derivation, fan-in joins, detached work and legal cross-scope references.
8. **Execution policy:** fixed public policy fields/defaults, timeout scope, retry attempt counting, cancellation and detach boundaries.
9. **Protocol compatibility:** V1 service/package names, handshake and operation discovery, error taxonomy, idempotency identity, concurrency and existing runtime compatibility lifetime.
10. **Migration:** old config/pins/manifests/archives/build records/protocol and non-terminal durable executions retention policy.

## 6. CI evidence at inspected HEAD

- CI run [49032456059](https://github.com/neuron-runtime/neuron/actions/runs/49032456059): completed successfully for `a8fb14f6`.
- .NET workflow [49032456111](https://github.com/neuron-runtime/neuron/actions/runs/49032456111): completed successfully for `a8fb14f6`.

These are the latest workflow results observed during this inventory. They validate the current branch under the configured workflows; they do not approve the V1 architecture or prove the future Phase 0 deliverables.

## 7. Safe next action

Complete T-214 as an architecture-only contract freeze, with architect ownership and security review. Do not start Phase 1 renames, new manifest implementation, protocol changes, or lockfile implementation until issue #20's acceptance gate is explicitly reviewed and the canonical schemas/decisions are committed. Preserve the existing runtime pin work and keep GC disabled while descendant/crash-containment evidence is incomplete.
