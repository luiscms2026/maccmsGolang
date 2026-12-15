package engine

import "testing"

// TestD16 is the D16a domain entry for the minimal persistent task and object
// interfaces. It aggregates the acceptance assertions under the project's
// domain test name so `go test -run '^TestD16$'` runs real cases (no zero-test
// pass).
func TestD16(t *testing.T) {
	t.Run("task_concurrent_trigger_only_one_running", func(t *testing.T) {
		TestTriggerConcurrentDedupe(t)
	})
	t.Run("task_overdue_running_recovered_and_visible_failed", func(t *testing.T) {
		TestRecoverOverdueMarksVisibleFailed(t)
	})
	t.Run("task_late_callbacks_do_not_rewind_terminal", func(t *testing.T) {
		TestMarkDoneThenLateCallbacksDoNotRewind(t)
		TestMarkFailedThenLateDoneDoesNotRewind(t)
	})
	t.Run("object_put_failure_leaves_no_half_key", func(t *testing.T) {
		TestPutStorageErrorLeavesNoHalfKey(t)
		TestPutVerifyFailureRollsBackNoHalfKey(t)
	})
	t.Run("object_put_failure_keeps_previous_version", func(t *testing.T) {
		TestPutStorageErrorKeepsPreviousVersion(t)
		TestPutVerifyFailureOnRewriteRestoresPreviousVersion(t)
	})
}
