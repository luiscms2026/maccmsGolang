package bufferflushcmd

import "testing"

// TestD16 is the D16 domain entry for the buffer:flush command slice. It
// aggregates the command's positive/negative acceptance cases under the
// project's domain test name so `go test -run '^TestD16$'` runs real cases (no
// zero-test pass).
func TestD16(t *testing.T) {
	t.Run("flush_success_and_empty_flush_are_real", func(t *testing.T) {
		TestRunFlushSuccess(t)
		TestRunEmptyFlushIsRealNotFaked(t)
	})
	t.Run("contended_skip_and_safe_abort_exit_zero", func(t *testing.T) {
		TestRunContendedSkip(t)
		TestRunAborted(t)
	})
	t.Run("fail_closed_never_fakes_success", func(t *testing.T) {
		TestRunUnregisteredNameFailsClosed(t)
		TestRunMissingDependencyFailsClosed(t)
		TestRunRealFlushFailureFailsClosed(t)
		TestRunNilFlusherFailsClosed(t)
	})
}
