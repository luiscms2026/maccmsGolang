package pluginpruneversions

import "testing"

// TestD07 is the D07 domain entry for the plugin:prune-versions slice. It
// aggregates the retention + reclaim acceptance behaviors from the v11
// PluginVersionPruneTest suite (issue #22, PLG-5) plus the fail-closed
// negative examples, so `go test -run '^TestD07$'` runs real cases (no
// zero-test pass). The scheduler registration (plugin_prune_versions,
// daily_at 06:30) and console registration are the integrator's serial wiring
// and are deliberately not asserted here.
func TestD07(t *testing.T) {
	t.Run("keep_newest_plus_current", TestKeepNewestPlusCurrent)
	t.Run("current_always_kept_even_oldest", TestCurrentAlwaysKeptEvenOldest)
	t.Run("current_invalid_pointer_not_kept", TestCurrentInvalidPointerNotKept)
	t.Run("keep_clamp_bounds", TestKeepClamp)
	t.Run("keep_upper_bound_100", TestKeepClampUpperBound100)
	t.Run("delete_order_manifest_then_files", TestDeleteOrderManifestThenFiles)
	t.Run("single_version_delete_failure_isolates", TestSingleVersionDeleteFailureIsolates)
	t.Run("orphan_grace_window", TestOrphanGrace)
	t.Run("orphan_grace_boundary", TestOrphanGraceBoundary)
	t.Run("unparseable_version_never_swept", TestUnparseableVersionNeverSwept)
	t.Run("in_flight_upload_untouched", TestInFlightUploadUntouched)
	t.Run("prune_all_skips_invalid_slug", TestPruneAllSkipsInvalidSlug)
	t.Run("prune_all_list_failure_hard_error", TestPruneAllListFailureIsHardError)
	t.Run("current_version_read_failure_fails_closed", TestCurrentVersionReadFailureFailsClosed)
	t.Run("manifest_list_failure_counts_failure", TestManifestListFailureCountsFailure)
	t.Run("invalid_slug_noop", TestInvalidSlugNoop)
}
