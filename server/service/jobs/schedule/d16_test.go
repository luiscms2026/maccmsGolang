package schedule

import "testing"

// TestD16 is the D16 domain entry for the schedule registry/trigger/tick slice.
// It aggregates the specification's G01/G02/G03 acceptance cases so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		t.Run("concurrent_trigger_deduplicates", TestGormConcurrentTriggerDeduplicates)
		t.Run("running_returns_already_running", TestTriggerRunningReturnsAlreadyRunning)
		t.Run("watchdog_resets_stuck_run", TestGormWatchdogReset)
	})
	t.Run("G02", func(t *testing.T) {
		TestTickUnknownTypeReportedAndOthersRun(t)
	})
	t.Run("G03", func(t *testing.T) {
		TestTickToggleableOnlyReadsDisabledList(t)
	})
}
