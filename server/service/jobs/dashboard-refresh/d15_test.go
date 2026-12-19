package dashboardrefresh

import "testing"

// TestD15 is the D15 domain entry for the `dashboard:refresh` command body. It
// aggregates the command's acceptance cases (summary + trends double-write,
// fail-closed core metrics, probe degradation, cache-write fail-closed) so
// `go test -run '^TestD15$'` runs real cases (no zero-test pass). The HTTP read
// endpoints (V04369 summary / V04401 trends) are a separate, unwired slice and
// are not re-declared here.
func TestD15(t *testing.T) {
	t.Run("summary_double_write_and_shape", func(t *testing.T) {
		TestRefreshSummaryWritesBothSnapshotsWithCorrectShape(t)
	})
	t.Run("trends_double_write_and_series", func(t *testing.T) {
		TestRefreshTrendsWritesBothSnapshots(t)
	})
	t.Run("command_writes_all_four_snapshots", func(t *testing.T) {
		TestRefreshWritesAllFourSnapshots(t)
	})
	t.Run("core_metric_failure_fails_closed", func(t *testing.T) {
		TestSummaryCoreMetricFailureFailsClosed(t)
	})
	t.Run("probe_failure_degrades_not_fails", func(t *testing.T) {
		TestProbeFailuresDegradeButDoNotFailRefresh(t)
	})
	t.Run("cache_write_failure_fails_closed", func(t *testing.T) {
		TestCacheWriteFailureFailsClosed(t)
	})
	t.Run("trends_block_degrades_independently", func(t *testing.T) {
		TestTrendsBlockDegradesIndependently(t)
	})
	t.Run("today_change_percent_rounding", func(t *testing.T) {
		TestTodayChangePercentRounding(t)
	})
	t.Run("today_change_percent_zero_when_yesterday_zero", func(t *testing.T) {
		TestTodayChangePercentZeroWhenYesterdayZero(t)
	})
}
