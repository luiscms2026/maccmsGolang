package accesslogprune

import "testing"

// TestD15 is the domain-15 entry for the access-log:prune command slice. The
// command has no dedicated G case in cases.tsv (it is carried by commands.tsv
// line 2: `15 access-log:prune app/common/command/AccessLogPrune.php:31`), so
// this entry groups the v11 command contract — the strict `<` retention
// boundary, NULL-created_at survival, the [1,3650] days bound with 0 illegal,
// and the fail-closed exit behavior — under a stable sub-test name so
// `go test -run '^TestD15$'` selects the cases instead of silently matching
// zero tests.
func TestD15(t *testing.T) {
	t.Run("access_log_prune", func(t *testing.T) {
		t.Run("retention_deletes_over_age_strict_lt", TestPruneDeletesOnlyOverAgeRows)
		t.Run("null_created_at_survives", TestPruneNullCreatedAtSurvives)
		t.Run("days_zero_is_invalid_not_skip", TestPruneDaysZeroInvalid)
		t.Run("out_of_range_fails_closed", TestPruneDaysOutOfRangeErrors)
		t.Run("command_fails_closed_on_invalid_input", TestCommandRunFailClosed)
		t.Run("gorm_delete_older_than_strict_lt", TestGormStoreDeleteOlderThanStrictLessThan)
	})
}
