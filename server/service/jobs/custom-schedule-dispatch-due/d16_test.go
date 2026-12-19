package customscheduledispatch

import "testing"

// TestD16 is the D16 domain entry for the `custom-schedule:dispatch-due`
// command slice. It aggregates the positive paths (due selection + optimistic
// claim/dispatch + next_run_at recomputation for interval and weekly_hourly)
// and the fail-closed negative branches so `go test -run '^TestD16$'` runs
// real cases (no zero-test pass). The command has no HTTP-route V number; it is
// registered in commands.tsv (域 16, custom-schedule:dispatch-due →
// app/common/command/CustomScheduleDispatchDue.php:48). The command's scheduler
// registration and dispatch mapping in scheduleCommandRunner are the
// integrator's concern (recorded as 未接线).
func TestD16(t *testing.T) {
	t.Run("dispatches_due_tasks_in_id_order", TestRunDispatchesDueTasksInIDOrder)
	t.Run("limit_bounds", TestRunLimitBounds)
	t.Run("memory_claim_conditional", TestMemoryStoreClaimConditional)
	t.Run("skips_unclaimed_row", TestRunSkipsUnclaimedRow)
	t.Run("second_pass_does_not_redispatch", TestRunSecondPassDoesNotRedispatch)
	t.Run("summary_matches_v11_output", TestRunSummaryMatchesV11Output)
	t.Run("empty_selection_succeeds", TestRunEmptySelectionSucceeds)
	t.Run("nil_store_fails_closed", TestRunNilStoreFailsClosed)
	t.Run("store_error_propagates", TestRunStoreErrorPropagates)
	t.Run("nil_enqueuer_fails_closed", TestRunNilEnqueuerFailsClosed)
	t.Run("enqueue_failure_fails_closed", TestRunEnqueueFailureFailsClosed)
	t.Run("claim_error_propagates", TestRunClaimErrorPropagates)
	t.Run("unknown_schedule_type_fails_closed", TestRunUnknownScheduleTypeFailsClosed)
}
