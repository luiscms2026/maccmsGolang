// Package accesslog implements the D15「访问日志与审计」read/delete slices of
// the ops domain: the three admin log-list endpoints
//
//	GET    /admin/access-logs       access_log.read   (AccessLogService)
//	GET    /admin/user-access-logs  security.read     (UserAccessLogService)
//	DELETE /admin/user-access-logs  security.update   (UserAccessLogService)
//	GET    /admin/visits            visit.read        (VisitService)
//	DELETE /admin/visits            visit.delete      (VisitService)
//
// mirrored from v11 AccessLogService (app/common/service/AccessLogService.php),
// UserAccessLogAdminService (app/common/service/security/UserAccessLogAdminService.php)
// and VisitAdminService (app/common/service/VisitAdminService.php).
//
// # access_log is read-only
//
// `access_log` is a sampled, append-only PV-level log (v11 取舍 7: admin
// requests are recorded in full, front-end requests are sampled). Like the
// admin audit log, a log that an admin account can rewrite or delete is no
// longer trustworthy, so the v11 controller deliberately ships **no**
// update/delete endpoint — and this slice mirrors that at the type level:
// Store exposes ListAccessLogs and nothing else, so there is no write path to
// accidentally wire. `user_access_log` and `visit` are risk/visit logs that DO
// support physical delete (v11 issue #272 BatchDeleteTarget / issue #699).
//
// # Authorization (fail closed)
//
// Every service method checks the endpoint's permission point through the
// Authorizer boundary BEFORE any Store access. A nil authorizer, or an
// authorizer whose Assert returns a non-nil error (denial, or a broken
// permission lookup), is treated as a deny and mapped to ErrForbidden (403).
// This is the default-deny boundary that makes "无权限 403、游客/越权不读不删
// 他人日志" hold at the slice level: a denied request never reaches the store,
// so it can neither read another user's risk-log rows nor delete visit rows.
// The 401 (未登录/游客) judgement belongs to the auth middleware in front of
// the endpoint, not here; the wiring phase mounts that middleware and injects
// the real Casbin Authorizer.
//
// # Store / MemoryStore / GormStore
//
// Persistence is expressed through the Store interface. GormStore adapts it to
// the v11 `access_log`, `user_access_log` and `visit` tables with raw SQL (the
// tables are created by migrations, not here); MemoryStore backs tests. The
// services hold no database handle and only reason about the query/filter and
// permission rules, so the slice stays dependency-free.
//
// # Permission mapping
//
// The v11 permission points are encoded as Permission constants and the
// Operation.Permission mapping below. Registering them in the
// permissions.Catalog and enforcing them in the AdminPermission middleware is
// the wiring phase's job and is out of scope here — this package only declares
// the mapping and the Authorizer contract so the integrator wires each
// endpoint to the correct point.
//
// # Out of scope (left to the integrator)
//
//   - HTTP routing/adapters (query-string and body decoding is in decode.go,
//     but mounting the gin handlers and enforcing Casbin is not).
//   - permission-point registration in permissions.Catalog and the GVA menus.
//   - migration/table registration (ensure_tables.go / gorm_biz.go).
//   - the write paths of these tables (AccessLogSampler/BufferFlushService for
//     access_log; the risk-log and visit writers).
//   - access-log:prune / user-access-log:prune retention jobs.
package accesslog

import (
	"context"
	"errors"
	"fmt"
)

// Permission is an admin permission point required by one of the endpoints
// this slice backs (v11 auth points from app/admin/route/route.php, mapped to
// GVA Casbin policies by the 01 admin domain). The service methods check one of
// these through the Authorizer before touching the store.
type Permission string

// The permission points for the endpoints this slice backs. They are the
// single source of truth the wiring phase turns into permissions.Catalog
// entries and Casbin grants. Note UserAccessLogService.Delete uses
// security.update (v11 route.php:1655) — the task text lists only four points
// but the delete endpoint is gated on security.update, which this package
// reproduces 1:1.
const (
	// PermAccessLogRead gates GET /admin/access-logs (sampled access-log list).
	PermAccessLogRead Permission = "access_log.read"
	// PermUserAccessLogRead gates GET /admin/user-access-logs (risk-log list).
	PermUserAccessLogRead Permission = "security.read"
	// PermUserAccessLogDelete gates DELETE /admin/user-access-logs (risk-log delete).
	PermUserAccessLogDelete Permission = "security.update"
	// PermVisitRead gates GET /admin/visits (visit list).
	PermVisitRead Permission = "visit.read"
	// PermVisitDelete gates DELETE /admin/visits (visit delete).
	PermVisitDelete Permission = "visit.delete"
)

// Authorizer is the authorization boundary for these admin endpoints. The
// service consults it BEFORE any Store access: each List/Delete checks its
// permission point first, so a request without the permission never reads (or
// deletes) a sensitive log row.
//
// Assert returns nil to grant the permission, or a non-nil error to deny it.
// The integrator wires the real admin permission lookup (GVA Casbin / v11
// AdminPermission); tests use a deterministic stub. The service treats every
// non-nil result — including an authorizer that errors out — as a deny, so a
// broken permission lookup fails closed (403), never open.
type Authorizer interface {
	Assert(ctx context.Context, perm Permission) error
}

// Operation identifies one admin endpoint this slice backs. It binds each
// operation to the v11 permission point so the wiring phase can register the
// Casbin policies without re-deriving the mapping from the PHP routes.
type Operation int

const (
	// OpAccessLogList is GET /admin/access-logs (read-only; no delete exists).
	OpAccessLogList Operation = iota
	// OpUserAccessLogList is GET /admin/user-access-logs.
	OpUserAccessLogList
	// OpUserAccessLogDelete is DELETE /admin/user-access-logs.
	OpUserAccessLogDelete
	// OpVisitList is GET /admin/visits.
	OpVisitList
	// OpVisitDelete is DELETE /admin/visits.
	OpVisitDelete
)

// Permission returns the v11 permission point required for op, or "" for an
// unknown operation.
func (op Operation) Permission() Permission {
	switch op {
	case OpAccessLogList:
		return PermAccessLogRead
	case OpUserAccessLogList:
		return PermUserAccessLogRead
	case OpUserAccessLogDelete:
		return PermUserAccessLogDelete
	case OpVisitList:
		return PermVisitRead
	case OpVisitDelete:
		return PermVisitDelete
	default:
		return ""
	}
}

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422/403 responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeForbidden        = "forbidden"
)

var (
	// ErrValidationFailed is the base sentinel for every 422 rejection. The
	// more specific sentinels wrap it so tests can assert a precise rule via
	// errors.Is while Code still collapses to validation_failed.
	ErrValidationFailed = errors.New("accesslog: validation_failed")
	// ErrForbidden is the 403 sentinel returned when the acting principal
	// lacks the required permission point (or the authorizer is nil/broken).
	// It is returned before any Store access.
	ErrForbidden = errors.New("accesslog: forbidden")
)

// Specific validation sentinels (all wrap ErrValidationFailed).
var (
	// ErrUnknownKey reports a query key outside the endpoint whitelist
	// (v11 array_diff_key).
	ErrUnknownKey = wrapValidation("query key outside whitelist")
	// ErrBadPage reports page < 1.
	ErrBadPage = wrapValidation("page must be >= 1")
	// ErrBadPerPage reports per_page outside the endpoint's [1, max] range.
	ErrBadPerPage = wrapValidation("per_page out of range")
	// ErrBadMethod reports an access-log method longer than 10 bytes.
	ErrBadMethod = wrapValidation("method exceeds 10 bytes")
	// ErrBadStatusCode reports an access-log status_code outside 100..599.
	ErrBadStatusCode = wrapValidation("status_code must be 100..599")
	// ErrBadIsAdmin reports an access-log is_admin that is not 0 or 1.
	ErrBadIsAdmin = wrapValidation("is_admin must be 0 or 1")
	// ErrBadRange reports access-log from/to not paired, malformed, reversed or
	// spanning more than 7 days (v11 AccessLogService::adminList).
	ErrBadRange = wrapValidation("from/to must be paired and within 7 days")
	// ErrBadUserID reports a user_id that is not a non-negative integer.
	ErrBadUserID = wrapValidation("user_id must be a non-negative integer")
	// ErrBadAction reports a user-access-log action outside the whitelist.
	ErrBadAction = wrapValidation("action not in whitelist")
	// ErrBadAnonymized reports an anonymized that is not 0 or 1.
	ErrBadAnonymized = wrapValidation("anonymized must be 0 or 1")
	// ErrBadDays reports a visit days outside 0..36500.
	ErrBadDays = wrapValidation("days must be 0..36500")
	// ErrBadReferer reports a visit referer longer than 255 bytes.
	ErrBadReferer = wrapValidation("referer exceeds 255 bytes")
	// ErrDeleteNotObject reports a delete body that is not a JSON object.
	ErrDeleteNotObject = wrapValidation("delete body must be a JSON object")
	// ErrDeleteKeys reports a delete body with neither/ both of ids/all.
	ErrDeleteKeys = wrapValidation("delete requires exactly one of ids/all")
	// ErrDeleteAll reports an all value that is not boolean true.
	ErrDeleteAll = wrapValidation("all must be true")
	// ErrDeleteIDs reports an ids value that is not a 1..1000 list of positive
	// integers.
	ErrDeleteIDs = wrapValidation("ids must be a 1..1000 list of positive integers")
)

func wrapValidation(msg string) error {
	return fmt.Errorf("accesslog: %s: %w", msg, ErrValidationFailed)
}

// Code returns the v11 machine code for err ("validation_failed" or
// "forbidden"), or "" when err is not one of this package's known errors. It
// is the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (403/422), or 0 when err is
// not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrForbidden):
		return 403
	case errors.Is(err, ErrValidationFailed):
		return 422
	default:
		return 0
	}
}

// Page is the v11 ApiResponse::paginated shape: the items of one page plus the
// total row count and the page/per_page echo.
type Page[T any] struct {
	Items   []T
	Total   int
	Page    int
	PerPage int
}

// AccessLogRow is one formatted access_log row (v11 AccessLogService::formatRow).
type AccessLogRow struct {
	ID         int64  // access_log.id
	Method     string // HTTP method
	Path       string // request path (no query string)
	StatusCode int    // response HTTP status code
	IP         string // client IP, already IpTruncator-truncated
	IsAdmin    bool   // path hit the admin/ prefix (取舍 7: recorded in full)
	CreatedAt  string // flush time; "" when the column is NULL
}

// UserAccessLogRow is one formatted user_access_log row (v11
// UserAccessLogAdminService::list). IsBanned and IPBlockID are enriched by the
// service from the ActiveBlockIDs hook (v11 issue #699: one query per page).
type UserAccessLogRow struct {
	ID         int64   // user_access_log.id
	UserID     int64   // 0 = not logged in
	UserName   string  // account name used for the login/failed attempt
	Action     string  // login/login_fail/register/play/down/fav/want/buy/api_token/comment
	Mid        int     // content module id
	Rid        int     // content id
	IP         string  // source IP (anonymized to /24 when anonymized)
	UA         string  // raw User-Agent (empty when anonymized)
	Anonymized int     // 0/1
	CreatedAt  *string // nil when the column is NULL
	IsBanned   bool    // enriched: the row's IP has an active ip_block
	IPBlockID  *int64  // enriched: the active ip_block id, nil when not banned
}

// VisitRow is one formatted visit row (v11 VisitAdminService::list). VisitMid
// is derived by the service: 6 for a member, 11 for a guest (v10 listData).
type VisitRow struct {
	ID        int64  // visit.id
	UserID    int64  // 0 = guest
	IP        string // source IP (IPv4/IPv6)
	Referer   string // v10 visit_ly
	CreatedAt string // visit time; "" when the column is NULL
	VisitMid  int    // 6 member / 11 guest
}
