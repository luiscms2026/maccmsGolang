package bufferstatus

import "testing"

// TestD16 is the D16 domain entry for the buffer:status command slice. It
// aggregates the buffer-status acceptance assertions under the project's domain
// test name so `go test -run '^TestD16$'` runs real cases (no zero-test pass):
// full field set, never-flushed informational, stale-warning + error log, and
// the fail-closed paths (a real Valkey read failure is an error, never a fake
// success).
func TestD16(t *testing.T) {
	t.Run("reports_full_field_set", TestRunReportsFullFieldSet)
	t.Run("never_flushed_is_informational", TestRunNeverFlushedNoWarning)
	t.Run("stale_warning_and_error_log", TestRunStaleWarningAndErrorLog)
	t.Run("leftover_flushing_key", TestRunLeftoverFlushingKeyReported)
	t.Run("fail_closed", func(t *testing.T) {
		TestRunFailClosed(t)
	})
}
