package annextool

import "testing"

// TestD16 is the D16 domain entry for the annex-tools slice. It aggregates the
// acceptance assertions under the project's domain test name so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("batch_delete_reference_guard_and_force", func(t *testing.T) {
		TestBatchDeleteUnreferencedDeletesObjectAndRow(t)
		TestBatchDeleteRealReferenceRefusedWithoutForce(t)
		TestBatchDeleteForceDeletesReferenced(t)
		TestBatchDeleteLegacyUploadNeedsNoForce(t)
		TestBatchDeleteByPathAndNotFoundEcho(t)
		TestBatchDeleteDedupesIDs(t)
	})
	t.Run("verify_preview_read_only_execute_race_and_guards", func(t *testing.T) {
		TestVerifyPreviewListsMissingAndIsReadOnly(t)
		TestVerifyExecuteDeletesStillMissingSkipsRestored(t)
		TestVerifyExecuteFingerprintStale(t)
		TestVerifyExecutePreviewNotDone(t)
		TestToolGlobalSingleFlight(t)
		TestToolStorageUnreachable(t)
		TestExecuteStreamsByIDCursor(t)
	})
	t.Run("init_scan_preview_and_execute", func(t *testing.T) {
		TestInitPreviewAndExecute(t)
		TestInitPreviewDedupesExistingAndSeen(t)
		TestInitExecuteSwallowsMimeFailure(t)
		TestScanPreviewAndExecute(t)
	})
	t.Run("image_localize_fetch_annex_and_switch", func(t *testing.T) {
		TestLocalizePicSuccess(t)
		TestLocalizePicFetchFailureNoPartial(t)
		TestLocalizeContentReplacesImgSrcs(t)
		TestLocalizeContentMixedSuccessFailure(t)
		TestLocalizeFieldSwitchConditional(t)
		TestLocalizeAlreadyRunning(t)
		TestLocalizeMidNotSupported(t)
	})
	t.Run("browse_upload_trees", func(t *testing.T) {
		TestBrowseRoots(t)
		TestBrowseListsDirsFiles(t)
		TestBrowseTruncates(t)
		TestBrowseInvalidPath(t)
	})
}
