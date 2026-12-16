package datareplace

import "testing"

// TestD16 is the D16 domain entry for the batch data-replace slice. It
// aggregates the G05 acceptance plus the negative/anti-examples so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("G05", testG05FingerprintStaleAndAccurateReplace)
	t.Run("ExecuteSkipsChangedRow", testExecuteSkipsChangedRow)
	t.Run("ExecuteSkipsNullVsEmpty", testExecuteSkipsNullVsEmpty)
	t.Run("SubmitPlayer", testSubmitPlayer)
	t.Run("TargetValidation", testTargetValidation)
	t.Run("ClaimRecoveredFromCrash", testClaimRecoveredFromCrash)
}
