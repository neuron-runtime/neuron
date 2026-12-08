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

## Process lifecycle hardening follow-up

The N.O.R.E. process provider previously used `exec.CommandContext` with the default cancellation behavior, which only terminates the direct child. A runtime that launched helper processes could therefore leave those descendants running after ordinary worker shutdown or a legacy execution timeout.

The provider now configures Unix runtime commands into a dedicated process group and overrides command cancellation to SIGKILL the complete group. The same helper is used by the pooled gRPC worker and the legacy JSON one-shot transport. The worker now owns and calls `exec.Cmd.Wait` rather than bypassing it with `os.Process.Wait`; this allows the CommandContext watcher to complete its cleanup path instead of leaking a goroutine.

Linux regression tests cover:
- cancellation killing a shell-launched descendant;
- the legacy JSON timeout killing its descendant;
- idempotent cleanup after the process has already exited;
- the stubborn worker shutdown fixture using the same process-group setup as production.

Windows remains direct-child termination. A Job Object implementation is not considered safe until assignment is race-free with process startup and kill-on-close behavior is exercised on Windows. Unix process groups also do not automatically terminate when the N.O.R.E. parent crashes, and descendants can deliberately escape their process group. Thus this change improves normal shutdown and timeout behavior only; it does not satisfy the abrupt-host-crash containment requirement and does not authorize consumer pin wiring or generation GC.

Verification on the updated process-provider code:
- `cd nore && go test -count=1 ./internal/mechanism/process ./internal/plugin` — passed.
- `cd nore && go test -race -count=1 ./internal/mechanism/process ./internal/plugin` — passed.
- `cd nore && go vet ./internal/mechanism/process ./internal/plugin` — passed.
- `GOOS=windows GOARCH=amd64 go test -c -o /tmp/neuron-process.test.exe ./internal/mechanism/process` — passed.
- `GOOS=darwin GOARCH=arm64 go test -c -o /tmp/neuron-process-darwin.test ./internal/mechanism/process` — passed.
- Full `./scripts/script.sh` — passed; ended with `All modules built and tested successfully`, including durable restart recovery (`recovered-once`).
