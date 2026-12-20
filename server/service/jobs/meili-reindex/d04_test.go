package meilireindex

import "testing"

// TestD04 is the D04 domain entry for the `meili:reindex` command slice. It
// aggregates the command-specific acceptance cases (v11 MeiliReindexCommandTest:
// full reindex → exit 0 with completion/progress output; --batch-size out of
// range → non-zero exit with a prompt; plus the fail-closed lock/init-failure
// and interruption paths) so `go test -run '^TestD04$'` runs real cases (no
// zero-test pass). The shared reindex core (7-module visible-row re-ingestion,
// per-module push-failure marking, operation lock) is already covered by
// service/search/meiliadmin's TestD04; this entry covers the command wrapper
// layered on top of it.
func TestD04(t *testing.T) {
	t.Run("G_reindex_complete_exit0", func(t *testing.T) {
		TestRunComplete(t)
	})
	t.Run("G_batch_size_out_of_range_nonzero", func(t *testing.T) {
		TestRunBatchSizeOutOfRange(t)
		TestParseBatchSize(t)
	})
	t.Run("G_batch_size_boundary_valid", func(t *testing.T) {
		TestRunBatchSizeBoundaryValid(t)
	})
	t.Run("G_lock_contention_fail_closed", func(t *testing.T) {
		TestRunLockContention(t)
		TestRunLockAcquireFailure(t)
		TestRunNilLockFailClosed(t)
	})
	t.Run("G_init_failure_fail_closed_and_releases_lock", func(t *testing.T) {
		TestRunInitFailure(t)
		TestRunNilReindexerFailClosed(t)
	})
	t.Run("G_interrupted_exit130", func(t *testing.T) {
		TestRunInterruptedFlag(t)
		TestRunContextCancelInterrupt(t)
	})
	t.Run("G_module_failure_visible_exit0", func(t *testing.T) {
		TestRunModuleFailureVisible(t)
	})
}
