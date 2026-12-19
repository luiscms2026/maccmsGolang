package metricprune

import "testing"

// TestD15 is the D15 domain entry for the metric:prune command slice. It
// aggregates the acceptance assertions under the project's domain test name so
// `go test -run '^TestD15$'` runs real cases (no zero-test pass).
//
// metric:prune is a cron command (not an HTTP route), so it carries no V entry
// in trace.tsv; its acceptance comes from the v11 MetricPruneCommandTest /
// MetricPruneConfigTest assertions reproduced here (hour retention window,
// --days explicit-vs-config priority, fail-closed 0/negative/over-max/non-
// numeric, minute window, metric_day untouched, monitor switch).
func TestD15(t *testing.T) {
	t.Run("command", func(t *testing.T) {
		t.Run("hour_retention_window_and_boundary", TestPruneHourDeletesOnlyOverAgeRows)
		t.Run("days_zero_negative_overmax_fail_closed", TestPruneHourDaysOutOfRangeErrors)
		t.Run("days_zero_exit_code_contract", TestPruneHourDaysZeroExitCodeContract)
		t.Run("minute_window_bounds", TestPruneMinutesBounds)
		t.Run("monitor_disabled_no_op", TestCommandMonitorDisabled)
		t.Run("default_days", TestCommandDefaultDays)
		t.Run("config_override", TestCommandConfigOverride)
		t.Run("explicit_days_priority", TestCommandExplicitDaysPriority)
		t.Run("non_numeric_days_fail_closed", TestCommandInvalidDaysFlag)
		t.Run("store_error_fail_closed", TestCommandStoreErrorFailsClosed)
		t.Run("gorm_store_hour_delete", TestGormStoreDeleteHourOlderThan)
		t.Run("gorm_store_minute_delete", TestGormStoreDeleteMinuteOlderThan)
		t.Run("gorm_store_never_touches_metric_day", TestGormStoreDoesNotTouchMetricDay)
	})
}
