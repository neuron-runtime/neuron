# T-208 — Independent review of the flagship/runtime hardening change set

Date: 2026-12-07
Branch: `feature/flagship-example-and-runtime-hardening`
Reviewed head: `bd067d7231cd2428820f470b5f09b57862f3eeb1`

## Review scope and method

Reviewed the branch inventory against `main` (207 commits ahead, 1 behind at review time), the task ledger and ADRs, the artifact extraction implementation, local runtime build/cache flow, installer/store replacement semantics, the flagship release Assembly and Go domain logic, and current Actions run state. This is a source review through the repository API; no local checkout or test execution was available in this review pass.

## Finding

### T-208-01 — Local runtime replacement deletes the currently installed version before validating the replacement

- **Severity:** High (availability / failed-update rollback)
- **Evidence:** `application/internal/runtimectl/build.go:190-212`.
- **Behaviour:** When `--force`, a build, or a cache miss requires replacement, `ensureLocalCapabilityRuntime` calls `c.Store.Remove(ctx, spec.Type, spec.Version)` at line 197. Only afterwards does it resolve the package at lines 206-209 and invoke the installer at lines 210-212. The installer performs materialization, manifest validation, entrypoint/runtime consistency checks, digest calculation, and commit only after those operations (`application/capabilityruntime/installer.go:49-180`).
- **Failure mode:** A malformed newly built manifest, invalid archive, checksum mismatch, missing entrypoint, cancellation, disk-full condition, or commit failure occurs after the previous installed version has already been removed. The operation returns an error, but the last-known-good runtime is no longer available. This defeats the staging/atomic-install guarantee at the higher-level replacement boundary.
- **Recommendation:** Make replacement transactional. Keep the old committed version available while the candidate is materialized and validated in staging; atomically switch the active version only after candidate commit, then garbage-collect the old digest. If the store abstraction cannot provide an atomic version pointer/swap, introduce an explicit replacement transaction or rollback-safe store operation rather than calling the destructive all-digests `Remove` before install. Add tests that inject failures at package resolution, materialization/validation, and commit and assert the old runtime remains retrievable.
- **Disposition:** Not changed in T-208. Added as follow-up task T-209 because a correct fix crosses the installer/store contract and should not be patched with a best-effort restore that can itself fail.

## Other review observations

- Artifact extraction now uses a two-pass metadata preflight and streams file bodies into an `os.Root`-confined destination. The large-payload test is present; path traversal, unsupported entry types, symlinked parents/files, and symlinked destination cases are covered in the artifact tests.
- The local build cache is project-scoped, schema-versioned, hashes manifest/tree/toolchain/platform and allowlisted environment inputs, and treats malformed records as cache misses. Its environment allowlist deliberately excludes common credential-bearing variables.
- The flagship publish Assembly explicitly reports `deployment_dispatched` rather than claiming detached child completion. The runtime domain package documents that its aggregate manifest digest hashes caller-provided identities/digests, not artifact bytes; that limitation is important and is not misrepresented as byte-level verification.
- The ledger's T-204 risk about illustrative fixture digests remains accurate: shape validation is not proof that a referenced artifact matches the declared digest. The example should remain explicit that those values are fixture declarations, not verified binaries.
- The branch is one commit behind `main`; do not merge or rebase implicitly as part of this review. Reconcile the base before opening/merging a PR.

## CI state observed

- Tip commit `bd067d7`: Executor .NET workflow completed successfully.
- Tip commit `bd067d7`: main CI workflow was still in progress at observation time; therefore the tip is **not** yet fully CI-verified.
- Previous full CI run on `8bc42c3` completed successfully. Several superseded intermediate runs were cancelled; one earlier run failed before subsequent fixes and must not be reported as the current result.

## Review conclusion

T-208 review is complete with one high-severity availability finding recorded and tracked as T-209. Do not mark the overall branch release-ready until T-209 is resolved and the current tip's full CI workflow completes successfully.
