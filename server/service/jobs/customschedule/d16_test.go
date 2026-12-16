package customschedule

import "testing"

// TestD16 is the D16 domain entry for the custom-schedule-task slice. It
// aggregates the acceptance cases under the project's domain test name so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass). The V numbers
// are the trace.tsv route ids this slice's service layer backs (the HTTP
// adapter/controller wiring is the integrator's concern, recorded as 未接线).
func TestD16(t *testing.T) {
	t.Run("V39270_create_name_duplicate_and_action_whitelist", func(t *testing.T) {
		TestCreateDuplicateName(t)
		TestCreateUnknownActionType(t)
	})
	t.Run("V39531_action_types_whitelist_directory", func(t *testing.T) {
		TestActionTypesDirectory(t)
	})
	t.Run("V39321_batch_status", func(t *testing.T) {
		TestBatchStatus(t)
	})
	t.Run("V39452_delete", func(t *testing.T) {
		TestDelete(t)
	})
	t.Run("V39480_run_enqueue_and_busy", func(t *testing.T) {
		TestRunEnqueuesOnceAndAdvances(t)
		TestRunBusyPropagates(t)
	})
	t.Run("next_run_at_interval", func(t *testing.T) {
		TestNextRunAtInterval(t)
		TestNextRunAtIntervalCrossDay(t)
		TestNextRunAtIntervalWithWeeks(t)
	})
	t.Run("next_run_at_weekly_hourly", func(t *testing.T) {
		TestNextRunAtWeeklyHourlySkipsCurrentHour(t)
		TestNextRunAtWeeklyHourlyCrossWeekBoundary(t)
		TestNextRunAtWeeklyHourlySameDayLater(t)
	})
}
