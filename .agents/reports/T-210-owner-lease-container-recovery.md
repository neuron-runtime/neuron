# T-210 — Container-safe owner-process recovery

## Finding

The durable suspend/restart acceptance test could restore the persisted execution but the restarted project runtime remained read-only. The manager logged an owner-lease conflict even though the previous runtime process had been killed.

The stored owner lease contained a Linux boot ID, PID namespace, PID, and process start time, but the container did not expose a usable `/etc/machine-id`. `ownerProcessExited` treated an empty machine ID as insufficient identity and returned `false` before checking the other process identity fields. That forced the restarted runtime to wait for the 15-second lease TTL, while the acceptance test expected immediate local-process failover.

## Change

- Make Linux boot ID and PID namespace the required host identity for local process-liveness verification.
- Keep machine ID as an additional consistency check when it was recorded; if it was recorded but cannot be verified, fail closed and retain TTL-based failover.
- Continue comparing process start ticks so a reused PID is not mistaken for the previous process.
- Continue treating unreadable process metadata as unverifiable rather than assuming the owner exited.
- Extract the identity comparison into a testable helper.

## Tests

Added `nore/internal/storage/owner_process_test.go` cases for:
- dead owner detection when machine ID is absent;
- mismatched machine ID, boot ID, or PID namespace;
- PID reuse with a different start time;
- permission-denied process inspection retaining the lease.

The previously failing `TestR5_22_SuspendRestartDeliverSignalResumesWithPayload` now passes in isolation and as part of the full acceptance package.

## Verification

- Go workspace `go vet`: passed.
- Go workspace `go test -race`: passed, including the acceptance package.
- `./scripts/script.sh`: passed after installing the workspace dependencies with `pnpm install --frozen-lockfile`; the script completed with “All modules built and tested successfully.” The durable restart harness recovered the detached execution to terminal success with output `recovered-once`.
- GitHub CI run [47918401338](https://github.com/neuron-runtime/neuron/actions/runs/47918401338): all five jobs passed, including Windows capability-runtime store, Go workspace, TypeScript SDK, module integrity, and release build matrix.
- Executor .NET run [47918401082](https://github.com/neuron-runtime/neuron/actions/runs/47918401082): passed.

## Safety boundary

This change does not weaken remote or cross-host lease protection. If boot ID or PID namespace cannot be matched, or if a previously recorded machine ID conflicts or cannot be checked, the code does not infer process death. It falls back to lease expiry.

## Follow-up

Capability-runtime digest generations remain retained. A safe generation garbage collector is not implemented: the current store lock protects pointer resolution and activation, not the lifetime of a runtime process that continues using a resolved directory after `Get` returns. Reclamation needs an explicit cross-process generation pin/lease lifecycle and crash-safe cleanup before any old digest can be deleted.
