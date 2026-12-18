// Package adminunread implements the D12 后台顶栏未读提醒 slice: the
// per-admin unread counts (Counts, mirrors the contract for
// GET /admin/unread) and the per-category mark-read cursor advance (MarkRead,
// mirrors the contract for POST /admin/unread/read), following v11
// AdminUnreadService (app/common/service/admin/AdminUnreadService.php) and the
// controller (app/admin/controller/Unread.php:29 index(), :39 read())
// together with the `admin_unread_cursor` table contract
// (database/migrations/20261101163901_create_admin_unread_cursor_table.php).
//
// Core facts reproduced from v11:
//
//   - Four categories, in fixed order (AdminUnreadService::KINDS): `comment`
//     (`comment` table), `gbook` (`gbook` where rid=0, 普通留言), `report`
//     (`gbook` where rid>0, 视频报错) and `playfail` (`vod_play_fail`). The
//     first three are primary-key kinds — unread = id > the admin's read
//     cursor (last_id). `playfail` is the exception: `vod_play_fail` is a
//     cumulative stats table where the same line failing again only UPSERTs
//     one row (primary key does not grow), so unread is judged by
//     `last_fail_at > last_read_at` instead.
//   - The read cursor lives in `admin_unread_cursor` (one row per admin per
//     kind, composite PK (admin_id, kind)), replacing v10's local JSON file so
//     the cluster stays stateless. On the first query of a kind a cursor is
//     created: primary-key kinds seed last_id to "max(id) where created_at <
//     7 days ago", playfail seeds last_read_at to 7 days ago — matching v10's
//     "only surface the last week" behaviour (FIRST_RUN_WINDOW=604800).
//   - Permission only decides which categories the admin can see. The endpoint
//     itself is callable by every logged-in admin (v10 index/unread):
//     `comment` needs comment.read, `gbook` and `report` both need gbook.read,
//     `playfail` needs playfail.read. Counts silently omits categories the
//     admin cannot see; MarkRead rejects a category the admin cannot see with
//     forbidden (403).
//   - MarkRead is monotonic: primary-key kinds advance last_id to
//     max(old cursor, current max id) and playfail advances last_read_at to
//     GREATEST(old, now), so a late or replayed request never rolls the cursor
//     backwards. It returns the fresh counts, same shape as Counts.
//
// Request-shape semantics folded into MarkRead for self-containment: v11 does
// the body-shape and kind-enum check in the controller
// (Unread.php:42 `!in_array(kind, KINDS)` → ValidationFailed) before calling
// the service; this slice moves that check into MarkRead so the slice is
// defensive and unit-testable on its own, and it returns the exact machine
// code the controller would have (validation_failed, 422). NOTE this differs
// from the N127 task-card phrasing, which collapsed the two checks into "否则
// 403"; the authoritative contract (openapi.yaml /admin/unread/read: request
// schema kind enum → 422; no permission → 403) and the V15009 trace
// ("200,401,403,422") both keep kind-not-in-KINDS as 422, not 403, and this
// slice follows v11.
//
// The package is self-contained: persistence is expressed through the Store
// interface (admin_unread_cursor + the three data sources) and authorization
// through the Authorizer interface, so a later GORM + Casbin adapter can plug
// the real tables and the real permission lookup without editing this package.
// Tests run against in-memory doubles with synthetic values only; no database,
// cache, network or real data is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// route registration (GET /admin/unread, POST /admin/unread/read), the AdminAuth
// 401 mapping, the index "no query params" 422 check (a controller concern on
// GET /admin/unread), the exact body-shape validation of POST /admin/unread/read
// (only `{kind}`, no extra keys), and the GORM/Casbin production adapters.
package adminunread

import (
	"errors"
	"time"
)

// The four unread categories, in v11 AdminUnreadService::KINDS order.
const (
	// KindComment is the `comment` table (permission comment.read).
	KindComment = "comment"
	// KindGbook is `gbook` where rid=0 (普通留言, permission gbook.read).
	KindGbook = "gbook"
	// KindReport is `gbook` where rid>0 (视频报错, permission gbook.read).
	KindReport = "report"
	// KindPlayFail is the `vod_play_fail` cumulative stats table (permission
	// playfail.read), judged by last_fail_at > last_read_at.
	KindPlayFail = "playfail"
)

// KINDS is the fixed category order, mirroring v11 AdminUnreadService::KINDS
// (a list, not a set — Counts iterates it to preserve the stable response
// order). It is exported as a value so tests and callers can assert the exact
// membership the contract names; treat it as read-only and never append to or
// reassign it (the service and MemoryStore iterate it directly).
var KINDS = []string{KindComment, KindGbook, KindReport, KindPlayFail}

// FirstRunWindow is the v11 FIRST_RUN_WINDOW (604800 seconds = 7 days): the
// first touch of a category only surfaces rows no older than this window.
const FirstRunWindow = 7 * 24 * time.Hour

// TimeLayout is the datetime format the store boundary uses for last_read_at /
// last_fail_at / created_at (v11 date('Y-m-d H:i:s')). It is fixed-width and
// sorts lexicographically, so string comparison is order-correct.
const TimeLayout = "2006-01-02 15:04:05"

// Permission is a category permission point (v11 AdminPermission). MarkRead
// checks one of these before touching the store.
type Permission string

// The three permission points behind the four categories (gbook and report
// share gbook.read, exactly as v11 AdminUnreadService::PERMISSIONS).
const (
	// PermCommentRead authorizes the comment category.
	PermCommentRead Permission = "comment.read"
	// PermGbookRead authorizes both the gbook and report categories.
	PermGbookRead Permission = "gbook.read"
	// PermPlayFailRead authorizes the playfail category.
	PermPlayFailRead Permission = "playfail.read"
)

// Machine codes carried by this package's errors, matching the v11 ErrorCode
// strings so the HTTP adapter maps them 1:1.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): a MarkRead kind
	// outside KINDS.
	CodeValidationFailed = "validation_failed"
	// CodeForbidden mirrors v11 forbidden (403): the admin lacks the category's
	// permission point.
	CodeForbidden = "forbidden"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrValidationFailed corresponds to v11 validation_failed (422): the kind
	// argument is not one of KINDS. In v11 the controller raises it; this slice
	// folds the same check into MarkRead.
	ErrValidationFailed = errors.New("notify/adminunread: validation_failed")
	// ErrForbidden corresponds to v11 forbidden (403): the admin lacks the
	// category's permission point. It is returned before any sensitive Store
	// read or write.
	ErrForbidden = errors.New("notify/adminunread: forbidden")
)

// Code returns the v11 machine code for err ("validation_failed"/"forbidden"),
// or "" when err is not one of this package's sentinels. It is the cheap
// assertion hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (422/403), or 0 when err is
// not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return 422
	case errors.Is(err, ErrForbidden):
		return 403
	default:
		return 0
	}
}

// isKind reports whether kind is one of KINDS (v11 in_array strict).
func isKind(kind string) bool {
	for _, k := range KINDS {
		if kind == k {
			return true
		}
	}
	return false
}

// kindPermission maps a category to its permission point (v11
// AdminUnreadService::PERMISSIONS). Callers must have validated the kind first.
func kindPermission(kind string) Permission {
	switch kind {
	case KindComment:
		return PermCommentRead
	case KindGbook, KindReport:
		return PermGbookRead
	case KindPlayFail:
		return PermPlayFailRead
	default:
		return ""
	}
}

// isPrimaryKind reports whether the category is judged by id > last_id (the
// three primary-key kinds) rather than the playfail time comparison.
func isPrimaryKind(kind string) bool {
	switch kind {
	case KindComment, KindGbook, KindReport:
		return true
	default:
		return false
	}
}

// Cursor is one `admin_unread_cursor` row. For primary-key kinds only LastID is
// meaningful (unread = id > LastID); for playfail only LastReadAt is meaningful
// (unread = last_fail_at > LastReadAt).
type Cursor struct {
	AdminID int64
	Kind    string
	// LastID is the highest data-source primary key the admin has read past
	// (comment/gbook/report). 0 until first touch.
	LastID int64
	// LastReadAt is the read watermark in TimeLayout (playfail). Empty means the
	// row has no watermark yet; the service falls back to FirstRunWindow ago.
	LastReadAt string
}

// Result is the Counts/MarkRead return shape, mirroring v11
// {counts: map<kind,int>, total: int}. The controller renders Counts as a JSON
// object so an empty map encodes as {} (not []).
type Result struct {
	// Counts maps each category the admin can see to its unread count, in KINDS
	// order when iterated over KINDS.
	Counts map[string]int
	// Total is the sum of every count in Counts.
	Total int
}
