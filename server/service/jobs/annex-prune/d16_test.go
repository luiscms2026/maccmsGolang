package annexprune

import "testing"

// TestD16 is the D16 domain entry for the annex:prune command slice. It
// aggregates the positive acceptance cases and the negative/anti-examples so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("explicit_days_prunes_and_reports", TestRunExplicitDaysPrunes)
	t.Run("omitted_days_uses_config_default", TestRunOmittedDaysUsesConfigDefault)
	t.Run("days_zero_skips_no_prune_call", TestRunDaysZeroSkips)
	t.Run("invalid_days_fail_closed", TestRunExplicitDaysInvalid)
	t.Run("config_read_error_fail_closed", TestRunConfigReadErrorFailsClosed)
	t.Run("config_out_of_range_fail_closed", TestRunConfigOutOfRangeFailsClosed)
	t.Run("missing_pruner_fail_closed", TestRunNilPrunerFailsClosed)
	t.Run("pruner_error_propagates", TestRunPrunerErrorPropagates)
	t.Run("drives_real_annex_service", TestRunDrivesRealAnnexService)
}
