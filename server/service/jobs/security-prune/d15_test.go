package securityprune

import "testing"

// TestD15 is the D15 domain entry for the security:prune command slice. It
// groups the v11 SecurityPruneService/SecurityPrune acceptance (positive and
// negative) under a stable sub-test name so `go test -run '^TestD15$'` selects
// real cases instead of silently matching zero tests. security:prune is a
// COMMAND backlog item (backlog.tsv COMMAND security:prune 15), not a V/G
// trace entry, so the sub-tests carry the command's own negative examples:
// --days out of range is rejected fail-closed (no data touched), active
// ip_block rows are never deleted, and the anomaly retention window is clamped.
func TestD15(t *testing.T) {
	t.Run("security_prune", func(t *testing.T) {
		t.Run("invalid_days_rejected_fail_closed", TestPruneRejectsOutOfRangeDays)
		t.Run("anomaly_same_window_as_days", TestPruneAnomalySameWindowAsDays)
		t.Run("anomaly_window_clamped", TestPruneAnomalyClamp)
		t.Run("ipblock_only_ineffective_old_rows_deleted", TestPruneIPBlockOnlyIneffectiveOldRows)
		t.Run("ipblock_permanent_sentinel_never_deleted", TestPruneIPBlockPermanentSentinelNotDeleted)
		t.Run("store_error_propagates_no_fake_success", TestPruneStoreErrorPropagates)
	})
}
