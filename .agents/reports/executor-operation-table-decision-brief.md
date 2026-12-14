# Executor operation-table contract decision brief

- Branch: `contract-map`
- Baseline: `726e3c63f18da90e4b33883f22be58ea922c9584`
- Related ADR: [ADR-006](../decisions/ADR-006-neuron-v1-module-executor-contracts.md), proposed only
- Gate: [Issue #20](https://github.com/neuron-runtime/neuron/issues/20)
- Status: coordinator recommendation for Architect, Reviewer and Security; not an approved contract.

## Problem statement

ADR-006 defines each Export as a tuple of `(executor ID, operation ID)`. It also says an Executor advertises an operation table and that package verification checks each Export route against that table. The current proposed schemas do not define an Executor operation table. The source and package manifests only define the operation ID on each Export.

The current validator at `scripts/validate-module-routes.mjs` checks only that each Export's `executor` key exists in `executors`. It does not check the `operation` value. The four route fixtures cover existing/missing Executor references, not supported/unsupported operations. Therefore, the current green schema job does not verify the operation-table invariant described in ADR-006.

## Evidence from the current implementation

The existing CapabilityRuntime model is not a direct precedent for multi-operation Executor routing:

- `shared/types/capabilityruntime/manifest.go` models one runtime package with a list of capability names.
- `shared/protocol/capabilityruntime/v1/capability_runtime.proto` exposes a generic Execute request and does not define a named operation dispatch table.
- The Go SDK's `capabilityruntime.Handler` has one Execute handler (or one ExecuteWithRequest handler).
- The .NET SDK's `ExecutorHandler` likewise exposes one Execute delegate.
- The existing compatibility package therefore has a single-handler execution shape; it cannot be assumed to implement the proposed Module Export → Executor operation routing without an explicit adapter rule.

The detailed current-state evidence is recorded in `.agents/reports/R-108-runtimes-builtins.md`. This report distinguishes that existing behavior from the proposed Module/Executor model.

## Design alternatives

### A. Export declarations are the manifest source of truth; Executor advertises a runtime set

The manifest continues to declare each Export's Executor ID and operation ID exactly once. The expected operation set for an Executor is derived by grouping all Export operation IDs by Executor ID. The Executor protocol handshake advertises the operations actually implemented by the running Executor. The runtime compares the normalized advertised set with the expected set and fails closed on missing or unexpected operations.

Advantages:
- No duplicated operation list in source/package manifests.
- Existing Export routing remains the single declarative source of truth.
- The handshake verifies the actual running implementation, not just manifest syntax.
- Multi-Export-to-one-Executor routing is naturally represented.

Limitations:
- Runtime handshake validation is necessarily a runtime check. It cannot prove that arbitrary untrusted code will behave correctly for every operation.
- Package-time static verification needs a build-generated descriptor or test harness; the installer must not execute untrusted artifacts merely to inspect their operation table.
- The protocol must define whether extra advertised operations are rejected (recommended: yes, exact set equality).

### B. Add an explicit operations array to each Executor manifest entry

Each Executor declares its supported operation IDs, and every Export must reference an ID in that array. The protocol handshake must still match the declared array.

Advantages:
- JSON Schema plus semantic validation can reject dangling operation references without launching code.
- The packaged manifest carries an explicit Executor capability declaration.

Limitations:
- Operation IDs are duplicated between Export declarations and Executor declarations.
- Every authoring/build tool must keep both declarations synchronized.
- A schema alone cannot prove that the executable implements the declared list.
- If the SDK generates the array, generation and source-of-truth rules must be specified; otherwise drift is inevitable.

### C. Keep operation tables only in runtime metadata

The Executor artifact or protocol handshake alone advertises operations, while Export declarations continue to name operation IDs.

Advantages:
- No operation-list duplication in manifests.
- Executor implementation owns its dispatch table.

Limitations:
- A static package verifier cannot establish that Export references are supported without running the artifact or parsing a separate descriptor.
- The package is less self-describing.
- Runtime-only discovery shifts more failures from install/build time to activation time.

## Coordinator recommendation

Prefer **Alternative A**, with a narrowly specified protocol handshake:

1. The source and packaged manifest remain the sole declarative source for Export routing.
2. For each Executor ID, derive the expected operation set from all Exports whose `executor` equals that ID.
3. The Executor handshake advertises a normalized, duplicate-free operation ID set.
4. Before marking an Executor ready, the runtime requires exact set equality between expected and advertised operations. Missing, extra, duplicate, malformed or unknown operation IDs fail activation with a stable diagnostic.
5. The runtime routes an invocation only after successful handshake validation. It does not dynamically discover or silently remap an Export.
6. Build tooling may run a declared conformance command in the controlled build environment, but installation must never execute an untrusted artifact solely to inspect its operation table.
7. A future static descriptor is acceptable only if it is generated from the same Export declarations, included in the immutable package digest domain, and treated as a verification aid—not an independent source of truth.

This recommendation preserves one manifest declaration per public operation while still validating the real Executor at activation. It requires ADR-006 to distinguish structural package validation from runtime handshake conformance; the phrase "package verification" should not imply that an installer launches arbitrary package code.

## Required protocol decisions

Architect and Security should explicitly decide:

- Whether handshake operation IDs are exact-set compared (recommended) or permit extra private operations (not recommended for the first contract).
- Whether the advertised list is required, ordered, unique, and case-sensitive. Recommendation: required, sorted canonically for serialization, unique, lowercase grammar identical to Export operation IDs.
- The stable failure code and whether mismatch is retryable. Recommendation: non-retryable configuration/integrity failure; do not enter readiness.
- Whether operation IDs are Executor-local (ADR-006 currently says yes) and whether the same ID may appear under different Executors (recommend yes).
- How a single-handler legacy CapabilityRuntime adapter exposes its one default operation, and how that mapping is explicitly configured rather than guessed.
- Whether protocol handshake includes Export schema fingerprints or only operation IDs. If fingerprints are included, define normalization and digest domain before making them compatibility guarantees.

## Required follow-up tests after approval

1. Multiple Exports routed to one Executor derive one expected operation set.
2. One Module containing multiple Executors derives independent operation sets.
3. Missing operation, extra operation, duplicate operation, malformed operation and wrong-case operation all fail activation.
4. A valid handshake permits dispatch to each declared operation.
5. A mismatched handshake never transitions the Executor to ready.
6. Legacy single-handler adapter maps only the explicit compatibility operation and rejects ambiguous multi-Export conversion.
7. Cross-language protocol fixtures produce identical canonical operation-set encoding.

## Scope and safety boundary

This brief does not modify production runtime behavior, SDK handlers, protocol definitions or public schemas. ADR-006 remains proposed, issue #20 remains open, and no Phase 1 implementation is authorized. The recommendation must be accepted by the designated Architect, Reviewer and Security owners before implementation.
