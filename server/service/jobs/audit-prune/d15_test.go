package auditprune

import "testing"

// TestD15 is the domain-15 entry for the audit:prune command slice. The command
// has no dedicated G case in cases.tsv (it is carried by commands.tsv line 10:
// `15 audit:prune app/common/command/AuditPrune.php:33`), so this entry groups
// the v11 command contract — retention window, the audit:prune self-record,
// and the fail-closed exit behavior — under a stable sub-test name so
// `go test -run '^TestD15$'` selects the cases instead of silently matching
// zero tests.
func TestD15(t *testing.T) {
	t.Run("audit_prune", func(t *testing.T) {
		t.Run("retention_deletes_over_age_and_records_self", TestPruneDeletesOnlyOverAgeRowsAndRecordsSelf)
		t.Run("days_zero_is_invalid_not_skip", TestPruneDaysZeroInvalid)
		t.Run("out_of_range_fails_closed", TestPruneOutOfRangeErrors)
		t.Run("command_fails_closed_on_invalid_input", TestCommandRunFailClosed)
	})
}
