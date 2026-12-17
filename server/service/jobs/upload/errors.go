// Package upload implements the D16 通用上传 slice: the three v11 upload
// services behind POST /admin/uploads (UploadService), /admin/uploads/presign
// (PresignService) and /admin/uploads/fetch-remote (RemoteUploadService).
//
// It mirrors v11 app/common/service/upload/UploadService.php,
// PresignService.php and RemoteUploadService.php:
//
//   - UploadService: extension whitelist + size cap + finfo-equivalent MIME
//     sniff + (image) recode + annex ledger write. Non-image types additionally
//     pass the dangerous-MIME blacklist and the active-content / script-signature
//     scans (issue #708 / #1092).
//   - PresignService: client-declared presign for subtitle/attachment/media,
//     gated behind config.upload.presign_enabled (default off), 5-minute fixed
//     expiry, content-type hardening by extension.
//   - RemoteUploadService: editor-pasted remote image fetch composed from the
//     SSRF-guarded SafeHTTPClient (server/service/collect/source) plus
//     UploadService.StoreRemoteImage — one landing path, no second
//     validation implementation.
//
// The package is self-contained and side-effect free. Persistence (the `annex`
// table) and object storage (the isolated bucket) are reached through the
// existing annex service (server/service/jobs/annex); the SSRF guard is the
// source package's SafeHTTPClient wrapped to expose this package's sentinels.
// Tests run against in-memory stores and synthetic responses only; no database,
// network, bucket or real data is involved.
package upload

import "errors"

// Machine codes carried by this package's errors, mirroring the v11 ErrorCode
// strings so the HTTP adapter maps them 1:1 (upload_presign_disabled → 403, the
// rest → 422). The GIF/WebP animation-specific codes (upload_gif_too_complex,
// upload_gif_animation_invalid, upload_webp_too_complex,
// upload_webp_animation_invalid) are intentionally not emitted by this slice:
// they require the animated-frame limits of ImageRecoder, which are left to the
// integrator; every recode failure here maps to upload_image_recode_failed.
const (
	CodeTypeInvalid       = "upload_type_invalid"
	CodeExtForbidden      = "upload_ext_forbidden"
	CodeMimeMismatch      = "upload_mime_mismatch"
	CodeImageRecodeFailed = "upload_image_recode_failed"
	CodeTooLarge          = "upload_too_large"
	CodePresignDisabled   = "upload_presign_disabled"
	CodeRemoteBlocked     = "upload_remote_blocked"
	CodeRemoteFetchFailed = "upload_remote_fetch_failed"
)

// Sentinel errors. They are returned directly (unwrapped where possible) so
// callers can use errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrTypeInvalid       = errors.New("upload: upload_type_invalid")
	ErrExtForbidden      = errors.New("upload: upload_ext_forbidden")
	ErrMimeMismatch      = errors.New("upload: upload_mime_mismatch")
	ErrImageRecodeFailed = errors.New("upload: upload_image_recode_failed")
	ErrTooLarge          = errors.New("upload: upload_too_large")
	ErrPresignDisabled   = errors.New("upload: upload_presign_disabled")
	ErrRemoteBlocked     = errors.New("upload: upload_remote_blocked")
	ErrRemoteFetchFailed = errors.New("upload: upload_remote_fetch_failed")
	// ErrPresignerUnavailable is returned by Presign when the presigned-URL
	// signer is not wired (missing dependency). It maps to a 500
	// (internal_error) at the HTTP adapter, never to a success response.
	ErrPresignerUnavailable = errors.New("upload: presigner not wired (missing dependency)")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrTypeInvalid):
		return CodeTypeInvalid
	case errors.Is(err, ErrExtForbidden):
		return CodeExtForbidden
	case errors.Is(err, ErrMimeMismatch):
		return CodeMimeMismatch
	case errors.Is(err, ErrImageRecodeFailed):
		return CodeImageRecodeFailed
	case errors.Is(err, ErrTooLarge):
		return CodeTooLarge
	case errors.Is(err, ErrPresignDisabled):
		return CodePresignDisabled
	case errors.Is(err, ErrRemoteBlocked):
		return CodeRemoteBlocked
	case errors.Is(err, ErrRemoteFetchFailed):
		return CodeRemoteFetchFailed
	default:
		return ""
	}
}
