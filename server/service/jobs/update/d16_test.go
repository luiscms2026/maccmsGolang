package update

import "testing"

// TestD16 is the D16 domain entry for the "隔离更新制品" slice. It aggregates
// the specification's acceptance cases (A/B 官方安全更新: update:check 验签失败
// 拒绝且不安装任何制品; update:task 拒绝 URL/路径/shell 参数; claim/heartbeat
// 租约与过期心跳可观察) so `go test -run '^TestD16$'` runs real cases (no
// zero-test pass).
func TestD16(t *testing.T) {
	t.Run("G_check_signature_failure_rejects_without_install", func(t *testing.T) {
		TestCheckSignatureFailureRejectsWithoutInstall(t)
	})
	t.Run("G_check_verifies_and_writes_site_state", func(t *testing.T) {
		TestCheckVerifiesAndWritesSiteState(t)
	})
	t.Run("G_check_freshness_cache_security_900s", func(t *testing.T) {
		TestCheckFreshnessSecurityTTL(t)
	})
	t.Run("G_task_rejects_url_path_shell_inputs", func(t *testing.T) {
		TestTaskRejectsURLPathShell(t)
	})
	t.Run("G_task_claim_heartbeat_lease_and_stale_reap", func(t *testing.T) {
		TestTaskClaimHeartbeatLease(t)
		TestTaskStaleHeartbeatReap(t)
	})
	t.Run("G_task_concurrent_claim_only_one_wins", func(t *testing.T) {
		TestTaskConcurrentClaimOneWins(t)
	})
	t.Run("G_task_lifecycle_finish_cancel_rollback", func(t *testing.T) {
		TestTaskLifecycleTransitions(t)
	})
}
