package safety

import "testing"

// TestD15 是 D15「系统健康」切片的分域入口。它把 v11 安全体检/文件完整性/DB
// 挂马扫描的验收（trace V45853–V46287 中本切片覆盖的部分）分组到稳定子测试名
// 下，`go test -run '^TestD15$'` 能选中这些用例而不是静默匹配零测试。
//
// 覆盖的 V：V45853（checkup GET）、V45892（checkup/fix POST）、V45964
// （integrity/scan POST）、V46035（integrity GET）、V46069（malware/scan POST）、
// V46120（malware/scans GET）、V46164（malware/scans/{id} GET）。
// 未覆盖（属本任务范围外、留待整合人接线的独立切片）：V46203（malware/clean
// POST）、V46287（malware/cleans/{id} GET）。
func TestD15(t *testing.T) {
	t.Run("checkup", func(t *testing.T) {
		t.Run("secrets_empty_placeholder_set", TestCheckupSecretLevels)
		t.Run("wired_boolean_off_warn_fixable", TestCheckupWiredBooleanItems)
		t.Run("csp_mode_report_only_suggests_enforce", TestCheckupCSPMode)
		t.Run("crypto_secret_empty_risk", TestCheckupCryptoSecret)
		t.Run("fix_unknown_action_rejected", TestCheckupFixUnknownAction)
		t.Run("fix_only_changes_submitted_field", TestCheckupFixOnlySubmittedField)
		t.Run("fix_alias_and_already_set_noop", TestCheckupFixAliasAndNoop)
	})
	t.Run("integrity", func(t *testing.T) {
		t.Run("trigger_manifest_missing_rejected", TestIntegrityTriggerManifestMissing)
		t.Run("trigger_storage_unreachable_rejected", TestIntegrityTriggerStorageUnreachable)
		t.Run("trigger_enqueues_and_result_visible", TestIntegrityTriggerEnqueues)
		t.Run("trigger_already_running_rejected", TestIntegrityTriggerAlreadyRunning)
		t.Run("trigger_enqueue_failure_fails_closed", TestIntegrityTriggerEnqueueFailure)
		t.Run("compare_manifest_three_categories", TestCompareManifest)
		t.Run("complete_marks_done_and_counts", TestIntegrityComplete)
		t.Run("latest_never_scanned", TestIntegrityLatestNeverScanned)
	})
	t.Run("malware", func(t *testing.T) {
		t.Run("trigger_enqueues_and_result_visible", TestMalwareTriggerEnqueues)
		t.Run("trigger_already_running_rejected", TestMalwareTriggerAlreadyRunning)
		t.Run("trigger_enqueue_failure_fails_closed", TestMalwareTriggerEnqueueFailure)
		t.Run("complete_computes_fingerprint", TestMalwareComplete)
		t.Run("claim_idempotent", TestMalwareClaimIdempotent)
		t.Run("matches_case_insensitive", TestMalwareMatches)
		t.Run("mask_hit_never_leaks_payload", TestMalwareMaskHit)
	})
}
