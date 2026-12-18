// Package ledgeradmin implements the D18 「积分台账后台」 read/delete service
// slice behind the two admin ledger endpoints
//
//	GET    /admin/points/ledger  Points::index   points.read   (AdminLedger)
//	DELETE /admin/points/ledger  Points::destroy points.delete (AdminDeleteLedger)
//
// mirrored from v11 app/admin/controller/Points.php:94-124 and
// PointsLedgerService::adminLedger / adminDeleteLedger
// (app/common/service/points/PointsLedgerService.php:487,467) together with
// BatchDeleteTarget (app/common/util/BatchDeleteTarget.php).
//
// # What this slice owns
//
//   - AdminLedger: the read-only global ledger list, filtered by the optional
//     user_id / biz_type / commission_level / start_date / end_date keys and
//     paginated with page/per_page, ordered id desc, returning the v11
//     {items, total, page, per_page} shape (the same shape ledger.List
//     returns). commission_level narrows to invite_commission rows whose
//     level (1/2/3) matches, and each returned item carries its level
//     (nil for non-commission rows), mirroring v11 InviteCommissionService::
//     whereCommissionLevel / commissionLevelOf.
//   - AdminDeleteLedger: the physical batch delete of points_log rows, taking
//     exactly one of `{ids: [1..1000 positive ints]}` or `{all: true}`. It
//     deletes ledger rows ONLY and never touches user.points / points_froze
//     (v11 Points.php:118-124 「流水删除只删行不改余额」), returning the
//     number of rows actually deleted (absent ids are silently skipped).
//
// # Reuse of the ledger package
//
// The backend manual adjustment is NOT re-implemented here: it is already
// ledger.Service.AdminAdjust (service/points/ledger/service.go:181, the
// POST /admin/users/:id/points/adjust endpoint, permission point
// points.update). This slice only adds the two methods the ledger package
// deliberately left out (the ledger package exposes Balance/List/AdminAdjust
// but no adminLedger/adminDeleteLedger), and reuses the ledger.List result
// shape for its own page type.
//
// # Authorization (fail closed)
//
// AdminLedger checks points.read and AdminDeleteLedger checks points.delete
// through the Authorizer boundary BEFORE any Store access. A nil authorizer,
// or an authorizer whose Assert returns a non-nil error (denial, or a broken
// permission lookup), is treated as a deny and mapped to ErrForbidden (403).
// The 401 (未登录/游客) judgement belongs to the auth middleware in front of
// the endpoint, not here; the wiring phase mounts that middleware and injects
// the real Casbin Authorizer.
//
// # Query / body decoding
//
// decode.go owns the v11 controller's "校验形状 → array_diff_key" split:
// DecodeAdminLedgerQuery enforces the single-field shape rules plus the
// unknown-key rejection (ErrUnknownKey → 422), leaving the cross-field date
// range rule (start_date/end_date pairing, Y-m-d parse, not inverted) to the
// service. DecodeDeleteTarget enforces the BatchDeleteTarget::parse shape.
//
// # Permission mapping
//
// The v11 permission points are declared as constants and their full
// name→actions mapping is exposed by PermissionPoints() so the wiring phase
// can register them into permissions.DefaultCatalog() with a single append.
// This package never mutates the shared permission catalog, menus, routes or
// the DefaultCatalog seed — registering those points (and the Casbin binding
// behind the 401/403 responses) is the integrator's wiring-phase job.
//
// # Out of scope (left to the integrator)
//
//   - HTTP routing/adapters (mounting the gin handlers, bearer auth, the
//     401/403/404/422 envelope).
//   - permission-point registration in permissions.Catalog and the GVA menus.
//   - migration/table registration (ensure_tables.go / gorm_biz.go).
//   - the member display-name join (v11 AdminUserDisplay::attach) — this slice
//     returns user_id only; the name lookup is a cross-domain (08 member)
//     concern.
//   - the points config query_range_max_days span cap, which the ledger slice
//     already left out of scope (it reads the points config scope).
package ledgeradmin

import (
	"context"
	"errors"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// Permission points consumed by this slice, mirroring v11
// app/admin/route/route.php:741,1457. The mapping is:
//
//	points.read   — GET    /admin/points/ledger            (AdminLedger)
//	points.read   — GET    /admin/users/:id/points/ledger  (userLedger, same AdminLedger with user_id pinned)
//	points.delete — DELETE /admin/points/ledger            (AdminDeleteLedger)
//
// points.update (POST /admin/users/:id/points/adjust) is owned by
// ledger.Service.AdminAdjust and is deliberately not declared here.
const (
	PermPointsRead   = "points.read"
	PermPointsDelete = "points.delete"
)

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the admin ledger endpoints this slice backs. The integrator appends these
// to permissions.DefaultCatalog() to register the points; until then the points
// exist only as this contract and no role can be granted them. Menu is left
// empty, mirroring the sibling admin slices: the GVA menu that gates the admin
// points page is not seeded here, so these points grant API actions without
// controlling a menu until the menu wiring lands. The returned slice is freshly
// allocated; callers may not share it across mutation.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermPointsRead,
			Group: "points",
			Actions: []permissions.Action{
				{Path: "/admin/points/ledger", Method: "GET"},
				{Path: "/admin/users/:id/points/ledger", Method: "GET"},
			},
		},
		{
			Name:  PermPointsDelete,
			Group: "points",
			Actions: []permissions.Action{
				{Path: "/admin/points/ledger", Method: "DELETE"},
			},
		},
	}
}

// Permission is an admin permission point required by one of the endpoints
// this slice backs. The service methods check one of these through the
// Authorizer before touching the store.
type Permission string

// Authorizer is the authorization boundary for these admin endpoints. The
// service consults it BEFORE any Store access: AdminLedger checks points.read
// and AdminDeleteLedger checks points.delete first, so a request without the
// permission never reads (or deletes) a ledger row.
//
// Assert returns nil to grant the permission, or a non-nil error to deny it.
// The integrator wires the real admin permission lookup (GVA Casbin / v11
// AdminPermission); tests use a deterministic stub. The service treats every
// non-nil result — including an authorizer that errors out — as a deny, so a
// broken permission lookup fails closed (403), never open.
type Authorizer interface {
	Assert(ctx context.Context, perm Permission) error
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
	ErrValidationFailed = errors.New("ledgeradmin: validation_failed")
	// ErrForbidden is the 403 sentinel returned when the acting principal
	// lacks the required permission point (or the authorizer is nil/broken).
	// It is returned before any Store access.
	ErrForbidden = errors.New("ledgeradmin: forbidden")
)

// Specific validation sentinels (all wrap ErrValidationFailed).
var (
	// ErrUnknownKey reports a query key outside the endpoint whitelist
	// (v11 array_diff_key).
	ErrUnknownKey = wrapValidation("query key outside whitelist")
	// ErrBadUserID reports a user_id that is not a positive integer.
	ErrBadUserID = wrapValidation("user_id must be > 0")
	// ErrBadBizType reports a biz_type longer than 50 bytes.
	ErrBadBizType = wrapValidation("biz_type exceeds 50 bytes")
	// ErrBadCommissionLevel reports a commission_level outside 1..3.
	ErrBadCommissionLevel = wrapValidation("commission_level must be 1..3")
	// ErrBadDate reports a start_date/end_date longer than 32 bytes.
	ErrBadDate = wrapValidation("start_date/end_date exceeds 32 bytes")
	// ErrBadPage reports page < 1.
	ErrBadPage = wrapValidation("page must be >= 1")
	// ErrBadPerPage reports per_page outside the [1, 100] range.
	ErrBadPerPage = wrapValidation("per_page must be 1..100")
	// ErrDeleteNotObject reports a delete body that is not a JSON object.
	ErrDeleteNotObject = wrapValidation("delete body must be a JSON object")
	// ErrDeleteKeys reports a delete body with neither/both of ids/all.
	ErrDeleteKeys = wrapValidation("delete requires exactly one of ids/all")
	// ErrDeleteAll reports an all value that is not boolean true.
	ErrDeleteAll = wrapValidation("all must be true")
	// ErrDeleteIDs reports an ids value that is not a 1..1000 list of positive
	// integers.
	ErrDeleteIDs = wrapValidation("ids must be a 1..1000 list of positive integers")
)

func wrapValidation(msg string) error {
	return fmt.Errorf("ledgeradmin: %s: %w", msg, ErrValidationFailed)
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

// AdminLedgerItem is one formatted points_log row in the admin ledger list
// (v11 PointsLedgerService::formatRow plus the admin commission_level, issue
// #822). Delta is signed (negative is a deduction). CommissionLevel is non-nil
// only for invite_commission rows (1/2/3); all other rows have nil.
type AdminLedgerItem struct {
	ID              int64
	UserID          int64
	Delta           int64
	BalanceAfter    int64
	BizType         string
	BizID           string
	Remark          string
	CommissionLevel *int
	CreatedAt       string // Y-m-d H:i:s
}

// AdminLedgerPage is the paginated admin ledger result, mirroring v11
// ApiResponse::paginated and the ledger.List result shape
// {items, total, page, per_page}. Total counts every matching row, not just
// this page.
type AdminLedgerPage struct {
	Items   []AdminLedgerItem
	Total   int64
	Page    int
	PerPage int
}

// Filter is the resolved GET /admin/points/ledger filter set. Nil pointers /
// empty strings mean "key absent (no filter)"; Page/PerPage are concrete
// (defaults applied by DecodeAdminLedgerQuery).
type Filter struct {
	UserID          *int64 // nil = no filter; > 0 when set
	BizType         string // "" = no filter; ≤ 50 bytes
	CommissionLevel *int   // nil = no filter; 1..3
	StartDate       string // "" = no filter; must pair with EndDate, Y-m-d
	EndDate         string // "" = no filter; must pair with StartDate, Y-m-d
	Page            int    // ≥ 1 (default 1)
	PerPage         int    // 1..100 (default 20)
}

// DeleteTarget is a validated batch-delete request for points_log: exactly one
// of All (delete every row) or IDs (delete the given rows) is set. It is
// produced by DecodeDeleteTarget, which enforces the v11
// BatchDeleteTarget::parse shape (ids: 1..1000 positive integers, or
// all: true — never both, never neither).
type DeleteTarget struct {
	All bool    // true = delete all rows
	IDs []int64 // positive, de-duplicated, 1..1000 entries
}
