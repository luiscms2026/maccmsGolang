package collecthealthcheck

import "testing"

// TestD16 is the D16 domain entry for the `collect:health-check` command
// slice. It aggregates the positive path (due selection NULL-first + dispatch)
// and the fail-closed negative branches so `go test -run '^TestD16$'` runs
// real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("selects_null_and_stale_dispatches_null_first", TestRunSelectsNullAndStaleDispatchesNullFirst)
	t.Run("stale_ordering_oldest_first", TestRunStaleOrderingOldestFirst)
	t.Run("summary_matches_v11_output", TestRunSummaryMatchesV11Output)
	t.Run("empty_selection_succeeds", TestRunEmptySelectionSucceeds)
	t.Run("nil_interval_fails_closed", TestRunNilIntervalFailsClosed)
	t.Run("interval_error_propagates", TestRunIntervalErrorPropagates)
	t.Run("invalid_interval_fails_closed", TestRunInvalidIntervalFailsClosed)
	t.Run("nil_store_fails_closed", TestRunNilStoreFailsClosed)
	t.Run("store_error_propagates", TestRunStoreErrorPropagates)
	t.Run("nil_enqueuer_fails_closed", TestRunNilEnqueuerFailsClosed)
	t.Run("enqueue_failure_fails_closed", TestRunEnqueueFailureFailsClosed)
}
