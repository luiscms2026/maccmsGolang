// Package playfailadmin implements the D02 后台「播放失败反馈」管理 slice:
// the admin-side CRUD over the `vod_play_fail` cumulative stats table —
// List (分页/筛选), UpdateStatus (0未处理↔1已处理), Cleanup (只删已处理超龄
// 行), ClearAll (清空全表) and BatchDelete (按 ids 删除) — mirroring v11
// PlayFailAdminService (app/common/service/playfail/PlayFailAdminService.php)
// and the admin controller (app/admin/controller/PlayFail.php index/updateStatus/
// cleanup/destroy/clear), which the routediff inventory maps to:
//
//	GET    /admin/play-fails           PlayFail/index        playfail.read
//	PUT    /admin/play-fails/:id/status PlayFail/updateStatus playfail.update
//	POST   /admin/play-fails/cleanup    PlayFail/cleanup      playfail.update
//	DELETE /admin/play-fails            PlayFail/destroy      playfail.update
//	POST   /admin/play-fails/clear      PlayFail/clear        playfail.update
//
// The report write path (POST /api/play-fails and the deprecated
// POST /api/vods/{id}/play-fail) lives in service/vod/playfail +
// service/vod/playfailreport and is not touched here; this slice only manages
// the rows those entries produce. The count columns (fail_count/switch_count)
// are read-only — the async VodPlayFailFlusher/CounterBuffer owns them, so
// UpdateStatus and the cleanups never modify them (only `status` may change).
//
// The `status` column (0未处理/1已处理) is the later
// 20260918001101_add_status_to_link_and_vod_play_fail.php ALTER merged into the
// create DDL in service/schema/vod/vod.go (the `vod_play_fail` CREATE TABLE
// already carries `status TINYINT UNSIGNED NOT NULL DEFAULT 0` + `idx_status`).
// This package only binds the GORM model over that column shape; it owns no
// schema.
//
// Persistence is expressed through the Store interface (see store.go); the
// production GORM adapter lives in gorm_store.go and MemoryStore backs tests and
// local dev. Authorization is expressed through the Authorizer interface —
// List needs playfail.read, every mutation needs playfail.update — and a nil
// authorizer fails closed (403), mirroring the notify/adminunread slice.
//
// Out of scope for this slice (left to the integrator's serial wiring, recorded
// here so nothing is silently claimed):
//
//   - the HTTP route registration and the Casbin registration of the
//     playfail.read / playfail.update permission points into
//     permissions.DefaultCatalog() (the catalog currently carries no playfail
//     points, so the 403 wire-up is a wiring concern, not this slice);
//   - the per-row `vod_link` admin link enrichment (v11 VodAdminLinks), which
//     needs the D05 UrlRuleService + InstallDir — the model keeps the redundant
//     `vod_name` snapshot but does not fabricate a link;
//   - the issue #2054 filter-batch service (preview/batch/batchSelected/
//     batchTasks over content_batch_task) — a separate slice that reuses
//     PlayFailFilter but is not this task;
//   - the exact wire-level strict-uint body-shape checks (the JSON decode of
//     `status`/`ids` rejecting "01"/1.5/1e3) which the HTTP adapter performs
//     before calling the typed service methods; this slice enforces the
//     semantic range (status ∈ {0,1}, ids non-empty ≤1000 positive).
package playfailadmin

import (
	"errors"
)

// Machine codes carried by this package's errors, matching v11 ErrorCode strings
// so the HTTP adapter maps them 1:1 to status responses.
const (
	// CodeValidationFailed is 422 (v11 ErrorCode::ValidationFailed).
	CodeValidationFailed = "validation_failed"
	// CodeNotFound is 404 (v11 ErrorCode::NotFound): the status update targeted
	// a missing row.
	CodeNotFound = "not_found"
	// CodeForbidden is 403 (v11 ErrorCode::Forbidden): the admin lacks the
	// endpoint's permission point.
	CodeForbidden = "forbidden"
)

// Sentinel errors, returned directly (unwrapped) so callers use errors.Is.
var (
	ErrValidationFailed = errors.New("vod/playfailadmin: validation_failed")
	ErrNotFound         = errors.New("vod/playfailadmin: not_found")
	ErrForbidden        = errors.New("vod/playfailadmin: forbidden")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's sentinels. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (422/404/403), or 0 when err
// is not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return 422
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrForbidden):
		return 403
	default:
		return 0
	}
}

// Permission is an admin permission point (v11 AdminPermission). The service
// consults the Authorizer with one of these before touching the store.
type Permission string

// The two permission points behind the five endpoints (v11
// app/admin/route/route.php:483-494).
const (
	// PermRead authorizes GET /admin/play-fails (List).
	PermRead Permission = "playfail.read"
	// PermUpdate authorizes status/cleanup/delete/clear (every mutation).
	PermUpdate Permission = "playfail.update"
)

// The two status values the status column may carry (v11 0未处理/1已处理).
const (
	// StatusUnhandled is 0未处理.
	StatusUnhandled uint8 = 0
	// StatusHandled is 1已处理.
	StatusHandled uint8 = 1
)

// Batch limits, mirroring v11 PlayFailAdminService.
const (
	// CleanupLimit is the maximum candidate rows one cleanup call processes
	// (v11 CLEANUP_LIMIT): overage is left for a later call.
	CleanupLimit = 5000
	// ClearBatch is the per-batch row count ClearAll deletes (v11 CLEAR_BATCH).
	ClearBatch = 2000
	// BatchDeleteMax is the maximum ids one deleteByIds call accepts (v11).
	BatchDeleteMax = 1000
)

// TimeLayout is the v11 datetime literal shape (date('Y-m-d H:i:s')) used for
// first_fail_at / last_fail_at values on the store boundary. It is fixed-width,
// so lexicographic string comparison equals chronological order.
const TimeLayout = "2006-01-02 15:04:05"

// CleanupReason values for the per-item failed entries Cleanup returns.
const (
	// CleanupReasonStatusChanged: the conditional DELETE matched 0 rows because
	// the status was flipped back to 0 between the candidate SELECT and the
	// DELETE (the v11 TOCTOU guard).
	CleanupReasonStatusChanged = "status_changed"
	// CleanupReasonError: an unexpected per-row error; the row is skipped and
	// the batch continues (v11 per-item fault isolation).
	CleanupReasonError = "error"
)
