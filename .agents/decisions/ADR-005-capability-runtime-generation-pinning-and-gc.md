# ADR-005: Capability-runtime generation pinning and garbage collection

- Status: proposed
- Date: 2026-12-07
- Owners: architect, security
- Related: ADR-004, T-209, T-211

## Context

ADR-004 makes replacement transactional by publishing a new active digest while retaining older immutable generations. The store's per-version lock protects pointer lookup, activation, migration, and removal. It does not protect the lifetime of a consumer after `Get` returns.

A consumer can resolve generation A, release the short-lived version lock, and continue executing from A while a later replacement activates B. Deleting A because it is no longer named by `active.json` would invalidate that consumer. Age-based retention is not proof of quiescence.

The N.O.R.E. plugin resolves installed directories and creates process/WASM adapters. Process runtimes may outlive one invocation and are managed by the runtime host. A generation pin must therefore cover the actual resource lifetime, not only the lookup call.

## Decision

Do not delete inactive generations as part of Install, Replace, Remove, startup reconciliation, or periodic background work. Keep old generations until an explicit, crash-safe pin protocol is implemented and validated on Unix and Windows.

The intended protocol is a persistent per-generation OS lock:

- Pin key: a stable hash of the canonical `(type, version, digest)` tuple.
- Lock file: `<store>/.pins/<key>.lock`, outside version directories so deleting a version cannot unlink a held lock.
- Consumers acquire a shared/read pin before using a generation and retain the handle until the adapter/runtime can no longer access that generation.
- Garbage collection acquires the per-version lock first, confirms the candidate is not active, then attempts the generation pin exclusively and non-blockingly. A busy pin means “in use”; skip it.
- Keep lock files permanently. Unlinking a lock file while another process holds it can create two independent lock inodes and invalidate mutual exclusion.
- Use one global lock order everywhere: version lock, then generation pin. Do not acquire them in reverse order.
- `Remove` must use the same pin check and return a typed in-use error rather than recursively deleting pinned generations.

The lock primitive should be shared by the application store and N.O.R.E. without introducing an application-module dependency into N.O.R.E. Put the cross-platform primitive in the shared module (or a narrowly scoped shared subpackage), with Unix shared/exclusive flock and Windows shared/exclusive LockFileEx semantics. Keep metadata validation and generation enumeration in the application store.

## Consumer lifecycle requirement

A pin is valid only while every process that can use the artifact is covered by it. Holding a pin only in the N.O.R.E. manager is insufficient if a child process runtime can survive a manager crash.

Before enabling GC, process-runtime containment must guarantee one of these equivalent outcomes on each supported OS:

1. the runtime child cannot outlive the N.O.R.E. process that owns the pin (for example, Unix parent-death/process-group handling and Windows Job Object kill-on-close); or
2. the child inherits/owns a pin handle that remains held until the child exits.

The implementation must prove this for abrupt termination, not only graceful shutdown. WASM execution is in-process and can use an adapter-lifetime pin.

If a platform cannot guarantee consumer lifetime, GC must remain disabled there. Do not substitute a lease TTL or mtime heuristic for proof of quiescence.

## API direction

Keep ordinary metadata lookup distinct from a pinned runtime acquisition:

```go
type GenerationPin interface {
    Installed() *Installed
    Close() error
}

func (s *FileassemblyStore) Acquire(
    ctx context.Context,
    typ, version string,
) (GenerationPin, error)

func (s *FileassemblyStore) Collect(
    ctx context.Context,
    typ, version string,
    opts CollectOptions,
) (CollectResult, error)
```

The acquisition sequence is atomic with respect to activation and collection:

1. acquire the version lock;
2. resolve the authoritative active digest;
3. acquire the shared pin for that exact digest;
4. verify the digest directory and install record while still holding the version lock;
5. release the version lock and return the pin.

Collection holds the version lock for the candidate decision, never considers the active digest, and deletes a candidate only after obtaining its exclusive pin. It should report deleted, retained-active, retained-in-use, invalid, and failed candidates separately. Default CLI behavior should be dry-run; destructive collection requires an explicit apply flag.

## Crash and migration behavior

- Kernel-managed locks release automatically when the last owning handle closes or the process exits.
- Lock files remain on disk and are not stale state; their presence does not mean a generation is pinned.
- If a process dies but leaves a child runtime alive, the consumer-lifecycle requirement is violated and GC must not be enabled until process containment or child-owned pins fix it.
- Legacy digest paths are canonicalized before pin-key generation. The digest stored in records remains the canonical `sha256:<hex>` value.
- Corrupt pointers, malformed records, path traversal, reparse points, and ambiguous legacy layouts fail closed and are never GC candidates.

## Required validation

- Shared and exclusive pin acquisition across multiple processes on Linux and Windows.
- Pin acquisition racing with Replace and Collect; no consumer receives a deleted generation.
- Long-lived process and WASM adapters retain their generation pins until close.
- SIGKILL/TerminateProcess of the manager with a child runtime: prove the child is terminated or independently retains the pin.
- PID reuse, container PID namespaces, and process identity uncertainty never cause premature reclamation.
- GC interruption at every deletion boundary is idempotent and cannot delete the active generation.
- Remove refuses pinned generations; replacement continues to activate without waiting for old readers.
- Full workspace race tests, standalone module integrity, flagship tests, and the complete development script.

## Consequences

- Disk use can grow until explicit collection is run. This is intentional and preferable to invalidating a live runtime.
- GC is a separate lifecycle feature, not a side effect of replacement.
- T-211 remains planned until process containment and cross-platform pin semantics are implemented and tested.

## Implementation note — process lifecycle hardening

The process provider now terminates Unix process groups on ordinary cancellation and legacy execution timeout, and it reaps pooled workers through `exec.Cmd.Wait`. This is useful shutdown hardening but is not proof of process-tree containment after an abrupt N.O.R.E. crash: process groups have no parent-death semantics, and a descendant can escape its group. Windows remains direct-child-only pending safe Job Object assignment and lifecycle tests.

Accordingly, this note does not relax the ADR's collection gate. Consumer pins and generation GC remain disabled until every supported platform has a proven crash-safe containment or independent child-held pin strategy.


## Verification evidence — abrupt parent termination

The Linux process-provider suite includes a negative conformance test that kills the N.O.R.E.-like parent with SIGKILL after it launches a worker process group. The worker and a shell-launched descendant are expected to remain alive, demonstrating that process-group isolation alone does not provide parent-death cleanup. The test cleans up the orphaned group after asserting the behavior.

This test documents the current boundary; it is not a containment mechanism. Generation pins must remain unwired and collection disabled until a design protects the generation across abrupt host termination and the lifetime of any process that can still access it.
