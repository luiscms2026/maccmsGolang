package dbslowqueries

import "testing"

// TestD16 is the D16 domain entry for the db:slow-queries diagnostic command
// slice. It aggregates the acceptance assertions under the project's domain
// test name so `go test -run '^TestD16$'` runs real cases (no zero-test pass).
// The command is a manual side-effect-free diagnostic (not a schedule task),
// so the acceptance is the v11 SlowQueryReportServiceTest / issue #1824 unit
// coverage: slow-log parse + min-ms filter, fingerprint folding, grouping and
// sorting, EXPLAIN admission guards (SELECT-only, no multi-statement, no INTO
// OUTFILE/DUMPFILE, no comment obfuscation), option-bound rejection, and the
// fail-closed missing-DB / permission-denied negative paths.
func TestD16(t *testing.T) {
	t.Run("parse_and_minms", func(t *testing.T) {
		TestParseSlowLogBlocks(t)
		TestParseSlowLogMinMsFilter(t)
	})
	t.Run("fingerprint", func(t *testing.T) {
		TestFingerprintFoldsLiterals(t)
		TestFingerprintKeepsIdentifierDigits(t)
		TestFingerprintDoesNotCollapseJoinIn(t)
	})
	t.Run("group_and_sort", func(t *testing.T) {
		TestGroupMergesSameFingerprint(t)
		TestGroupSortCountLimit(t)
	})
	t.Run("explain_admission", func(t *testing.T) {
		TestIsExplainableSelectOnly(t)
		TestIsExplainableIntoOutfile(t)
		TestIsExplainableCommentObfuscation(t)
	})
	t.Run("option_bounds", func(t *testing.T) {
		TestNormalizeOptionBounds(t)
		TestNormalizeDefaults(t)
	})
	t.Run("fail_closed", func(t *testing.T) {
		TestBuildFileOpenError(t)
		TestBuildNoDBPerformanceSchemaFailsClosed(t)
		TestBuildNoDBExplainFailsClosed(t)
		TestBuildPerformanceSchemaPermissionDenied(t)
	})
	t.Run("build_and_explain", func(t *testing.T) {
		TestBuildSlowLogSuccess(t)
		TestBuildStdin(t)
		TestBuildPerformanceSchemaConvertsAndFilters(t)
		TestBuildExplainOnlyRunsForExplainableSelect(t)
		TestBuildExplainSingleSampleFailureDoesNotAbort(t)
	})
}
