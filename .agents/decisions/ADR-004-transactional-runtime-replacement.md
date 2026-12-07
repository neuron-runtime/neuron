# ADR-004: Transactional replacement of installed capability runtimes

- Status: Accepted for implementation
- Date: 2026-12-07
- Decision owners: architecture, runtime, security

## Context

The installed store is content-addressed:

```text
<store>/<type>/<version>/<portable-digest>/
  runtime.json
  install.json
  <runtime payload>
```

The installer correctly stages, validates, digests, and commits a candidate before exposing that candidate directory. However, local `BuildLocal` currently calls `Store.Remove(type, version)` before it asks the installer to validate the replacement. A failure after removal destroys the last-known-good install.

Simply leaving both digest directories in place is not sufficient: `Store.Get` currently scans the version directory and returns the first valid record, so two digests make the active result dependent on directory enumeration order. A replacement must define one authoritative active digest.

## Decision

Introduce a small version-level active-install record and make activation the final atomic step.

```text
<store>/<type>/<version>/
  active.json                 # atomically replaced pointer to one digest
  <hex-digest-A>/             # immutable committed install
  <hex-digest-B>/             # immutable candidate/new install
```

The record contains a schema version and the exact `sha256:<hex>` digest string. It contains no executable paths or caller-controlled path fragments. The full digest is validated before use; the on-disk directory segment is the 64-character hex payload without the `sha256:` prefix. This avoids the colon being interpreted as an alternate data stream separator on Windows. Readers continue to recognize legacy Unix directories that included the prefix.

### Install transaction

1. Materialize the package into a fresh staging directory.
2. Validate the manifest, package identity, runtime/entrypoint consistency, and payload.
3. Compute the staged tree digest and write the complete install record.
4. Rename the stage into the immutable digest directory. This does not change the active install.
5. Write a temporary active record in the same version directory, flush and close it, then atomically rename it over `active.json`.
6. Only after activation succeeds may old digest directories be considered for garbage collection. Initial implementation should retain old digests until the activation/read semantics and process-lifetime guarantees are proven; do not eagerly delete a digest that an already-started runtime may still be using.

If any operation before step 5 fails, the old active record and old install remain authoritative. If activation fails, the old active record remains authoritative and the newly committed digest is an inactive orphan that can be safely collected later.

### Read semantics

- `Get(type, version)` acquires the same per-version OS lock used by activation, reads and validates `active.json` once, then loads exactly the referenced digest's install record before releasing the lock. Reads are currently serialized with writes (rather than using shared locks) to avoid Windows replacement failures while a reader has the pointer file open.
- A present but malformed active record or a pointer to a missing/invalid digest is an integrity error. Do not silently select another digest.
- For stores created before this ADR, absence of `active.json` triggers the existing legacy scan/migration path. Once one valid legacy install is identified, write an active record atomically. If multiple legacy digest directories exist without an active record, choose deterministically only if their records prove identical identity; otherwise return an explicit ambiguity error and require repair. Never rely on filesystem enumeration order.
- `List` reports the active install once per (type, version), not every retained historical digest. Existing API semantics describe installed versions, not every content-addressed generation.

### API and concurrency

- Preserve the existing default install conflict behaviour: an ordinary install of a different digest for an already-active version remains a conflict.
- Add an explicit replacement path (for example, `Installer.Replace` or an explicit install option) used by local build/force flows. It may activate a new digest only after candidate validation and commit.
- Put the conflict check, candidate commit, and active-record switch behind a per-(type, version) store lock. Lock acquisition must be context-aware, bounded, and released on every error path. In-process mutexes alone are insufficient because CLI processes can overlap.
- Readers must either observe the old active record or the new active record, never an absent/partially-written record. Read the active record once per lookup and retain the selected immutable path for the lifetime of that operation. The initial implementation uses the exclusive version lock for reads as well as writes; shared-reader locking may be introduced later if contention is measured.
- Do not remove old digest directories as part of activation. Garbage collection is a separate operation and must account for running processes.

## Platform and crash-consistency requirements

The active-record publication step must be implemented and tested on every supported OS; do not assume that Go's `os.Rename(temp, active.json)` replaces an existing destination atomically on Windows.

- POSIX: create the temporary record in the same version directory, write all bytes, call `Sync`, close, rename over `active.json`, then sync the containing directory where supported.
- Windows: use a same-volume `MoveFileExW` operation with `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` for both first publication and replacement. Keep the platform-specific code isolated behind one store-private function and test both first install and replacement. Run the store and N.O.R.E. lookup package tests on a Windows runner, not just cross-compile them.
- Never implement replacement as `Remove(active.json)` followed by `Rename`; that creates a visibility gap and can lose the last-known-good pointer on a crash.
- Temporary pointer files must use a fixed, non-executable format, restrictive permissions where supported, and a unique name created with exclusive creation. Ignore and safely clean stale temporary files; never interpret them as active state.
- A crash before pointer publication leaves the old pointer authoritative. A crash after successful pointer publication leaves the new immutable digest authoritative. A committed but unreferenced digest is an orphan, not an active install.
- Directory creation and pointer publication must reject symlink/reparse-point substitution in the version path. Store root and path-component validation remain mandatory.

Cross-process serialization is a correctness requirement, not just an optimization. The lock must be acquired before reading the current active digest and held through candidate commit and pointer publication. Use an OS-backed lock primitive or an exclusive lock-directory protocol with owner metadata and conservative stale-lock recovery. A process must not break a lock solely because its timestamp is old; verify the owner is no longer alive where the platform permits, otherwise fail with an actionable busy/repair error. Lock waits must honor context cancellation and have a bounded timeout. In-process mutexes may reduce contention but do not replace the OS-level lock.

## Compatibility and migration

- Keep digest directories immutable. New directory names use the portable hex-only encoding; existing Unix directories with the `sha256:` prefix remain readable during migration.
- The new `active.json` is additive; existing installed records remain readable.
- Migration must be idempotent and fail closed on ambiguous state.
- Existing `Remove(type, version)` continues to remove the active record and all digest directories. Its semantics remain destructive and explicit.

## Required tests

- First install creates the digest directory and active record; `Get` resolves that exact digest.
- Same-digest reinstall is idempotent.
- Ordinary different-digest install remains `ErrIntegrityConflict`.
- Explicit replacement activates the new digest only after validation and commit.
- Inject failures in materialization, manifest validation, digesting, digest-directory rename, active-record write, and active-record rename; the previous install remains retrievable and its bytes remain unchanged.
- A failed activation may leave an inactive candidate directory but must not change `Get`.
- Corrupt active record and dangling active digest fail closed.
- Legacy one-digest stores migrate automatically; ambiguous legacy multi-digest stores fail deterministically.
- Concurrent replacement attempts are serialized or one is rejected; readers never see a missing/partial active record.
- `List` returns one active entry per semantic version despite retained historical digests.
- Run the relevant package tests under `-race`, then the complete `./scripts/script.sh` gate and CI.

## Consequences

- Replacement becomes rollback-safe at the store activation boundary.
- Content-addressed installs remain immutable and can be retained for readers already using an old generation.
- The store gains an explicit active-generation concept and migration responsibility.
- Garbage collection is intentionally decoupled from replacement; disk reclamation is a separate follow-up, not a reason to risk availability.
