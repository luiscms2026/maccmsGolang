package updatetask

import "testing"

// TestD16 is the D16 domain entry for the update:task command slice. It
// aggregates the §A "官方安全更新" fixed-action cases so `go test -run
// '^TestD16$'` runs real command-handler cases (no zero-test pass): the closed
// action set, the URL/path/shell input rejection, the fail-closed
// "never fake success" contract, and the claim→heartbeat→finish→rollback
// lease lifecycle.
func TestD16(t *testing.T) {
	t.Run("G_update_task_claim_heartbeat_finish_rollback", func(t *testing.T) {
		TestClaimNoTasksReturnsNone(t)
		TestClaimReturnsAndMarksInstalling(t)
		TestHeartbeatOwnedAndForeign(t)
		TestFinishAndFail(t)
		TestRollback(t)
	})
	t.Run("G_update_task_cancel_policy_state_manifest", func(t *testing.T) {
		TestCancelQueuedAndInstalling(t)
		TestPolicyAndState(t)
		TestManifest(t)
	})
	t.Run("G_update_task_rejects_url_path_shell", func(t *testing.T) {
		TestRejectsURLPathShellInputs(t)
	})
	t.Run("G_update_task_fail_closed_no_fake_success", func(t *testing.T) {
		TestFinishUnknownTaskFailsClosed(t)
		TestNilServiceFailsClosed(t)
		TestUnknownOpIsUsageError(t)
		TestMissingTaskIsUsageError(t)
		TestUnknownOptionIsUsageError(t)
		TestPolicyBadEnableIsUsageError(t)
	})
}
