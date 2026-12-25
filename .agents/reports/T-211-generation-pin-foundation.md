# T-211 — Generation pin foundation

Date: 2026-12-08
Branch: `feature/flagship-example-and-runtime-hardening`

## Implemented

The shared Go module now provides `shared/runtimepin`:

- Stable generation lock paths are derived from the absolute store root and the exact trimmed `(type, version, digest)` identity. Lock files live in `<storeRoot>/.pins`, outside version directories.
- `Acquire(ctx, path, Shared|Exclusive)` uses non-blocking OS locks and observes context cancellation while waiting.
- Unix uses `flock(LOCK_SH|LOCK_EX | LOCK_NB)` and opens the final lock-file component with `O_NOFOLLOW`.
- Windows uses shared or exclusive `LockFileEx`, opens without delete sharing, and rejects reparse-point and directory handles.
- `Lock.Close` is idempotent. Lock files are deliberately persistent and are not unlinked on release.
- `FileassemblyStore.GenerationPinPath` validates the generation identity using the store's existing path rules and returns the same store-level pin path.
- `FileassemblyStore.AcquireGenerationPin` creates/revalidates the `.pins` directory and acquires a pin without requiring callers to duplicate filesystem setup.

## Verification

Executed in the Vercel sandbox:

- `cd shared && go test -count=1 ./runtimepin` — passed, including separate-process lock contention and same-process shared/exclusive compatibility.
- `cd application && go test -count=1 ./capabilityruntime/store` — passed.
- `cd shared && go test -race -count=1 ./runtimepin` — passed on the final tree.
- `cd shared && go vet ./runtimepin` — passed.
- `GOOS=windows GOARCH=amd64 go test -c -o /tmp/runtimepin.test.exe ./runtimepin` — passed on the final tree.
- `cd application && go test -race -count=1 ./capabilityruntime/store` — passed on the final tree.
- `cd application && go vet ./capabilityruntime/store` — passed.

## Deliberately not enabled

No consumer acquisition is wired into `nore/internal/plugin`, no store deletion path is made pin-aware, and no generation collector is implemented. A runtime child is launched by Xiron Engine; a pin held only by Xiron Engine is released if Xiron Engine crashes, while the child process may remain alive. The current process provider does not yet establish portable process-tree containment that proves every descendant stops using the installed directory when the host exits.

A Linux parent-death signal would cover only the direct child, not arbitrary grandchildren. Windows Job Object containment is also not yet implemented and tested. Therefore the current primitive is infrastructure, not a crash-safe GC guarantee. Inactive generations must remain retained until child-process containment or independently inherited consumer pins are proven on every supported platform.

## Next implementation steps

1. Prove and implement process-tree lifetime containment for Unix and Windows, including abrupt host termination and descendant processes.
2. Wire runtime consumers to acquire the correct generation pin before resolving/starting an artifact and hold it through final worker shutdown.
3. Serialize activation, pin acquisition, and collection with the ADR-005 lock order.
4. Implement dry-run-first collection and pin-aware deletion only after the first three steps pass multiprocess crash tests on Linux and Windows.

## Process lifecycle hardening follow-up

The Xiron Engine process provider previously used `exec.CommandContext` with the default cancellation behavior, which only terminates the direct child. A runtime that launched helper processes could therefore leave those descendants running after ordinary worker shutdown or a legacy execution timeout.

The provider now configures Unix runtime commands into a dedicated process group and overrides command cancellation to SIGKILL the complete group. The same helper is used by the pooled gRPC worker and the legacy JSON one-shot transport. The worker now owns and calls `exec.Cmd.Wait` rather than bypassing it with `os.Process.Wait`; this allows the CommandContext watcher to complete its cleanup path instead of leaking a goroutine.

Linux regression tests cover:
- cancellation killing a shell-launched descendant;
- the legacy JSON timeout killing its descendant;
- idempotent cleanup after the process has already exited;
- the stubborn worker shutdown fixture using the same process-group setup as production.

Windows remains direct-child termination. A Job Object implementation is not considered safe until assignment is race-free with process startup and kill-on-close behavior is exercised on Windows. Unix process groups also do not automatically terminate when the Xiron Engine parent crashes, and descendants can deliberately escape their process group. Thus this change improves normal shutdown and timeout behavior only; it does not satisfy the abrupt-host-crash containment requirement and does not authorize consumer pin wiring or generation GC.

Verification on the updated process-provider code:
- `cd nore && go test -count=1 ./internal/mechanism/process ./internal/plugin` — passed.
- `cd nore && go test -race -count=1 ./internal/mechanism/process ./internal/plugin` — passed.
- `cd nore && go vet ./internal/mechanism/process ./internal/plugin` — passed.
- `GOOS=windows GOARCH=amd64 go test -c -o /tmp/xiron-process.test.exe ./internal/mechanism/process` — passed.
- `GOOS=darwin GOARCH=arm64 go test -c -o /tmp/xiron-process-darwin.test ./internal/mechanism/process` — passed.
- Full `./scripts/script.sh` — passed; ended with `All modules built and tested successfully`, including durable restart recovery (`recovered-once`).

## Follow-up: branch publication and containment gate review

- The project execution policy now requires completed, verified work to be committed and pushed to `feature/flagship-example-and-runtime-hardening`; `main` remains out of bounds.
- Re-ran the focused generation-pin and process-provider package tests on the current branch before further changes; all passed.
- Reconfirmed the remaining T-211 blocker: process-group cancellation on Unix is useful for normal shutdown but does not establish crash-safe containment, and the Windows implementation currently terminates only the direct child. Therefore generation-pin acquisition is not wired into runtime consumers and generation collection remains disabled.
- Do not weaken this gate by treating PID/mtime leases, process groups, or post-start Job Object assignment as proof of containment. A Windows solution must eliminate the child-execution-before-job-assignment race; Unix crash recovery must account for descendants that escape a process group.
- The next implementation slice is a platform-specific containment design and adversarial acceptance tests, followed by consumer pin wiring only after the containment contract is proven.


## Abrupt-parent-exit conformance test

Added `TestAbruptParentExitDoesNotTerminateWorkerProcessGroup` to the Linux process-provider test suite. It launches a Xiron Engine-like helper that starts a worker in its own process group, forcibly kills the helper, and verifies that both the worker and a shell-launched descendant remain alive. The test then kills the worker group during cleanup.

This is deliberately a passing negative conformance test: it makes the current limitation executable and prevents ordinary process-group cancellation from being described as crash-safe containment. It does not solve the limitation and does not authorize generation-pin wiring or garbage collection. GitHub CI is the verification authority for this change; results are pending the commit's CI run.

## Follow-up: CI harness correction and lease ownership contract

GitHub Actions run 48277767811 exposed that the first abrupt-parent-exit test helper did not reliably publish its PIDs. The first attempted shell-echo correction still failed. The helper was then changed so the Go test process writes the worker PID immediately after Start, while the worker shell writes only its descendant PID to a separate file. The parent test waits for both files independently. This isolates process startup from shell-formatting behavior and gives timeout diagnostics for each handoff.

The worker-owned lease contract is now specified in ADR-005. It requires the actual process accessing a generation to own the shared pin before artifact access. Any descendant that may outlive its parent must either own a duplicate pin or be covered by verified process containment. Unix descriptor inheritance must be explicit; Windows must establish Job Object containment before the child can execute. Platform eligibility is independent: no platform receives GC permission from another platform's passing tests.

Verification policy for this branch: GitHub Actions is the source of truth. The earlier sandbox command results above are historical evidence only and are not used as current CI sign-off. The corrected test and ADR additions require a fresh, completed CI run before they can be considered verified.

## Follow-up: simplify abrupt-parent test process topology

GitHub Actions run 48280122541 showed that the nested Go test-binary helper did not publish either PID file. The test was therefore failing before it reached the process-lifetime assertion. Replaced that helper topology with a shell parent that starts a worker under a separate `setsid` session. The parent publishes the worker PID, and the worker publishes its own descendant PID. The test then kills only the parent shell and checks whether both worker processes remain alive, cleaning up the worker process group afterward.

This is a test-harness correction only. It does not change production process containment, generation pin ownership, or the GC gate. The revised test requires a fresh completed GitHub Actions run before it is considered verified.


The first CI run after simplifying the process topology reached the Go vet step and reported an undefined `fileExists` symbol in the timeout diagnostic. The helper had been removed with the previous nested-helper implementation but the diagnostic still used it. Restored the small `os.Stat` helper. This is a compile-time test-harness correction; the new topology has not yet completed its test execution in CI.


The next CI run reached the test and caught an `os/exec` contract violation: `configureProcessCommand` installs `Cmd.Cancel`, and `os/exec` requires commands with a custom Cancel function to be created by `exec.CommandContext`. Updated the shell parent helper to use `exec.CommandContext(context.Background(), ...)`. This is a test harness fix; production process behavior is unchanged. The corrected test awaits a new full CI result.


## Store-level generation acquisition and removal protection

The store now exposes `FileassemblyStore.Acquire`, which resolves the active digest and acquires its shared generation pin while still holding the per-version activation lock. This closes the resolve-to-pin race with replacement for consumers that retain the returned `GenerationLease` until their final artifact access.

`FileassemblyStore.Remove` now resolves the installed layout and obtains exclusive pins for every retained digest before deleting the version directory. It fails closed on malformed generation entries and leaves the version untouched when any shared lease prevents exclusive acquisition. The persistent `.pins` namespace remains outside the removable version directory.

A transaction test acquires generation A, activates generation B, proves the old generation remains present, verifies Remove times out without deleting either generation while A is leased, then closes the lease and verifies removal succeeds.

This is a store primitive, not yet end-to-end consumer integration. The process provider still does not own/transmit generation leases, and the Windows process-tree containment requirement remains open. Generation collection and any automatic pruning remain disabled. The current CI run is the verification authority for this change.


## Exact frozen-generation lease integration

Xiron Engine's plugin adapter now acquires the exact digest from the frozen deployment record through `FileassemblyStore.AcquireGeneration`. It no longer resolves an artifact directory by path alone. The store validates the generation directory and install-record identity while holding the per-version lock, then acquires the shared pin before releasing that lock. This supports deployments still referencing a retained, non-active digest after replacement.

The adapter retains the lease for its full provider-instance lifetime and releases it only after closing the provider instance. Start/entrypoint failures release the lease immediately. This applies to both process and WASM provider adapters because the lease is owned at the adapter boundary, above either provider.

Tests now exercise exact-digest acquisition after replacement and verify an adapter-held lease blocks an exclusive pin until adapter close. This establishes normal in-process lifecycle ownership only. It does not transfer pins into worker processes or descendants, so abrupt daemon termination can still release the host-owned pin while a surviving child may access the artifact. Automatic collection remains disabled pending process containment and descendant ownership.


### Shared-module boundary correction

The initial adapter integration imported the application store package from Xiron Engine CI's standalone-module build correctly rejected that dependency. The lease primitive is now exposed from `shared/runtimepin`, which both independent modules can import. It acquires the same per-version `.locks` file used by the application store, validates the exact install-record identity, and acquires the same persistent shared `.pins` lock before releasing the version lock. The application store retains its richer `Installed` lease API; Xiron Engine retains only the validated generation root and shared pin. This preserves the module boundary and avoids duplicate lock namespaces.


The shared lease resolver also rejects Windows reparse points in the store root, generation path, and install-record path. This mirrors the application store's Windows path-hardening behavior instead of relying only on `os.ModeSymlink`, which does not reliably identify junctions.


### In-flight invocation lifetime

The adapter now gates new executions once Close begins, closes its provider instance to interrupt cancellable work, waits for all already-entered Execute calls to return, and only then releases the generation lease. This is necessary for the legacy one-shot process provider, whose instance Close is intentionally a no-op while an individual subprocess may still be running. An integration test holds an invocation open while closing the adapter and proves an exclusive pin cannot be acquired until that invocation exits and Close releases the lease.


If provider-instance Close returns an error, the adapter now deliberately retains its generation lease after waiting for in-flight Execute calls. A failed shutdown does not prove a worker has stopped accessing the artifact, so releasing the pin would be unsafe. The added failure-path test confirms exclusive acquisition remains blocked until the retained lease is explicitly released.


The former path-only resolver was removed so the exact leased-generation resolver is the single source of truth. Lease acquisition now has a 30-second bound, preventing adapter construction from waiting indefinitely behind a stuck or contended per-version lock.


### Failed provider shutdown: process-lifetime lease quarantine

A provider Close error means worker termination is unconfirmed. Merely leaving the lease field on the adapter is insufficient: if the adapter becomes unreachable, Go's `os.File` finalizer may eventually close the descriptor and release the OS lock. The plugin package now stores failed-close leases in a synchronized process-lifetime quarantine, retaining a strong reference until process exit. It also emits an error-level diagnostic identifying the affected Executor and shutdown error.

The failure-path integration test now forces garbage collection after making the adapter unreachable and verifies that an exclusive generation pin remains blocked. The test removes and releases its quarantined lease explicitly during cleanup. This is a fail-closed process-lifetime retention policy, not a recovery mechanism; operators must treat provider shutdown errors as a degraded shutdown requiring process-level investigation.


### Entrypoint confinement

Xiron Engine previously joined the frozen entrypoint to the leased generation root and called `os.Stat`. That followed symlinks and did not reject a relative path that escaped the generation directory. The shared runtime-pin module now exposes `ResolveEntrypoint`, which requires a relative path confined beneath the generation root, checks each parent directory for symlink/reparse points, and requires the final target to be a regular file. Xiron Engine uses this resolver before starting either provider. Tests cover valid nested entrypoints, absolute/traversal paths, and symlinked parent components.


## Explicit Unix pin-handle transfer foundation

Added a Unix-only descriptor handoff primitive to `shared/runtimepin`.
`Lock.DetachForTransfer` and `GenerationLease.DetachForTransfer` duplicate
the locked descriptor, preserve the kernel flock without issuing an unlock,
and relinquish host ownership. The caller must attach the duplicate to the
intended child launch, close the parent copy after successful start, or close
it on start failure. The primitive is not descendant containment and is not
yet connected to pooled worker startup. Windows explicitly returns
`ErrTransferUnsupported` pending a race-free Job Object launch path.


## Process-provider pool ownership and shutdown barrier

The process provider previously returned the shared workerPool pointer
directly for every Start. Because Close decremented a shared holder count,
calling Close twice on one returned instance could release another caller's
reference. The provider now returns an independent handle per Start; each
handle closes once, marks itself unavailable to new Execute/Health calls,
and releases exactly one pool holder.

A second race existed between final-holder release and owner-index cleanup.
The final release now marks the pool closed under its mutex before dropping
that mutex. A concurrent Start cannot reacquire it; it replaces the stale
entry with a new pool. The old shutdown callback checks pool identity before
deleting and therefore cannot remove the replacement.

Shutdown also joins worker launches already admitted through a capacity
reservation. Reservations increment a wait group under the pool mutex.
Shutdown closes admission under the same mutex and waits for all reserved
starts to either register as workers or complete failure cleanup. This prevents
provider shutdown from returning while an admitted launch is still resolving
its readiness/initialization path.

Regression tests cover per-instance close idempotence, a deterministic
shutdown/index-removal race, and the reserved-start shutdown barrier. These
are graceful lifecycle guarantees only; they do not establish worker-owned
generation-pin inheritance or abrupt-host-crash containment. The T-211 GC gate
remains closed.


## Pool close notification and lease admission

The per-Start handle change and start-shutdown barrier left one more admission
edge: idle-worker checkout ran before checking the pool's closed state, and a
request waiting at max capacity had no event to wake it when shutdown began.
The pool now exposes an internal close-notification channel that is closed
under the pool mutex at the same time admission closes. Capacity waiters select
on this channel and fail immediately when their pool shuts down.

Idle worker checkout reads the closed state and availability queue under the
same mutex; waiters recheck state after receiving an available worker.
Returning a worker publishes it to the availability channel while holding the
mutex, so shutdown and queue publication are ordered. New tests cover an idle
worker left in the queue at shutdown and a capacity waiter that must wake on
close. These checks protect graceful shutdown behavior; worker-owned pin
transfer and abrupt host crash containment remain unresolved, and generation
GC remains disabled.


## Terminal process-provider lifecycle

A provider-level shutdown race remained after worker-pool lifecycle hardening:
Close cleared the pool index but did not prevent a concurrent Start from
creating a new pool after that snapshot. The provider now has an explicit
terminal closed state. The gRPC Start path checks this state while holding the
provider mutex used for pool insertion/acquisition, and the legacy JSON path
checks it while constructing its stateless instance. Start calls that win the
mutex before Close are included in the shutdown snapshot; calls after the
closed transition fail.

Concurrent Close callers now join the first shutdown operation through a
shared completion channel and receive the same recorded result. A joining
caller may abandon its wait through its own context deadline without
interrupting the first shutdown. Tests cover both protocols rejecting Start
after Close, rejection during an intentionally blocked shutdown, and the
second Close waiting for the first teardown to finish. This closes the
provider-wide admission race without claiming worker crash containment or
changing the T-211 GC gate.


The concurrent-close regression also checks that a caller can abandon its
wait through an already-cancelled context while the original provider shutdown
continues to own and complete pool teardown.


## Pool-owned worker startup cancellation

The in-flight start barrier exposed a shutdown delay: startWorker detached the
child process from request cancellation, but had no pool-wide cancellation
source. Shutdown could therefore wait for the full 30-second readiness/
initialization deadline while a reserved worker remained unready.

The pool now owns a lifetime context. Each worker process is a child of that
context, and its startup context combines the originating request's deadline
with pool-lifetime cancellation. Pool shutdown cancels the lifetime before
waiting on reserved starts. Failed readiness, connect, and initialize paths
also cancel their child before reaping it.

A delayed-ready fixture starts but never writes the readiness marker. Its
regression test waits until the child is demonstrably running, then verifies
that pool shutdown cancels the launch and returns promptly, with the startup
goroutine also returning an error. This is graceful lifecycle hardening only;
it does not prove abrupt-host-crash containment or descendant lease retention.


## Caller cancellation versus pool lifetime

The pool-owned context makes it possible to distinguish two cancellation
authorities. A request deadline bounds only the startup attempt it initiated;
the pool lifetime owns the child after launch and controls all worker processes
for the shared pool. Added a separate delayed-readiness regression that cancels
the initiating request after the process has published its start marker. It
asserts startup returns with context cancellation, the reserved slot is
released, no worker remains registered, and the pool itself remains open.
This prevents one holder's request deadline from closing a shared pool that
other holders still use.


## Independent worker pin fork foundation

The first descriptor handoff implementation used dup on the existing lock
descriptor. That is unsafe for a host that must retain its own lease: duplicated
descriptors share one open file description, so an explicit LOCK_UN from the
host copy releases the flock for the child duplicate as well.

Added a separate shared-pin fork operation. It opens the same persistent lock
path independently and obtains another shared lock, then offers a
ForkForTransfer operation that detaches only that new lock handle for child
inheritance. The original GenerationLease stays held by the host. The
Unix-only subprocess regression hands the independent handle to a child via
ExtraFiles, closes the host lease, proves an exclusive collector remains
blocked until the child exits, and verifies collection can proceed afterward.

This foundation is not yet connected to process startup. Worker identity
validation, retention of the inherited descriptor by untrusted runtime code,
and descendant propagation/containment remain unresolved. Windows transfer is
still unsupported, so generation collection remains disabled on every
platform pending its adversarial acceptance tests.


The independent fork primitive now has two more lifecycle regressions. A
cross-platform test closes the host shared lock and proves the independent fork
continues to block exclusive collection until the fork itself closes. A Unix
test exercises a failed child start, closes the detached fork descriptor,
then releases the host lease and proves exclusive acquisition succeeds. These
tests distinguish independent pin ownership from duplicating the source OFD
and verify both successful inheritance and failed-start cleanup.


## GenerationLease-level independent fork

Added GenerationLease.ForkShared(ctx), which returns a second lease for the
same RootDir backed by an independently acquired shared pin. The existing
ForkForTransfer helper now builds on this higher-level method and detaches only
the new lease, preserving the original host lease. A detach failure explicitly
closes the temporary fork. Cross-platform regressions verify that the fork
continues blocking exclusive collection after the original lease closes, and
that a closed source lease cannot be forked.

This makes pool-owned lease acquisition possible without exposing the
GenerationLease's private Lock. It remains a foundation only; provider/worker
wiring and descendant ownership are not yet implemented, and generation GC
remains disabled.

## Shared worker-pool lease ownership

The provider contract now exposes an optional generation-pin factory. The
plugin implements it by forking an independent shared lease for the exact
frozen digest. The process provider acquires that pin once when creating a
gRPC worker pool, not once per provider instance, and the pool retains it until
the final holder shuts down all workers. A teardown or pin-close error moves
the pin into a strong process-lifetime quarantine rather than allowing file
finalization to release it.

A provider regression test covers two instances sharing one pool: only one
pin is acquired, the first holder's close leaves it held, and the final
holder's close releases it exactly once. This is graceful pool-lifecycle
ownership only; it is not worker descriptor transfer or abrupt-host-crash
containment, so generation GC remains disabled.


## Unix worker-process pin inheritance

The process provider now forks one independent shared pin from its pool-owned
lease for each gRPC worker start. On Unix, the descriptor is attached with
exec.Cmd.ExtraFiles before the executable begins running and is described to
the worker using generation identity environment variables. Parent-side
descriptor copies are closed immediately after successful Start; failed starts
close the descriptor locally. The worker-pool lease remains independent.

The gRPC fixture validates the descriptor and identity at process initialization
and retains the descriptor for its lifetime. The integration test deliberately
closes the host and pool references while the worker remains active, observes
that an exclusive pin is still blocked, then closes the worker and observes
exclusive acquisition succeed.

The guarantee is limited to the direct worker. No descendant descriptor
propagation or escape prevention is claimed. Windows transfer remains disabled
pending atomic suspended launch and Job Object containment. Generation GC
remains disabled.

The direct-worker transfer test now also covers failed process startup. It
removes the entrypoint after provider Start but before the lazy worker launch,
forces cmd.Start to fail, releases host and pool leases, and verifies the
detached descriptor was closed because exclusive acquisition succeeds. The
worker environment exports the frozen artifact digest using the shared
capabilityruntime.EnvDigest constant, and the fixture validates type, version,
and digest consistently.

## Go SDK inherited-pin validation

The Go executor SDK's gRPC Serve path now recognizes the inherited worker pin.
It validates that the descriptor is a regular file and that its pinned
type/version/digest metadata exactly matches the runtime identity injected by
the process provider. It retains the descriptor in a strong package-level
reference for the worker's lifetime. Startup fails closed for invalid
descriptors, identity mismatches, or identity metadata without a descriptor.
The environment names live in the shared executor contract and are
used by Xiron Engine when creating the worker process.

Tests cover successful descriptor retention, mismatches in each identity
component, invalid descriptor values, and partial identity metadata. This
makes pin ownership automatic for Go SDK gRPC runtimes. It does not propagate
the descriptor to handler-created subprocesses or protect descendants after
the worker exits. Generation GC remains disabled.

The SDK retention tests now include a kernel-level lock test: a real
runtimepin shared lock is detached and handed to the SDK, the original host
and transfer-file handles are closed, and exclusive acquisition remains
blocked while the SDK retains its descriptor. After the SDK releases its
reference, exclusive acquisition succeeds. This proves the SDK ownership
path preserves the actual OS lock, not merely a regular open file.

## Implementation note: Linux delegated cgroup v2 containment

The Linux process provider now detects whether its current cgroup is writable and exposes the cgroup v2 `cgroup.kill` interface. When available, it launches the worker under exec tracing so the child stops at the exec boundary. Before the worker's first userspace instruction, the provider assigns it to a dedicated child cgroup and detaches the trace. Descendants inherit cgroup membership even if they call `setsid` or change process groups, provided the runtime cannot write to a writable ancestor/peer `cgroup.procs` and migrate itself out. A delegated cgroup hierarchy is not, by itself, a security boundary against same-UID code that has permission to manipulate that hierarchy; deployments must keep the worker's cgroup-control files inaccessible to the worker or use a separate restricted identity.

Worker shutdown uses the cgroup's authoritative population state and `cgroup.kill` to terminate and join every remaining process in that worker cgroup. If assignment or resumption fails, the provider keeps the traced child from running uncontained, attempts cleanup, and reports cleanup errors so the generation pin remains quarantined. If delegated cgroup v2 is unavailable, or exec tracing is denied by the host security policy before the child starts, the provider retains the existing Unix process-group behavior and emits a warning when it falls back. If cgroup availability changes after a traced child has started, startup fails closed rather than resuming it outside containment.

The Linux tests cover cgroup population parsing, empty-cgroup release, cancellation after issuing the kill request, malformed population state, and an end-to-end escaped-session descendant test that runs when the CI host exposes a writable delegated cgroup v2 hierarchy.

This implementation improves Linux graceful-shutdown containment only. It does not make cgroup membership survive a host crash by itself, does not establish the equivalent guarantee on macOS/BSD or Windows, and does not authorize automatic generation collection. The crash-safe GC gate remains closed pending host-crash recovery and per-platform acceptance evidence.
