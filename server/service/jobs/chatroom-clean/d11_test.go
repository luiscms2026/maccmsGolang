package chatroomclean

import "testing"

// TestD11 is the D11 domain entry for the chatroom:clean command slice. It
// aggregates the acceptance assertions under the project's domain test name so
// `go test -run '^TestD11$'` runs real cases (no zero-test pass). chatroom:clean
// is a scheduled command (commands.tsv domain 11), so its V/G evidence is the
// command itself (V = commands.tsv chatroom:clean, ChatroomClean.php:33) plus
// the skip / delete / fail-closed contracts reproduced below; it has no HTTP
// route entry in trace.tsv.
func TestD11(t *testing.T) {
	t.Run("chatroom_clean_retain_days_nonpositive_skips", func(t *testing.T) {
		TestCleanRetainDaysZeroSkips(t)
		TestCleanRetainDaysNegativeSkips(t)
	})
	t.Run("chatroom_clean_deletes_over_age_strict_boundary_idempotent", func(t *testing.T) {
		TestCleanDeletesOnlyOverAgeRows(t)
		TestCleanIdempotent(t)
	})
	t.Run("chatroom_clean_fail_closed", func(t *testing.T) {
		TestCleanResolverErrorPropagates(t)
		TestCleanStoreErrorPropagates(t)
		TestCleanNilDependencies(t)
	})
	t.Run("chatroom_clean_gorm_store", func(t *testing.T) {
		TestGormStoreDeleteOlderThan(t)
		TestGormStoreNilDBFailsClosed(t)
	})
}
