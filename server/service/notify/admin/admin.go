// Package admin implements the D12 后台通知管理 slice: the admin CRUD on the
// `notify`/`notify_read` tables — AdminList (分页 + type 筛选), AdminDelete
// (物理删广播并级联 notify_read), AdminSetRead (全站 is_read 置位) and
// AdminBatchDelete (ids/all 整批). It mirrors v11 NotifyService::adminList/
// adminDelete/adminBatchDelete/adminSetRead
// (app/common/service/notify/NotifyService.php:437,600,627,662) together with
// the `notify.read`/`notify.update`/`notify.delete` permission points declared
// in app/admin/route/route.php:1068-1077.
//
// Core facts reproduced from v11:
//
//   - AdminList is NOT gated by config.notify.enabled (admins may inspect
//     history while the member feature is off), returns the merged notify
//     timeline (targeted + broadcast) ordered created_at DESC, id DESC with
//     total/page/per_page, and filters by user_id / type / is_read / keyword
//     (title LIKE) / page / per_page.
//   - AdminDelete physically deletes one notify row; deleting a broadcast
//     (user_id=0) also cascade-deletes every notify_read row for that notify id
//     (the composite-PK read marks would otherwise become orphans and corrupt
//     the unread count). Deleting a targeted row invalidates that member's
//     unread-count cache.
//   - AdminSetRead sets notify.is_read on one row (broadcast: the whole-site
//     read flag every member inherits; targeted: that member's own read flag).
//     A missing id is not_found (404).
//   - AdminBatchDelete deletes either every broadcast (all=true; then clears
//     every notify_read row as orphan cleanup) or the given notify ids
//     (cascade notify_read for the broadcast ids among them, invalidate the
//     cache of each targeted member).
//   - The permission check runs BEFORE any Store access: AdminList requires
//     notify.read, AdminSetRead requires notify.update, AdminDelete/
//     AdminBatchDelete require notify.delete, so a request without the
//     permission never reads (or writes) a sensitive notify row. Missing
//     permission is ErrForbidden (403).
//
// Known v11 limitation, faithfully reproduced: deleting a broadcast or setting
// the whole site as read does NOT proactively invalidate the whole-site unread
// cache (there is no cheap "list of every member id" to fan the invalidation
// across), so a cached count stays stale for up to config.notify.unread_cache_ttl.
//
// The package is self-contained: persistence is expressed through the Store
// interface, the unread-cache invalidation through the Cache interface and
// authorization through the Authorizer interface, so a later GORM + Valkey +
// Casbin adapter can plug the real tables/cache/permission lookup without
// editing this package. Tests run against in-memory doubles with synthetic
// values only; no database, cache, network or real data is involved.
//
// Out of scope for this slice (left to the HTTP adapter or other slices): the
// request-shape validation (NotifyAdminListValidate / BatchDeleteTarget::parse
// / the PATCH body {read} check), the create path (POST /admin/notifications →
// the message slice's Send/Broadcast), the ?type= alias resolution
// (NotifyTypeRegistry::resolveListTypes — this slice matches the raw type
// verbatim, same as the inbox slice), the config.notify.enabled gate (only
// member read endpoints), and the notify:prune retention command.
package admin

import "errors"

// Permission is a notify.* admin permission point (v11 AdminPermission, mapped
// to a GVA Casbin policy by the 01 admin domain). The admin endpoints check one
// of these before touching the store.
type Permission string

// The four permission points declared by app/admin/route/route.php:1068-1077.
const (
	// PermNotifyRead authorizes GET /admin/notifications (AdminList).
	PermNotifyRead Permission = "notify.read"
	// PermNotifyCreate authorizes POST /admin/notifications (the message slice's
	// Send/Broadcast; kept here so the point vocabulary is complete for wiring).
	PermNotifyCreate Permission = "notify.create"
	// PermNotifyUpdate authorizes PATCH /admin/notifications/{id} (AdminSetRead).
	PermNotifyUpdate Permission = "notify.update"
	// PermNotifyDelete authorizes DELETE /admin/notifications[/{id}]
	// (AdminDelete/AdminBatchDelete).
	PermNotifyDelete Permission = "notify.delete"
)

// Service-level sentinel errors, mapped from the v11 HTTP contract so the
// adapter can translate them 1:1.
var (
	// ErrForbidden corresponds to v11 `forbidden` (403): the acting admin lacks
	// the required notify.* permission. It is returned before any sensitive
	// Store read or write.
	ErrForbidden = errors.New("notify/admin: forbidden")
	// ErrNotFound corresponds to v11 `not_found` (404): an unknown notify id on
	// the AdminSetRead path.
	ErrNotFound = errors.New("notify/admin: not_found")
)

// Code returns the v11 machine code for err ("forbidden"/"not_found"), or ""
// when err is not one of this package's sentinels. It is the cheap assertion
// hook for tests and HTTP adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	default:
		return ""
	}
}

// HTTPStatus returns the v11 HTTP status for err (403/404), or 0 when err is
// not one of this package's sentinels.
func HTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrForbidden):
		return 403
	case errors.Is(err, ErrNotFound):
		return 404
	default:
		return 0
	}
}

// Notify is the full `notify` row view the admin slice reads/writes, mirroring
// the migration columns
// (database/migrations/20260910000010_create_notify_tables.php).
type Notify struct {
	ID     int64  // notify.id (biginteger identity)
	UserID int64  // notify.user_id: 0 = broadcast, >0 = targeted member
	Type   string // notify.type (varchar 20)
	Title  string // notify.title (varchar 255)
	// Content is notify.content (text).
	Content string
	Link    string // notify.link (varchar 255)
	// IsRead is notify.is_read: for a broadcast it is the admin-set whole-site
	// read flag; for a targeted row it is that member's own read flag.
	IsRead    bool
	CreatedAt string // notify.created_at ("2006-01-02 15:04:05")
}

// AdminView is the admin-facing view of one notify row (v11 formatAdmin output,
// app/common/service/notify/NotifyService.php:formatAdmin).
type AdminView struct {
	ID          int64
	UserID      int64
	Type        string
	Title       string
	Content     string
	Link        string
	IsRead      bool
	IsBroadcast bool
	CreatedAt   string
}

// PageResult is the admin-list envelope, mirroring v11 adminList's
// {items, total, page, per_page}.
type PageResult struct {
	Items   []AdminView
	Total   int
	Page    int
	PerPage int
}
