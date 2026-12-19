package migratestate

import "testing"

// TestD16 is the D16 domain entry point for this slice (Go 自有迁移状态,
// issues.md D16b / trace.tsv V04188, V04221). The sub-tests cover:
//
//	pending_applied        空库列全部 pending、应用后 pending 为空
//	concurrent_trigger     并发 run 仅一次入队、另一 422
//	running_422            running 时 migration_already_running 防重
//	queued_422             queued 时同样防重
//	terminal_rerun         终态后重新触发（重置为 queued）
//	unknown_state_rejected 未知状态拒绝
func TestD16(t *testing.T) {
	t.Run("pending_applied", func(t *testing.T) {
		TestPendingAppliedAgainstLedger(t)
	})
	t.Run("concurrent_trigger", TestConcurrentTriggerSingleFlight)
	t.Run("running_422", TestTriggerRunningReturnsAlreadyRunning)
	t.Run("queued_422", TestTriggerQueuedReturnsAlreadyRunning)
	t.Run("terminal_rerun", TestTriggerAfterTerminalReruns)
	t.Run("unknown_state_rejected", TestTriggerUnknownStatusRejected)
	t.Run("run_reports_state", TestRunReportsCurrentState)
	t.Run("key_conflict_maps_422", TestEnqueueFreshKeyConflictMapsToAlreadyRunning)
}
