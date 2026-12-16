package upload

import "testing"

// TestD16 is the D16 domain entry for the upload slice (UploadService /
// PresignService / RemoteUploadService). It aggregates the acceptance
// assertions under the project's domain test name so
// `go test -run '^TestD16$'` runs real cases (no zero-test pass).
func TestD16(t *testing.T) {
	t.Run("upload_store_validation_and_recoding", func(t *testing.T) {
		TestStoreImageRecodesAndWritesLedger(t)
		TestStoreRejectsUnknownType(t)
		TestStoreRejectsForbiddenExt(t)
		TestStoreRejectsTooLarge(t)
		TestStoreRejectsMimeMismatch(t)
		TestStoreOpaqueRejectsScriptSignature(t)
		TestStoreOpaqueRejectsActiveContent(t)
		TestStoreOpaqueWritesLedger(t)
		TestStoreRemoteImageSkipsClaimedExt(t)
		TestStoreRemoteImageRejectsNonImage(t)
	})
	t.Run("presign_gate_and_validation", func(t *testing.T) {
		TestPresignDisabledByDefault(t)
		TestPresignRejectsImageType(t)
		TestPresignRejectsForbiddenExt(t)
		TestPresignRejectsTooLarge(t)
		TestPresignRejectsDangerousContentType(t)
		TestPresignSuccess(t)
		TestPresignUnavailableSignerFailsClosed(t)
	})
	t.Run("remote_fetch_ssrf_blocked_writes_nothing", func(t *testing.T) {
		TestFetchRemoteBlockedURLWritesNothing(t)
	})
	t.Run("remote_fetch_success_and_over_limit", func(t *testing.T) {
		TestFetchRemoteHTTPSuccess(t)
		TestFetchRemoteTooLarge(t)
		TestClassifySourceErrRealClient(t)
	})
}
