package collectdispatchdue

import "testing"

// TestD16 is the D16 domain entry for the `collect:dispatch-due` command
// slice. It aggregates the positive paths (due selection + optimistic
// claim/dispatch + watchdog reset) and the fail-closed negative branches so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass). The V number
// is the commands.tsv command id backing this slice; the command's scheduler
// registration and dispatch mapping in scheduleCommandRunner are the
// integrator's concern (recorded as 未接线).
func TestD16(t *testing.T) {
	t.Run("dispatches_due_jobs_in_id_order", TestRunDispatchesDueJobsInIDOrder)
	t.Run("limit_bounds", TestRunLimitBounds)
	t.Run("memory_claim_conditional", TestMemoryStoreClaimConditional)
	t.Run("skips_unclaimed_row", TestRunSkipsUnclaimedRow)
	t.Run("second_pass_does_not_redispatch", TestRunSecondPassDoesNotRedispatch)
	t.Run("watchdog_resets_stuck_runs", TestRunWatchdogResetsStuckRuns)
	t.Run("summary_matches_v11_output", TestRunSummaryMatchesV11Output)
	t.Run("empty_selection_succeeds", TestRunEmptySelectionSucceeds)
	t.Run("nil_store_fails_closed", TestRunNilStoreFailsClosed)
	t.Run("store_error_propagates", TestRunStoreErrorPropagates)
	t.Run("nil_enqueuer_fails_closed", TestRunNilEnqueuerFailsClosed)
	t.Run("enqueue_failure_fails_closed", TestRunEnqueueFailureFailsClosed)
	t.Run("claim_error_propagates", TestRunClaimErrorPropagates)
	t.Run("watchdog_error_propagates", TestRunWatchdogErrorPropagates)
}
