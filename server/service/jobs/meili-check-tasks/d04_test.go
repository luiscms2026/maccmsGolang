package meilichecktasks

import "testing"

// TestD04 is the D04 domain entry for the `meili:check-tasks` command slice. It
// aggregates the command-specific acceptance cases (v11 MeiliTaskCheck +
// MeiliTaskMonitor: poll tasks → log newly failed → advance cursor; disabled
// no-op; and the fail-closed Meili-unreachable / cursor-failure / missing-wiring
// paths) so `go test -run '^TestD04$'` runs real cases (no zero-test pass).
//
// The command is a schedule command (commands.tsv row 30), not an HTTP route,
// so there is no trace.tsv V entry; the V21584–V21805 /admin/meili/* entries
// belong to the separate meiliadmin HTTP surface (N047/S60400).
func TestD04(t *testing.T) {
	t.Run("G_check_tasks_disabled_noop", func(t *testing.T) {
		TestCheckDisabledNoop(t)
	})
	t.Run("G_check_tasks_new_failed_logged_and_counted", func(t *testing.T) {
		TestCheckNewFailedLoggedAndCounted(t)
	})
	t.Run("G_check_tasks_cursor_skips_seen_and_advances", func(t *testing.T) {
		TestCheckCursorSkipsSeen(t)
		TestCheckSucceededAdvancesCursor(t)
		TestCheckNoTasksNoAdvance(t)
	})
	t.Run("G_check_tasks_list_failure_fail_closed", func(t *testing.T) {
		TestCheckListFailureFailClosed(t)
		TestListTasksNon200FailsClosed(t)
		TestListTasksUndecodableFailsClosed(t)
		TestListTasksUnreachableFailsClosed(t)
	})
	t.Run("G_check_tasks_cursor_failure_fail_closed", func(t *testing.T) {
		TestCheckCursorReadFailureFailClosed(t)
		TestCheckCursorWriteFailureFailClosed(t)
	})
	t.Run("G_check_tasks_missing_wiring_fail_closed", func(t *testing.T) {
		TestCheckMissingWiringFailClosed(t)
		TestRunNilMonitorFailClosed(t)
	})
	t.Run("G_check_tasks_command_output", func(t *testing.T) {
		TestRunCountsFailed(t)
		TestRunDisabledSuccess(t)
		TestRunErrorPropagates(t)
		TestResultSummaryPlural(t)
	})
}
