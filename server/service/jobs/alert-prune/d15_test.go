package alertprune

import "testing"

// TestD15 is the D15 domain entry for the alert:prune command-body slice. It
// aggregates the v11 AlertPruneCommandTest acceptance cases under the project's
// domain test name so `go test -run '^TestD15$'` runs real cases (no zero-test
// pass).
func TestD15(t *testing.T) {
	t.Run("days_180_deletes_over_age_keeps_fresh", func(t *testing.T) {
		TestPruneDefault180DeletesOverAgeRows(t)
	})
	t.Run("days_0_is_illegal_not_noop", func(t *testing.T) {
		TestPruneDaysZeroIsIllegal(t)
	})
	t.Run("days_out_of_range_fails_closed_no_delete", func(t *testing.T) {
		TestPruneDaysOutOfRangeErrors(t)
	})
	t.Run("days_1_lower_bound_deletes_over_age", func(t *testing.T) {
		TestPruneDaysOneLowerBound(t)
	})
	t.Run("days_3650_upper_bound_valid", func(t *testing.T) {
		TestPruneDaysUpperBoundValid(t)
	})
	t.Run("store_failure_surfaces_no_fake_success", func(t *testing.T) {
		TestPrunePropagatesStoreErrors(t)
	})
	t.Run("gorm_delete_only_over_age_rows", func(t *testing.T) {
		TestGormDeleteEventsOlderThan(t)
		TestGormDeleteNoRowsAffected(t)
	})
}
