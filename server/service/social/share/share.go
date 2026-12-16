// Package share implements the D11 social share slice: the per-day dedup and
// counter accumulation of POST /api/share, plus the admin share-logs list and
// delete. Semantics mirror v11 ShareService::store()/adminList()/adminDelete()
// (app/common/service/social/ShareService.php:98,adminList,adminDelete) and the
// share_log table migration (20260910000011_create_social_tables.php).
//
// The core invariant is the per-day dedup: share_log carries the unique key
// uk_user_content_day (user_id, mid, rid, share_date), so one member shares one
// content at most once per calendar day. The write is a single atomic
// INSERT ... ON DUPLICATE KEY UPDATE id=id — a duplicate is a no-op that
// reports affected=0, a brand-new row reports affected=1 — so "is this today's
// first share" is decided by the database without a select-then-insert race.
// Only a brand-new share of a vod content (mid=1) accumulates vod.share_count
// through the injected Counter (v11 CounterBuffer); the other six modules have
// no share_count column and are deliberately not counted.
//
// Sharing requires login: share_log's unique key distinguishes members only by
// user_id, and a guest would collapse every anonymous share to user_id=0 —
// letting the first guest of the day claim the dedup bucket for every other
// guest (the unique index would silently drop everyone else's share). Rejecting
// anonymous shares (401 unauthenticated) keeps the unique index free of
// user_id=0 rows, the same login requirement v11 applies to
// danmaku/chatroom/pm/follow/dynamic.
//
// The package is self-contained: persistence is expressed through the Store
// interface (the GORM adapter in store.go binds the real share_log table), the
// async counter delta through the Counter interface (v11 CounterBuffer), and
// tests run against synthetic in-memory stores. No database, network or real
// data is touched.
//
// Out of scope for this slice (left to the integrator / later slices): the
// per-user rate limit (config.share.timespan via SocialRateLimiter), the
// task-progress increment and the type=share dynamic record (both side-effects
// in v11 ShareService::store), the AdminUserDisplay user_name/user_portrait
// decoration on the admin list (08-member user table), the vod_share_count
// CounterBuffer registration + flusher (16-jobs / vod counter), the casbin
// share.read / share.delete permission points, the share_log migration and the
// HTTP handlers (POST /api/share, GET/DELETE /admin/share-logs).
package share

import (
	"context"
	"errors"
)

// MID bounds and column widths mirroring v11 ShareService::MID_LIST / VOD_MID
// and the share_log table migration.
const (
	// MIDVOD is the vod module id. It is the only module whose content table
	// (vod) carries a share_count column, so only mid=1 shares are counted.
	MIDVOD int8 = 1

	// PlatformColLen mirrors the share_log.platform column width (varchar 30).
	PlatformColLen = 30
	// IPColLen mirrors the share_log.ip column width (varchar 45, IPv4/IPv6).
	IPColLen = 45

	// CreatedAtFormat mirrors v11 date('Y-m-d H:i:s') for share_log.created_at.
	CreatedAtFormat = "2006-01-02 15:04:05"
	// ShareDateFormat mirrors v11 date('Y-m-d') for share_log.share_date.
	ShareDateFormat = "2006-01-02"
)

// KnownMIDs is the mid whitelist enforced on Store, mirroring v11
// ShareService::MID_LIST: the modules a share_log row may reference
// (1=vod 2=art 3=topic 8=actor 9=role 11=website 12=manga).
var KnownMIDs = []int8{1, 2, 3, 8, 9, 11, 12}

// IsKnownMid reports whether mid is a supported share target module,
// mirroring v11 ShareService's MID_LIST membership check.
func IsKnownMid(mid int8) bool {
	for _, m := range KnownMIDs {
		if m == mid {
			return true
		}
	}
	return false
}

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeUnauthenticated mirrors v11 unauthenticated (401): an anonymous share.
	CodeUnauthenticated = "unauthenticated"
	// CodeValidationFailed mirrors v11 validation_failed (422): an unknown mid.
	CodeValidationFailed = "validation_failed"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrUnauthenticated  = errors.New("share: unauthenticated")
	ErrValidationFailed = errors.New("share: validation_failed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return CodeUnauthenticated
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Viewer is the authenticated member identity. A nil *Viewer means an
// anonymous submitter, which Store rejects with ErrUnauthenticated.
type Viewer struct {
	ID int64
}

// Request is the already-parsed POST /api/share body. MID must be a known
// module; RID is the content id in that module; Platform is the share platform
// (weixin/qq/weibo/douyin …). Platform/IP length are validated by the HTTP
// adapter, not here (v11 ShareCreateValidate owns them).
type Request struct {
	MID      int8
	RID      int32
	Platform string
}

// Row is the persisted share_log row.
type Row struct {
	ID        int64
	UserID    int64
	MID       int8
	RID       int32
	Platform  string
	IP        string
	ShareDate string
	CreatedAt string
}

// Counter is the injected async counter sink (v11 CounterBuffer). It is invoked
// exactly once per brand-new (non-duplicate) share of a vod content, outside
// any request transaction. The production adapter wires CounterBuffer.Incr with
// name "vod_share_count", member = strconv.FormatInt(rid, 10), field
// "share_count" and by=1.
type Counter interface {
	IncrShare(ctx context.Context, rid int32) error
}

// Repository is the persistence boundary. The GORM adapter (store.go) binds the
// real share_log table; the in-memory implementation in share_test.go backs
// tests and local dev.
type Repository interface {
	// UpsertShare atomically inserts a share_log row with
	// INSERT ... ON DUPLICATE KEY UPDATE id=id keyed on the unique
	// (user_id, mid, rid, share_date). It returns created=true when a
	// brand-new row was inserted (affected>0) and false when the unique key
	// already existed (affected=0, no-op duplicate). The store fills row.ID
	// for a created row.
	UpsertShare(ctx context.Context, row *Row) (created bool, err error)

	// List returns one page of share_log rows matching the filters plus the
	// total count, ordered created_at desc then id desc (v11 adminList).
	List(ctx context.Context, q ListQuery) ([]Row, int, error)

	// DeleteByIDs physically deletes the given (already-deduplicated) ids and
	// returns the number of rows deleted. An empty ids is a no-op returning 0.
	DeleteByIDs(ctx context.Context, ids []int64) (int, error)

	// DeleteByFilters physically deletes every row matching the filters,
	// always guarded by id>0 so empty filters clear the whole table (v11
	// adminDelete all=true). It returns the number of rows deleted.
	DeleteByFilters(ctx context.Context, f DeleteFilters) (int, error)
}

// ListQuery is the GET /admin/share-logs filter set. Nil pointer fields mean
// "no filter on that column" (v11 applies a filter only when the key is
// present). Page is 1-based; PerPage defaults to 20 when < 1.
type ListQuery struct {
	Page     int
	PerPage  int
	MID      *int8
	RID      *int32
	UserID   *int64
	Platform *string
}

// DeleteFilters is the DELETE /admin/share-logs all=true filter set. Nil
// pointer fields mean "no filter"; empty filters clear the whole table.
type DeleteFilters struct {
	MID      *int8
	RID      *int32
	UserID   *int64
	Platform *string
}

// AdminItem is one row of the admin list, mirroring v11 ShareService::
// formatAdmin (id, user_id, mid, rid, platform, ip, share_date, created_at).
// The user_name/user_portrait decoration (v11 AdminUserDisplay::attach) is a
// separate 08-member concern and is not part of this slice.
type AdminItem struct {
	ID        int64
	UserID    int64
	MID       int8
	RID       int32
	Platform  string
	IP        string
	ShareDate string
	CreatedAt string
}

// AdminListPage is the paginated GET /admin/share-logs result.
type AdminListPage struct {
	Items   []AdminItem
	Total   int
	Page    int
	PerPage int
}
