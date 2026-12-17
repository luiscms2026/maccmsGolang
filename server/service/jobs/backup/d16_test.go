package backup

import "testing"

// TestD16 是 D16 数据库备份/还原切片（BackupTaskService）的域测试入口。它聚合
// 规范 §G 的可执行验收（G04 还原校验和反例、G07 备份/还原重投分型），使
// `go test -run '^TestD16$'` 跑真实用例（非零测试空跑）。
func TestD16(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("restore_checksum_mismatch_rejected_without_row", TestRequestRestoreChecksumMismatch)
		t.Run("restore_target_not_done_rejected", TestRequestRestoreNotReady)
		t.Run("restore_target_not_found_rejected", TestRequestRestoreNotFound)
	})
	t.Run("G07", func(t *testing.T) {
		t.Run("backup_recovered_from_crash_reruns_to_done", TestResumeAfterCrashBackupRerun)
		t.Run("restore_recovered_from_crash_never_reruns", TestResumeAfterCrashRestoreFail)
	})
	t.Run("claim_three_state", TestClaimThreeState)
	t.Run("register_and_enqueue", TestRegisterBackupCreatesRowAndEnqueues)
	t.Run("delete_backup", TestDeleteBackupRemovesObjectAndRow)
	t.Run("delete_running_rejected", TestDeleteRunningReturnsNotReady)
}
