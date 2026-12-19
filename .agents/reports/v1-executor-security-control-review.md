# Neuron V1 Executor security control review

- Branch: security-map
- Inspected baseline: ba741ad808e5a7f1de5e693180393efff0cab355
- Tracking gate: https://github.com/neuron-runtime/neuron/issues/20
- Related contract work: ADR-006; v1-contract-closure-plan.md; v1-compatibility-migration-matrix.md
- Status: source-backed coordinator review for Security, Architect and Reviewer; not a threat-model approval or security certification.
- Product version: Neuron V1. The review addresses the in-V1 Executor transition.
- Scope: repository source inspection and test/evidence review. No exploit testing, external penetration test, production code change or deployment inspection was performed.

## 1. Executive assessment

The repository already has several substantial controls: strict archive path confinement, rejection of archive links and special files, artifact checksum verification, staged/atomic installation, immutable generation identities, cross-process generation pins, worker-environment allowlisting on the pooled gRPC path, process lifecycle cleanup and WASI execution through wazero.

Those controls must not be described as a complete security sandbox. The current code leaves several material security properties either absent or unproven:

1. The legacy one-shot process path inherits the complete daemon environment, unlike the pooled gRPC worker path. That can disclose ambient credentials or operational configuration to legacy artifacts.
2. Artifact download and archive extraction have timeouts/path checks but no visible byte, entry-count, decompression-ratio or aggregate extraction limits. Legacy JSON and WASM output capture also use unbounded buffers; stdin JSON reads the complete stream.
3. The native process backend runs an external executable as a child process. Process groups and Windows Job Objects primarily provide lifecycle/descendant cleanup; the inspected paths do not apply a restricted OS identity or filesystem/network permission profile. A child process therefore must not be represented as security-isolated merely because it has a separate PID.
4. Unix process-group cleanup does not provide parent-crash containment. A checked-in test deliberately proves that a worker in a separate session and its descendant survive abrupt parent termination. The generation-pin package also explicitly states that transferring a pin does not establish descendant containment.
5. The existing installed-tree digest includes relative paths and bytes but omits executable mode. Directory verification also lacks an explicit recursive policy rejecting every symlink/non-regular entry before digesting.
6. SHA-256 checks establish byte integrity against a supplied checksum, not publisher authenticity. The GitHub checksum asset is obtained from the same release source; no signed provenance/attestation verification is evidenced in the inspected path.
7. The WASI provider has a smaller host surface in the inspected configuration and terminates execution on context cancellation, but no explicit per-module memory/output ceiling is configured in the inspected constructor and output is accumulated in unbounded byte buffers.

These are contract-closure findings, not proof that a particular deployed instance is exploitable. They are concrete gaps or unverified guarantees that must be resolved before Neuron V1 claims a defined security boundary for arbitrary external Executors.

**Recommendation:** keep issue #20 open. Security should approve a threat/control model with explicit trust classes, permissions, isolation guarantees, quotas, artifact authenticity and lifetime/GC rules. Until then, document the process backend as execution isolation/lifecycle management only, not a privilege boundary; keep GC disabled wherever descendant lifetime cannot be proven; and do not broaden the V1 contract to imply that checksum verification or a child process makes code trusted.

## 2. Assets, actors and trust boundaries

| Asset / boundary | Security property to preserve | Adversary or failure considered |
|---|---|---|
| Daemon memory, credentials and host files | External Executor must not receive ambient secrets or access host resources beyond an explicit grant. | Malicious or compromised native Executor; untrusted package publisher. |
| Registry metadata and release assets | Identity, version, platform, manifest and artifact bytes must be bound to a verified immutable package. | Compromised account/repository, mutable release asset, compromised registry, network or mirror. |
| Download and archive staging | Untrusted input must not escape the stage, overwrite arbitrary paths or exhaust host resources. | Malformed archive, path traversal, link/special-file entry, oversized download, decompression bomb. |
| Installed store and generation pins | Only verified immutable bytes are activated; active consumers keep the exact generation alive. | Concurrent install/replace/remove, store tampering, crash, worker/descendant outliving owner. |
| Executor Runtime and child process | A declared permission must be enforced by the runtime, not inferred from manifest metadata. | Arbitrary code running as the daemon's OS identity, child process escape, credential/file/network access. |
| Local IPC | Only the intended worker should be able to impersonate the process serving the runtime protocol. | Local process accessing/replacing the Unix socket or readiness path. |
| WASI sandbox | Guest access is limited to explicitly granted host capabilities and resources are bounded. | Malicious WASM module exhausting memory/output/CPU or exploiting host integrations. |
| Build and authoring environment | Build commands and dependencies must not gain accidental CI/host secrets or modify unrelated state. | Untrusted repository, dependency script, build hook or compromised compiler/toolchain. |

The repository's own AGENTS.md states that Executors are arbitrary code, capabilities do not prove permission, actual permissions must be enforced by the runtime, arbitrary external code must not run inside N.O.R.E., and security review must consider authenticity, path traversal, environment/secret leakage, privilege escalation, network/filesystem access, isolation and resource exhaustion. This review treats those as requirements, not as evidence that every control is implemented.

## 3. Existing controls and their actual scope

| Boundary | Verified current control | What it establishes | What it does not establish |
|---|---|---|---|
| Archive extraction | application/internal/artifact/archive.go:36-150,171-280 | Two-pass header validation; only regular files/directories; rejects absolute/traversal/backslash paths, symlinks, hardlinks, devices and writes through pre-existing symlinks; uses os.Root confinement and exclusive file creation. | No visible aggregate expanded-byte, per-file, entry-count, compression-ratio or extraction-time budget. Path safety is not resource-exhaustion protection. |
| Package verifier | application/capabilityruntime/verify.go:36-47,48-137 | Rejects a symlink verification root; validates release manifest; checks each declared platform artifact is a regular file with a required SHA-256; requires entrypoint to be one of the declared artifacts; checks canonical archive name. | Optional top-level ExpectedDigest is not a publisher-authenticity check. Directory-mode verification does not visibly walk and reject every symlink/special entry before DigestTree. |
| Download and install | application/capabilityruntime/download.go:23-78; application/capabilityruntime/installer.go:48-210,241-301 | HTTP client has a five-minute timeout; remote artifact bytes are checksummed when an expected SHA is available; GitHub package installation requires a checksum from an artifact field or SHA256SUMS; archive materialization uses the hardened extractor; install stages and validates before content-addressed atomic commit; same-version/different-digest replacement is rejected unless explicit Replace. | io.Copy has no visible maximum byte count. A checksum supplied by the same distribution channel proves downloaded bytes match that checksum, not who published them. A timeout does not bound bytes or decompressed size. |
| Installed identity | application/internal/artifact/digest.go:44-98; application/capabilityruntime/installer.go:127-197 | Staged tree identity is computed from sorted relative paths and file content; install record is written before atomic rename; the active generation is immutable after commit. | The legacy tree digest does not hash executable mode, file type metadata or empty directories. Do not adopt it unchanged as the canonical V1 Executor tree digest. |
| Store and pinning | application/capabilityruntime/store/filesystem.go:58-78,102-193,535-612; application/capabilityruntime/store/generation.go:39-70,73-136; shared/runtimepin/pin.go:1-8,110-165 | Store paths reject symlink/reparse components; stage record identity is checked before commit; active/exact generations are pinned; lock files are persistent; pin APIs coordinate consumers and collectors. | Pin safety depends on a trusted, protected store/lock parent. A pin held by a worker is not proof that all descendants have stopped using the artifact. |
| Pooled native process environment | nore/internal/mechanism/process/worker.go:734-765 | Long-lived gRPC workers get a limited environment allowlist (PATH, HOME, locale/timezone, temp and certificate paths) rather than wholesale daemon environment inheritance. | An environment allowlist is not filesystem/network/privilege isolation; HOME and host user permissions can still expose resources. This allowlist is not applied to the legacy one-shot path. |
| Legacy one-shot process | nore/internal/mechanism/process/legacy.go:48-93 | Execution is bounded by a context timeout and cancellation invokes platform process cleanup. | cmd.Env = append(os.Environ(), ...) passes the entire daemon environment. Stdout and stderr are accumulated in unbounded bytes.Buffer values. On Windows, the legacy process-tree helper is direct-child-only. |
| Pooled process containment | nore/internal/mechanism/process/process_tree_unix.go:12-37; nore/internal/mechanism/process/worker_containment_windows.go:17-123,151-191; related tests in process_tree_linux_test.go and worker_containment_windows_test.go | Unix cancellation kills the worker's process group; Windows pooled workers are created suspended and assigned to a kill-on-close Job Object before resuming; Windows tests cover descendants and host-crash cleanup. | Process-group/Job Object membership is not a restricted security identity or resource quota. Unix worker_containment_unix.go does not add a separate OS containment object. |
| Local gRPC IPC | nore/internal/mechanism/process/worker.go:564-634,806-835; packages/executor-sdks/golang/transport.go:10-34 | Host creates a unique temporary socket directory; worker connects over a Unix-domain socket; identity/digest metadata is supplied in Initialize. | gRPC uses insecure transport credentials because the socket is local. Security relies on filesystem isolation/ownership of the socket directory; no explicit peer-credential authentication or socket-mode assertion is visible in this path. |
| WASI | nore/internal/mechanism/wasm/runtime.go:16-80,251-270,295-337 | Uses wazero/WASI preview1; execution is context-bounded and WithCloseOnContextDone(true) interrupts a running module; inspected module configuration supplies stdio, limited environment and clock/sleep host functions, with no filesystem preopens or sockets shown. | No explicit per-module memory ceiling or stdout/stderr byte ceiling is configured here; stdout/stderr use bytes.Buffer. A wall-clock deadline does not cap memory or collected output. |
| Legacy JSON SDK input | packages/executor-sdks/golang/stdio.go:12-23 | Parses a single JSON request and returns a structured response. | Uses io.ReadAll(os.Stdin) with no visible request-size cap. |
| Publisher trust | application/capabilityruntime/source/github/package.go:49-92; application/capabilityruntime/installer.go:263-286; AGENTS.md:190-243 | GitHub archive checksum is looked up from release assets and required for GitHub-sourced installation; the embedded platform binary checksum is also verified. | A checksum fetched from the same GitHub release channel is not independent publisher authentication. No signature/attestation trust-root or provenance verification is evidenced in this flow. |

## 4. Findings requiring Security decisions

The priorities below represent contract-closure importance, not CVSS scores and not confirmed exploitability.

### SEC-1 — Legacy one-shot process inherits ambient environment

**Evidence:** nore/internal/mechanism/process/legacy.go:65-71 sets the child environment by appending os.Environ(). By contrast, the pooled worker path uses the explicit allowlist in worker.go:734-765.

**Impact:** when a legacy JSON Executor is run, any credentials or sensitive operational values present in the daemon environment can be read by that child. That can include registry tokens, cloud credentials, CI secrets, or internal configuration if those are present in the parent environment. The GitHub registry explicitly supports NEURON_GITHUB_TOKEN via its client path (application/capabilityruntime/source/github/registry.go:23-30); if that variable exists in the daemon environment, the legacy child inherits it.

**Required control:** use an explicit, reviewed environment policy for every process backend, including legacy JSON. Require declared variables to be an allowlist with secret references scoped to a specific Executor and never expose unrelated daemon credentials. Make inheritance an explicit trusted-executor opt-in, not a default.

**Required tests:** inject sentinel secrets into the host environment and prove they are absent in both gRPC and JSON executors; prove explicitly granted variables are present only for the intended Executor; test duplicate/override and platform-specific environment behavior.

**Status:** source-confirmed behavior; no change made in this review.

### SEC-2 — Download, decompression and protocol I/O lack visible resource ceilings

**Evidence:**
- download.go:29-34,51-78 configures a five-minute HTTP timeout but streams the response with unbounded io.Copy.
- archive.go:75-99,171-219 preflights entries and streams extraction, but records all entry metadata and has no visible cap for total entries or expanded bytes.
- stdio.go:12-23 reads the complete request with io.ReadAll.
- legacy.go:78-92 stores child stdout/stderr in unbounded buffers.
- wasm/runtime.go:251-270,332-334 stores guest stdout/stderr in unbounded buffers.

**Impact:** oversized downloads, extreme entry counts, large decompressed payloads, oversized JSON requests, or excessive guest/process output can consume disk, memory or CPU. Existing timeouts and path confinement do not bound those resources.

**Required controls:** define versioned limits for download bytes, compressed archive bytes, total expanded bytes, per-file bytes, entry count, path length/depth, decompression ratio and extraction duration. Add maximum request/response/stdout/stderr sizes and bounded error excerpts. Give WASM a memory-page limit and a separate output limit. Ensure partial stage content is cleaned on limit failure.

**Required tests:** exact-boundary and one-byte-over tests; unknown/chunked Content-Length; high-ratio compressed archive; many tiny entries; oversized file; slow response; oversized stdin/stdout/stderr; guest memory growth and output flooding; cancellation cleanup.

**Status:** code-path absence of explicit caps confirmed in inspected functions; the safe V1 numeric limits and API shape require Security/Architect approval.

### SEC-3 — Native process isolation is not a permission sandbox

**Evidence:** the process provider starts the frozen entrypoint as an ordinary OS child (worker.go:586-602 and legacy.go:65-71). The pooled path configures environment and process lifecycle, but no restricted OS identity, filesystem allowlist, network policy, syscall filter, namespace or cgroup profile is applied by the inspected process backend. Unix uses process groups; Windows pooled workers use kill-on-close Job Objects. The repository's AGENTS.md:192-198 itself requires actual permission enforcement and warns not to run arbitrary external code inside N.O.R.E.

**Impact:** a native Executor normally has the OS permissions of the Neuron process identity. A separate PID and environment allowlist do not prevent reading files accessible to that identity, making outbound network connections, or using permitted host processes. A declared capability list therefore cannot be treated as an effective permission grant or deny-list.

**Required decision:** define trust classes (first-party/built-in, explicitly trusted local code, third-party/untrusted). For untrusted native code, either provide and enforce a supported OS isolation profile per platform, or explicitly state that the process backend is not a security boundary and do not claim that untrusted native packages are sandboxed. Specify filesystem, network, process, credential, resource and identity permissions as runtime-enforced policy. Document unsupported hosts and fail closed where a required profile cannot be established.

**Required tests:** probe denied filesystem paths, outbound network, child-process creation, privilege escalation paths, host environment, process identity, namespace/job membership, and cross-platform policy enforcement. Verify process creation fails before user code runs if the requested profile cannot be applied.

**Status:** a design gap, not proof that all deployments are exposed. Requires Security approval.

### SEC-4 — Unix process groups do not prove parent-crash or descendant lifetime containment

**Evidence:** process_tree_unix.go:12-37 kills descendants that remain in the worker process group. process_tree_linux_test.go:117-180 deliberately starts a worker in a separate session, kills the parent helper, then asserts the worker and descendant remain alive. runtimepin/pin.go:110-115 explicitly says pin transfer does not establish descendant containment. The Windows pooled path has Job Object kill-on-close handling and host-crash tests; Windows legacy one-shot remains direct-child-only (process_tree_windows.go:10-20).

**Impact:** process-group cancellation is not a complete Unix supervisor. A process that leaves the group, or a worker that survives an abrupt daemon exit, can outlive the manager's expected lifetime. Releasing a pin when only the direct worker is known to have exited may not prove that every consumer/descendant has stopped using the generation. This undermines safe generation collection and cleanup guarantees.

**Required control:** define a supported process-supervision primitive for each OS and the meaning of "all consumers have exited." On Linux, evaluate a dedicated cgroup/systemd scope or another kernel-enforced ownership boundary; select equivalent, testable semantics for other Unix systems. Do not treat a PID/process-group signal as proof of containment. Keep GC disabled wherever process/descendant lifetime cannot be proven. Apply explicit behavior to legacy one-shot executors on Windows as well as pooled workers.

**Required tests:** detached descendants, setsid/process-group escape, double-fork, abrupt daemon termination, daemon restart, worker crash, failed teardown, and generation replacement/collection races. Prove the pin remains held until the last authorized consumer exits, including after host crash/recovery.

**Status:** the boundary is partly source- and test-confirmed; the full attacker escape matrix and GC safety remain unproven.

### SEC-5 — Legacy digest omits execution-relevant file metadata

**Evidence:** application/internal/artifact/digest.go:44-98 hashes sorted relative paths and file contents. It does not hash executable mode or other file metadata. The package writer preserves executable bits in archive headers, while installation derives an installed-tree digest using this path/content-only digest.

**Impact:** two installed trees with identical paths and bytes but different executable permissions can share a digest even though operating-system execution behavior can differ. This is a mismatch between the existing integrity identifier and the stronger immutable Executor artifact identity expected by the proposed V1 contract.

**Required decision/control:** define canonical V1 tree hashing independently of the legacy implementation. Specify whether the digest covers relative paths, file bytes, regular-file type, executable/mode bits, symlinks (preferably reject), directories/empty directories, platform metadata and canonical path encoding. Make verification and installation enforce exactly that entry policy before hashing.

**Required tests:** same bytes/different executable bit must have the approved identity result; symlink/special-file/empty-directory/path-case/collision vectors; cross-language Go/TypeScript golden digests; archive and directory materialization of identical trees must produce identical contract-defined digests.

**Status:** algorithm behavior confirmed; exact future digest semantics are an Architect/Security decision. Do not reuse the current digest algorithm as the V1 cross-language contract without a deliberate compatibility decision.

### SEC-6 — SHA-256 checksum is not publisher authenticity

**Evidence:** GitHub registry reads package release assets and a SHA256SUMS asset (package.go:49-90); the installer enforces required GitHub checksums and validates platform payload checksums (installer.go:263-286; verify.go:102-127). AGENTS.md:239-243 explicitly says GitHub is a distribution source, not proof of trust.

**Impact:** if the release publisher/account or checksum asset is compromised, a malicious artifact and matching checksum can pass the integrity check. A content digest answers "are these bytes the bytes described by this checksum?" It does not answer "is this publisher authorized to release this package?"

**Required decision/control:** decide whether V1 requires publisher authenticity, and identify the trust root. If it does, define signature/attestation format, subject digest binding, identity/issuer policy, key rotation/revocation, offline verification and failure behavior. If it does not, document the explicit trust model (for example, operator-trusted registry/repository) and never label checksum verification as authentication.

**Required tests:** invalid/missing signature, wrong subject digest, untrusted identity/issuer, expired/revoked key or attestation, mutable release asset, checksum file from an untrusted channel, and reproducible verification with no network access where required.

**Status:** checksum control confirmed; publisher-authentication design remains open.

### SEC-7 — WASI resource and host-capability contract is incomplete

**Evidence:** wasm/runtime.go:70-79 configures wazero with context-close behavior but no explicit memory limit in the inspected runtime config. wasm/runtime.go:258-270 provides stdio, limited environment and clock/sleep host functions; no filesystem preopen or socket is configured in the inspected module config. wasm/runtime.go:256,332-334 collects stdout and stderr in unbounded buffers.

**Impact:** the inspected WASI host surface is narrower than a native process, but guest memory growth and output accumulation can still consume host resources. Timeouts do not specify a memory or output quota.

**Required control:** set an explicit memory limit, execution/fuel or other CPU budget where supported, bounded stdin/stdout/stderr, bounded compilation/cache growth and per-module concurrency limits. Maintain a deny-by-default host capability list and document any future preopen/network imports.

**Required tests:** memory growth to the ceiling, excessive stdout/stderr, infinite computation, high concurrency, repeated unique module loads/cache growth and attempts to access unprovided host imports/preopens.

**Status:** no explicit memory/output cap visible in the inspected path; confirm exact supported Wazero controls before choosing numeric limits.

### SEC-8 — Local IPC security depends on private filesystem state

**Evidence:** the host creates a unique temp socket directory (worker.go:564-570) and connects over Unix-domain gRPC using insecure.NewCredentials() (worker.go:806-817). The SDK's newSocketListener creates the parent path, removes any pre-existing socket-path entry and listens without an explicit socket chmod/peer-credential check (transport.go:10-34).

**Impact:** the transport has no TLS peer identity. Its trust boundary is the ownership/permissions and lifecycle of the temporary directory and socket path. If that directory becomes accessible to another local principal, the host has no cryptographic peer authentication in this path. The host-owned private temp directory is an important mitigation, but its permissions and race behavior should be explicit cross-platform contract.

**Required control:** assert that the socket directory is private to the intended OS principal; reject unexpected pre-existing file types rather than unlinking them indiscriminately; set or verify socket permissions where supported; validate readiness file ownership/type; consider peer credentials or a per-launch challenge. Document Windows transport separately because this gRPC socket path is Unix-specific.

**Required tests:** wrong owner/mode, symlink or regular-file prepopulation, socket replacement, stale-socket race, unauthorized local connection, readiness file substitution and startup cleanup.

**Status:** filesystem-based local trust boundary identified; exploitability depends on host permissions and deployment layout.

### SEC-9 — Build and local-source trust boundary needs an explicit contract

**Evidence:** legacy source manifests have authoring-time build/artifact hints that the installer strips before installation (installer.go:94-100). Installation itself materializes and verifies artifacts rather than executing a manifest build command. Current V1 Module schemas propose build commands and artifact paths, while the contract-closure report identifies build sandboxing and source provenance as unresolved.

**Impact:** executing an untrusted build script is arbitrary code execution in the build host's identity. Even if the installer does not execute it, CI or developer tooling that runs it can expose credentials, source trees or build cache state. Local directory verification also needs a complete symlink/non-regular-entry policy before treating the directory as a canonical package tree.

**Required control:** keep install/discovery/metadata verification non-executing. Define build execution as a separate, explicit trust boundary with controlled working directory, environment allowlist, credentials, network, filesystem mounts, resource limits, toolchain identity and reproducible output policy. Reject or explicitly normalize symlink and special-file entries in local package trees.

**Required tests:** malicious build hooks, environment sentinel leakage, path escape, symlink/special-file inputs, network/filesystem policy, timeout/termination and deterministic rebuild identity.

**Status:** install does not execute legacy build hints; the V1 build security contract remains to be designed.

## 5. Required security control matrix for the V1 contract

| Control domain | Minimum V1 contract outcome | Verification evidence required | Owner |
|---|---|---|---|
| Trust and publisher identity | Explicit trusted/untrusted package classes; digest vs signature semantics; signed provenance decision. | Signature/attestation vectors and documented trust-root lifecycle, or an explicit operator-trust model. | Security; Architect |
| Artifact and archive integrity | Mandatory expected checksums, canonical immutable package identity, bounded safe extraction. | Adversarial archive suite, byte/entry/ratio limits, reproducible digest vectors. | Security; Reviewer |
| Filesystem and path | No traversal, symlinks, special files, path collisions, unsafe link following or untrusted store-parent writes. | Cross-platform path/reparse tests and safe-root extraction/install tests. | Security |
| Environment and secrets | No ambient environment inheritance; explicit per-Executor grants and no cross-Executor secret reuse. | Sentinel-secret tests in pooled and legacy modes; redaction checks. | Security |
| OS identity and permissions | Runtime-enforced filesystem/network/process permissions; native trust classes documented. | Per-platform negative permission tests and failure-before-execution when isolation is unavailable. | Security; Architect |
| Process lifecycle | All owned descendants are tracked/terminated or the contract explicitly limits the guarantee; pins survive until last consumer exits. | Parent-crash, escape, restart and pin/GC race tests on every supported OS. | Security; Runtime owner |
| Resource quotas | Downloads, extraction, input, output, memory, CPU/time, concurrency and cache growth have explicit bounds. | Boundary/over-limit tests, cleanup and backpressure evidence. | Security; Architect |
| IPC | Local peer identity and socket/readiness path are protected with explicit platform behavior. | Ownership/mode/race/unauthorized peer tests. | Security |
| Build isolation | Build is explicit and isolated from ambient CI/developer credentials and unrelated files. | Malicious build fixture and sandbox policy tests. | Security |
| Observability | Logs expose enough failure context without secrets, unbounded guest data or attacker-controlled terminal/log injection. | Redaction, truncation, encoding and log-volume tests. | Security; Reviewer |
| Schema and protocol | Permission requests, trust identity, operation handshake and resource policy are unambiguous and cannot be asserted by the Executor itself. | Negative conformance fixtures and cross-language protocol tests. | Architect; Security; Reviewer |

## 6. Recommended closure order

1. Close SEC-1 first: establish one environment policy for pooled and legacy process Executors; this is a narrow, source-confirmed inconsistency and can be fixed without changing the Module/Executor public contract.
2. Define the threat model and trust classes: distinguish trusted local/first-party code from untrusted third-party native code and WASI guest code. Explicitly state what the process backend does and does not isolate.
3. Choose the native isolation guarantee: select per-platform enforcement mechanisms or state that native process execution is trusted-code-only until an isolation profile is available.
4. Approve resource limits: choose bounded download/extraction/protocol/WASM limits before finalizing package and protocol envelopes.
5. Freeze canonical artifact identity: define metadata-aware digest rules and local-tree entry policy; add cross-language golden vectors.
6. Decide publisher authenticity: explicitly accept an operator-trusted registry model or add a signature/attestation trust chain.
7. Prove descendant lifetime and pinning: resolve Unix host-crash/escape and Windows legacy behavior; do not enable GC without proof.
8. Harden local IPC and build isolation: encode testable ownership, credential, environment and sandbox rules.
9. Run the security review: record each control owner, risk disposition, residual risk, tests and Security sign-off in issue #20 before implementation authorization.

## 7. Required decision records and tests before issue #20 can close

- [ ] Threat model names assets, trust boundaries, attacker capabilities, assumptions and out-of-scope threats.
- [ ] Native process backend trust class and OS permission/isolation guarantees approved for each supported OS.
- [ ] Legacy JSON and pooled gRPC use the same explicit environment/secret grant policy.
- [ ] Publisher authenticity is either implemented with a specified trust root or explicitly deferred under an approved operator-trust model.
- [ ] Package download and archive extraction limits are specified and enforced.
- [ ] JSON request/response and child stdout/stderr limits are specified and enforced.
- [ ] WASI memory, output, CPU/time and module-cache growth are bounded.
- [ ] V1 canonical digest includes all execution-relevant file metadata and has cross-language golden vectors.
- [ ] Local directory verification rejects links and unsupported file types without following them.
- [ ] Unix and Windows process containment guarantees include parent crash, detached descendants and legacy one-shot behavior.
- [ ] Generation pins remain held for every process that can still use a generation; GC is disabled where that cannot be proved.
- [ ] Local IPC has a testable peer/ownership boundary.
- [ ] Build commands execute only in a separately approved, bounded trust environment; install/inspect paths remain non-executing.
- [ ] Reviewer verifies that all claims are backed by code/tests and Security records explicit sign-off.
- [ ] Architect accepts the V1 contract and residual-risk dispositions; issue #20 remains open until that approval is recorded.

## 8. Scope and evidence limitations

This report is based on source and test inspection at baseline ba741ad808e5a7f1de5e693180393efff0cab355. It does not claim exploit reproduction, full dependency audit, operating-system deployment validation, fuzzing, penetration testing or production environment inspection. Absence of a control in the inspected code path is a finding to investigate and specify; it is not automatically proof of exploitability in every deployment.

No runtime, installer, protocol, SDK, schema, build system, permission model or GC behavior was changed in this branch. SEC-1 is a concrete candidate for a separate narrow fix after its owner approves the intended legacy environment semantics. All other proposed controls require the Security/Architect contract decisions and tests described above.

Neuron remains V1. ADR-006 remains proposed, and issue #20 remains the approval gate.


## 9. Follow-up implementation evidence: rooted tree policy

The original review baseline above identified that directory-mode verification did not have a complete recursive policy for symbolic links and special files. The draft `tree-guard` follow-up addresses that specific gap without redefining the installed-tree digest:

- `DigestTree` now opens the root and descendants through `os.Root`, checks file identity across Lstat/open, and rejects symbolic links and non-regular entries throughout the tree. This applies to unlisted files as well as the declared manifest and platform artifacts.
- Directory-mode `Verify` computes the tree digest before reading the manifest. It therefore fails closed when an unlisted symlink or special file is present instead of following it while hashing.
- `CopyDir` now applies the same rooted source-tree policy, rejects linked/special entries, and streams file bytes rather than buffering each entire file in memory. It uses `FileInfo.Mode()` to preserve the executable bit in the normalized output mode; the previous `DirEntry.Type()` check did not expose permission bits.
- The capability-runtime `file://` downloader now uses `Lstat` for its source root, rejects symlink/special roots, streams regular files, and routes directory trees through the shared `artifact.CopyDir` policy. If a newly created local-copy destination fails tree validation, the partial destination is removed.
- Installer materialization now rejects a symlink or special-file download target before branching on file/directory payloads. Directory payloads use the shared tree copier while retaining the downloaded `.artifact` tree in staging. That retained transport tree already participates in the current V1 path/content digest, so the implementation deliberately preserves this established staged-file layout rather than moving/removing the source copy. The shared copier also handles a package's own nested `.artifact` directory without following links. Single-binary placement now streams a checked regular file into an exclusive destination rather than reading the entire binary into memory.
- Additional regression tests cover a file-URL symlink root, a nested symlink and partial-copy cleanup, a symlinked binary source, a symlinked file-copy destination, large binary content fidelity, a package that itself contains a `.artifact` directory, and preservation of the downloaded `.artifact` staging tree alongside the copied install-root files. The earlier tree tests continue to cover symlink rejection and legacy digest compatibility.
- Regression coverage exercises linked files, linked directories, a linked root, directory verification with an unlisted link, streaming-copy behavior through content checks, and executable-bit preservation. A compatibility test asserts that changing executable mode does not alter the existing path/content digest.
- The shared `artifact.CopyFile` helper uses the same root-confined regular-file checks and streams into an exclusive destination. Provider `HTTPDownloader` now streams both HTTP response bodies and checked local file sources directly into its temporary file, then verifies the completed-file checksum; it no longer materializes the entire body in a `[]byte`. Provider installation rejects linked/special local roots and downloaded payloads, rejects unsafe single-file artifact names, and streams raw binary staging through `artifact.CopyFile`.
- File URL decoding is centralized in `artifact.LocalFileURLPath` and used by both provider and capability-runtime downloaders. It handles POSIX paths, Windows drive-qualified URLs where the drive appears in the URL host or first path segment, localhost forms, and network-authority/UNC paths. Platform-specific tests cover native path round-tripping and Windows drive syntax.
- Provider `HTTPDownloader` also accepts unknown-length/chunked HTTP responses without first accumulating them in memory. It retains the existing five-minute client timeout and checksum-after-download behavior; it does not yet enforce a maximum response size. Windows drive-qualified `file://` paths are handled explicitly.
- Provider `Installer.materialize` checks local source roots and downloaded payloads with `Lstat` before copying/extracting, so a custom Downloader cannot bypass the regular-file policy by returning a symlink or special entry. Artifact names must be a single path segment before being joined to the staging root; existing provider single-file staging permissions remain `0644`.
- Provider regression tests exercise an unknown-length chunked HTTP response, a symlinked file URL, a large single-binary installation, and a traversal-style artifact filename. This closes the second whole-file buffering path found in the provider install surface, but does not impose a response-size or disk quota. Remote HTTP bodies and archive expansion remain subject to the resource-budget decision work.

This is a focused hardening of the current V1 tree operations, not a new package identity scheme. The installed-tree digest continues to omit executable mode and empty directories; defining a canonical metadata-aware digest and cross-language golden vectors remains an Architect/Reviewer/Security decision. The branch is a draft pending CI and review. Remote HTTP response bodies remain unbounded by Neuron-owned byte ceilings; this follow-up does not claim otherwise. It also does not resolve missing byte/disk quotas, archive expansion limits, protocol I/O, WASI output and memory budgets, publisher authenticity, native OS permission isolation, or descendant lifetime guarantees. It does not close issue #20 or constitute Security approval.

## 9. Current-main follow-up evidence (2026-12-14)

The findings above describe the source baseline recorded in the report header. Rechecking the current `main` tree at `659bdc439783f669927dac595a9a25ec744a31fc` changes the status of SEC-1:

### SEC-1 — Resolved in current main

The legacy JSON process path no longer inherits `os.Environ()`. Both one-shot JSON and pooled gRPC children now use the shared `allowlistedEnvironment()` helper in `nore/internal/mechanism/process/environment.go`. The allowlist is limited to PATH, HOME, LANG, LC_ALL, TZ, TMPDIR, SSL_CERT_FILE and SSL_CERT_DIR; protocol/type/version metadata are appended explicitly by the legacy launcher.

Regression tests in `nore/internal/mechanism/process/runtime_test.go` cover both transports with `NEURON_TEST_SECRET` and `AWS_SECRET_ACCESS_KEY` sentinel variables and verify that PATH remains available:

- `TestLegacyJSONEnvironmentIsAllowlisted` (around lines 161–187).
- `TestGRPCWorkerEnvironmentIsAllowlisted` (around lines 218–240).
- `TestWorkerEnvIsAllowlisted` also directly checks the pooled worker environment.

Exact-main validation: Go workspace and all seven main CI jobs passed on `659bdc439783f669927dac595a9a25ec744a31fc` (workflow run `49272846180`); the .NET SDK workflow passed on the same commit (run `49272845735`). These runs establish regression validation at that commit, not an independent security certification.

### Remaining resource-related findings

- **SEC-2 remains open.** PR #38's rooted tree traversal and streaming copies reduce symlink exposure and whole-file buffering, and the resource-corpus auditor now measures release candidates. Neither mechanism enforces download-byte, archive-entry, expanded-byte, protocol-output or aggregate staging quotas. The new `runtime-profile` branch adds opt-in WASI fixture measurements; it does not add resource ceilings.
- **SEC-7 remains open.** The production WASI configuration still has no approved explicit memory-page or output ceilings. The new profiling path records module/request/stdout/stderr sizes, initial memory and a 1 ms sampled linear-memory peak for controlled CI fixtures. The sampled peak is only a lower bound and is not a safe maximum. No WASI quota, cache eviction or aggregate concurrency policy is enabled.
- **SEC-3, SEC-4, SEC-5 and SEC-6 remain design/control blockers as described above.** This follow-up did not re-certify native-process permission isolation, descendant lifetime containment, the legacy digest's execution-metadata semantics or publisher authenticity.

Issue #20 remains open. Neuron remains V1. No public contract or runtime resource policy is approved by this source update.
