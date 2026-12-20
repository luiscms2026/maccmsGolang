package resourcehubhealthcheck

import "testing"

// TestD16 is the D16 domain entry for the `resource-hub:health-check` command
// slice. It aggregates the positive path (exactly one dispatch job, summary
// verbatim, context pass-through) and the fail-closed negative branches (nil
// enqueuer, enqueue failure) so `go test -run '^TestD16$'` runs real cases (no
// zero-test pass).
func TestD16(t *testing.T) {
	t.Run("enqueues_exactly_one_dispatch_job", TestRunEnqueuesExactlyOneDispatchJob)
	t.Run("passes_context_through", TestRunPassesContextThrough)
	t.Run("summary_matches_v11_output", TestRunSummaryMatchesV11Output)
	t.Run("nil_enqueuer_fails_closed", TestRunNilEnqueuerFailsClosed)
	t.Run("enqueue_failure_fails_closed", TestRunEnqueueFailureFailsClosed)
}
