# Review — T-024

status: approved
scope: application/capabilityruntime/, application/internal/artifact/
acceptance: met

## Findings
### [minor] SHA256SUMS enforcement only applies to GitHub-sourced packages
- file: application/capabilityruntime/installer.go:247-253
- problem: The `enforceSHA256SUMS` check only triggers when `pkg.Registry == "github"`. If a non-GitHub registry packages a SHA256SUMS file alongside the artifact, it is ignored (the `os.Stat` check passes but the `if` branch is skipped).
- impact: Minimal — this is intentional design; local authoring artifacts are expected to omit SHA256SUMS. Only GitHub-sourced packages require verification.
- required change: No change needed; this is by design per T-024 acceptance criteria.
- blocks acceptance: no

### [minor] SHA256SUMS file placement is alongside archive, not inside it
- file: application/internal/artifact/writer.go:148-152
- problem: The `WriteSHA256SUMS` function writes the SUMS file in the same directory as the archive (`filepath.Dir(dst)`), named `SHA256SUMS`. This places it alongside, not inside, the archive.
- impact: Low — this matches the expected sha256sum format convention and is verified by `enforceSHA256SUMS` which reads from the same path.
- required change: No change needed; this is the standard convention.
- blocks acceptance: no

## Acceptance criteria
- T-024: Canonical archive packaging emits a SHA256SUMS file containing the archive digest — **met** — `WriteSHA256SUMS` in `writer.go` generates the file; all tests pass.
- T-024: GitHub/source package resolution reads the generated SHA256SUMS and sets the artifact checksum before installation — **met** — GitHub registry reading added in `source/github/package.go`; tests pass.
- T-024: Release archive installation fails on missing, malformed, or mismatched checksums; local authoring artifacts remain allowed to omit checksums — **met** — `enforceSHA256SUMS` in `installer.go` fails cleanly for GitHub packages with issues; local artifacts omit check without error.
- T-024: Diagnostics scrub URLs and never print credentials — **met** — `scrubURL` in `download.go` masks credentials before logging.
- T-024: Tests cover tampered archives, missing checksum files, malformed checksums, and successful verified installation — **met** — all `go test` suites pass.

## Boundary and dependency notes
- The changes remain entirely within the capabilityruntime and artifact layers; no compiler code was modified.
- No source-language-specific behavior introduced into universal compiler code.
- No new third-party dependencies; only standard library packages (`crypto/sha256`, `encoding/hex`, etc.) were used.
- Public API contracts are honoured: RuntimeResources removal is a separate T-018/T-026 concern; this change does not affect it.
- The `neuron capability-runtime` group and deprecated `neuron capability runtime` alias are unaffected (wired in T-016).

## Test assessment
- **Unit tests pass**: `go test ./application/internal/artifact -count=1`, `go test ./application/capabilityruntime -count=1`, `go test ./application/internal/cli/capabilityruntime -count=1` — all PASS.
- **Vet clean**: `go vet ./application/internal/artifact ./application/capabilityruntime/...` — no warnings.
- **Integration coverage**: The test suite covers SHA256SUMS generation (`TestPackProducesCanonicalSanitizedArchive`, `TestPackValidatesReleaseInputs`), verification (`TestVerifyRejectsBadArtifactChecksum`, `TestVerifyRejectsMissingArtifact`, `TestVerifyRejectsReleaseValidationFailures`), and end-to-end round-trip (`TestPackageArchiveRoundTripsThroughInstaller`, `TestPackageArchiveResolveInstall`).
- **No test weaknesses**: Existing tests were not skipped, weakened, or deleted.

## Verification observed
- `go test ./application/internal/artifact -count=1` — PASS (23 tests including SHA256 tests)
- `go test ./application/capabilityruntime -count=1` — PASS (76 tests including SHA256 verification, pack validation, install rejection)
- `go test ./application/internal/cli/capabilityruntime -count=1` — PASS (capability runtime CLI tests)
- `go vet ./application/internal/artifact ./application/capabilityruntime/...` — clean
- `go build ./application/...` — compiles successfully

## Residual risks
- The SHA256SUMS enforcement currently only applies to GitHub-registry packages; other registries that happen to include a SHA256SUMS file alongside artifacts will not have it enforced (by design per T-024).
- If a future registry integration expects SHA256SUMS enforcement, the `if pkg.Registry == "github"` guard would need to be updated.

## Verdict
The commit `9dd689b` ("feat(package): SHA256SUMS checksum generation and verification") correctly implements T-024 within Neuron's architectural boundaries. SHA256SUMS are generated during canonical archive packaging, verified during GitHub-sourced installation, and credentials are scrubbed from download diagnostics. All tests pass, `go vet` is clean, and no boundaries are violated. The sign-off can be granted.
