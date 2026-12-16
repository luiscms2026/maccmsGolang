package recordread

import "testing"

// TestD08 is the D08 domain acceptance entry for the record read/clear/delete
// slice (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$').
// It aggregates the slice's acceptance assertions — the four display types are
// never confused (V24442), a type-clear never touches another type (V24502), a
// single delete of a missing id is idempotent 204 (V24688), the merged
// play-history preview groups by mid:rid preserving order (V24611), the
// read-chapters answer carries chapters + the last position (V24553), and the
// three read paths never write to the store — together with a storage-failure
// counter-example. Every subtest runs a real assertion so an empty or skipped
// run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V24442/list_four_types_not_confused", TestListFourTypesNotConfused)
	t.Run("V24442/list_default_aggregation_excludes_browse_download", TestListDefaultAggregationWritableOnly)
	t.Run("V24502/clear_type2_does_not_touch_type4", TestClearTypeDoesNotAffectOtherType)
	t.Run("V24688/delete_nonexistent_id_idempotent_204", TestDeleteIdempotent)
	t.Run("V24611/play_history_preview_merges_by_mid_rid", TestPlayMergedMergeByMidRidPreservesOrder)
	t.Run("V24553/read_chapters_chapters_and_last_position", TestReadChaptersChaptersAndLast)
	t.Run("read_paths_do_not_write", TestReadPathsDoNotWrite)
	t.Run("store_failure_propagates", TestStoreFailurePropagates)
}
