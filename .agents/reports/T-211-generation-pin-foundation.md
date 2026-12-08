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

No consumer acquisition is wired into `nore/internal/plugin`, no store deletion path is made pin-aware, and no generation collector is implemented. A runtime child is launched by N.O.R.E.; a pin held only by N.O.R.E. is released if N.O.R.E. crashes, while the child process may remain alive. The current process provider does not yet establish portable process-tree containment that proves every descendant stops using the installed directory when the host exits.

A Linux parent-death signal would cover only the direct child, not arbitrary grandchildren. Windows Job Object containment is also not yet implemented and tested. Therefore the current primitive is infrastructure, not a crash-safe GC guarantee. Inactive generations must remain retained until child-process containment or independently inherited consumer pins are proven on every supported platform.

## Next implementation steps

1. Prove and implement process-tree lifetime containment for Unix and Windows, including abrupt host termination and descendant processes.
2. Wire runtime consumers to acquire the correct generation pin before resolving/starting an artifact and hold it through final worker shutdown.
3. Serialize activation, pin acquisition, and collection with the ADR-005 lock order.
4. Implement dry-run-first collection and pin-aware deletion only after the first three steps pass multiprocess crash tests on Linux and Windows.
