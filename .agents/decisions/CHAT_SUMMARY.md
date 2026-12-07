ADR-001 (Review 2): Revised pathValue in nore/internal/execution/execution.go:922-942 from DeepSnakeCase(payload) to lookup-level normalization (exact key match first, then CamelToSnake key match). Preserves user data shape; no payload rewriting. Overruled original ADR-001's DeepSnakeCase payload approach.

Verdict: Revised to lookup-level normalization contract.

Code change: pathValue function - replace payload = data.DeepSnakeCase(payload) with try m[segment] then loop over map keys checking core.CamelToSnake(k) == segment.

Tests to add (nore/internal/execution/execution_test.go): TestPathValue_ExactKeyMatch, TestPathValue_CamelCaseKeySnakeCasePath, TestPathValue_SnakeCaseKeySnakeCasePath, TestPathValue_KeyNotFound, TestPathValue_DeepNestedSnakeCaseMatch, TestPathValue_PreservesUserKeys.

Overruled: Original ADR-001's DeepSnakeCase(payload) approach. Replaced with lookup-level normalization per constraint 'preserve user data shape'.

ADR-002: BuildLocal now discovers archive-only version dirs. Modified collectLocalJobs in application/internal/runtimectl/build.go:283+ to call new findLocalArchiveDirs helper after manifest loop. Discovery now finds version dirs with archive but no runtime.json, consistent with registry DiscoverVersion (registry.go:71) which already supports archive-only layout.

Verdict: Accepted - BuildLocal now discovers archive-only dirs.

Code change: application/internal/runtimectl/build.go - add findLocalArchiveDirs function + archive discovery loop in collectLocalJobs.

Tests to add (application/internal/runtimectl/build_test.go): TestBuildLocal_DiscoverArchiveOnlyVersion, TestBuildLocal_ArchiveDirWithRuntimeJsonPrefered, TestFindLocalArchiveDirs_Basic.

Overruled: None - design aligns with existing DiscoverVersion support for archive-only dirs.

ADR-003: Flagship example layout accepted. One Go module with three cmd/ binaries (not three modules) - follows "no over-splitting" rule, shared module with GOWORK=off replace directives. Network-dependent upstream-status as separate opt-in assembly (not guarded step). test = SDK manifest assertions only (no runtime); build = build.sh + neuron build; script.sh ordering: typecheck→test→build per package, catalog shared incrementally.

Verdict: Accepted with modifications.

Key: examples/release_pipeline/ new dir; one Go module with three cmd/ binaries; package.json scripts; three runtime packages under runtimes/.

Overruled: Proposed three Go modules (rejected - over-splitting); network-dependent assembly as guarded step (rejected - CI risk); project config runtime.execution.mode controls wait/detach (false per R-102); durability via project config (false - deployment only); SDK signal/timer APIs available (false - not per R-101/R-109).