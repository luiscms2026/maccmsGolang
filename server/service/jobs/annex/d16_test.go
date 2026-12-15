package annex

import "testing"

// TestD16 is the D16 domain entry for the annex ledger slice. It aggregates the
// acceptance assertions under the project's domain test name so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("write_verify_switch_reference_and_failure_keeps_old", func(t *testing.T) {
		TestReplaceSwitchesReference(t)
		TestReplacePutFailureKeepsOldVersion(t)
		TestReplaceValidationFailureKeepsOldVersion(t)
		TestReplaceValidationFailureSameKeyRestoresOldVersion(t)
	})
	t.Run("adminloginbg_resolver_missing_row_skipped", func(t *testing.T) {
		TestAnnexResolverWiringToAdminLoginBg(t)
	})
	t.Run("prune_no_false_delete_and_force_delete_clears_object_and_row", func(t *testing.T) {
		TestPruneOnlyRemovesUnreferencedOldRows(t)
		TestPruneWatermarkExemption(t)
		TestPruneWatermarkExemptionOnlyWhenConfigured(t)
		TestDeleteRealReferenceRequiresForce(t)
	})
	t.Run("isolated_bucket_read_write", func(t *testing.T) {
		TestCreateWritesImmutableObjectThenLedger(t)
	})
}
