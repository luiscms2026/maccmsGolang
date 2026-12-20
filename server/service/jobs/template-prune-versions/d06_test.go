package templatepruneversions

import "testing"

// TestD06 is the domain-06 builder entry for the template:prune-versions command
// slice. The command has no dedicated G case in cases.tsv (it is carried by
// commands.tsv line 60: `06 template:prune-versions
// app/common/command/TemplatePruneVersions.php:22`), so this entry groups the v11
// command contract — keep newest N plus current, keep clamping, manifest-before-
// files deletion with orphan retry, the one-hour orphan grace window, the
// fail-closed skip on an unreadable current.json, and the non-zero exit code on
// any failure — under a stable sub-test name so `go test -run '^TestD06$'`
// selects the cases instead of silently matching zero tests.
func TestD06(t *testing.T) {
	t.Run("template_prune_versions", func(t *testing.T) {
		t.Run("keep_newest_n_plus_current", TestPruneKeepsNewestN)
		t.Run("current_kept_even_if_old", TestPruneKeepsCurrentEvenIfOld)
		t.Run("keep_clamping", TestPruneKeepClamping)
		t.Run("keep_upper_bound_100", TestPruneKeepUpperBound100)
		t.Run("deletion_order_and_orphan_retry", TestPruneDeletionOrderAndOrphanRetry)
		t.Run("orphan_grace_window", TestPruneOrphanGraceWindow)
		t.Run("invalid_current_skips_pack", TestPruneInvalidCurrentSkipsPack)
		t.Run("history_and_draft_untouched", TestPruneDoesNotTouchHistoryOrDraft)
		t.Run("invalid_dir_name_noop", TestPruneInvalidDirNameNoop)
		t.Run("command_fails_closed_on_failure", TestCommandRunFailsClosedOnPackFailure)
		t.Run("command_fails_closed_on_list_failure", TestCommandRunFailsClosedOnListFailure)
	})
}
