package datareplaceprune

import "testing"

// TestD16 is the D16 domain entry for the data-replace:prune command slice. It
// aggregates the positive acceptance cases and the negative/anti-examples so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("DeletesOnlyExpiredFinishedTasks", TestRunDeletesOnlyExpiredFinishedTasks)
	t.Run("DaysZeroSkips", TestRunDaysZeroSkips)
	t.Run("OmittedDaysUsesDefault", TestRunOmittedDaysUsesDefault)
	t.Run("DaysInvalidFailsClosed", TestRunDaysInvalidFailsClosed)
	t.Run("MissingDependencyFailsClosed", TestRunMissingDependencyFailsClosed)
	t.Run("StoreErrorRollsBack", TestRunStoreErrorPropagatesAndRollsBack)
	t.Run("StoreErrorPropagates", TestRunStoreErrorPropagates)
	t.Run("IdempotentRepeat", TestRunIdempotentRepeat)
	t.Run("RetainsNullCreatedAt", TestRunRetainsNullCreatedAt)
	t.Run("NoExpiredTasksOutput", TestRunNoExpiredTasksOutput)
	t.Run("OutputMessagesExact", TestOutputMessagesAreExact)
}
