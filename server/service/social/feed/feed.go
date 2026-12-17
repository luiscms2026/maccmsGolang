// Package feed implements the D11 dynamic-feed slice: the seven-type dynamic
// write (DynamicService.Record) and the two cursor-paginated timelines
// (FeedService.MyTimeline / FeedService.FollowingTimeline), mirroring v11
// DynamicService::record/isVisible (app/common/service/social/DynamicService.php)
// and FeedService::myTimeline/followingTimeline
// (app/common/service/social/FeedService.php).
//
// The `dynamic` table is write-only: a row is inserted exactly once (Record)
// and there is no update or delete path (v11 取舍第 10 条 — the domain exposes
// none). Visibility is decided at read time, not snapshotted at write time and
// not cleaned up on delete: IsVisible re-queries each source table's current
// state, so a blocked/taken-down comment, danmaku or chat, a cancelled follow
// or an un-faved record disappears from every timeline (even a cursor page the
// client has already turned past), and reappears automatically when the source
// becomes visible again — no compensation write is ever needed.
//
// Cursor pagination (v11: `dynamic` is a high-write table, so no offset):
// `id` is a real auto-increment column whose insertion order is time order.
// `cursor` is the previous page's last RAW row id; the next page fetches
// `id < cursor` ordered id desc. next_cursor is computed from the raw
// (pre-visibility-filter) last row of the page — never the last visible item —
// so a page that happens to be entirely invisible cannot skip the rows beneath
// it. The client must treat next_cursor==nil as the end of the stream, never
// "this page's items is empty" (v11 api-feed.md).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface (store.go binds the real `dynamic` table
// plus the five source tables user_record/comment/user_follow/danmaku/
// chat_message), and tests run against a synthetic in-memory double and a real
// SQLite store. No database, network or real data is touched.
//
// Out of scope for this slice (left to the integrator / later slices): the
// fanout enqueue for the public types (v11 DynamicsFanoutJob via
// SocialBroadcaster — 16-jobs / socialws gate), the admin list/delete endpoints
// (V32067 / V32122, casbin social.read / social.delete), the
// AdminUserDisplay user_name/user_portrait decoration (08-member user table),
// and all HTTP wiring (GET /api/feed/me, GET /api/feed/following).
package feed

import (
	"encoding/json"
	"errors"
)

// Type is the dynamic type. The seven registered values mirror v11
// DynamicService::TYPES (fav/comment/reply/follow/share/danmaku/chat).
type Type string

// The seven registered dynamic types.
const (
	// TypeFav is a favourite (user_record type=2, 收藏).
	TypeFav Type = "fav"
	// TypeComment is a top-level comment.
	TypeComment Type = "comment"
	// TypeReply is a reply to a comment.
	TypeReply Type = "reply"
	// TypeFollow is a follow (pid carries the followed user id).
	TypeFollow Type = "follow"
	// TypeShare is a share (always visible, no source re-check).
	TypeShare Type = "share"
	// TypeDanmaku is a danmaku.
	TypeDanmaku Type = "danmaku"
	// TypeChat is a chatroom message.
	TypeChat Type = "chat"
)

// Types is the registered order of the seven dynamic types (v11 TYPES).
var Types = []Type{TypeFav, TypeComment, TypeReply, TypeFollow, TypeShare, TypeDanmaku, TypeChat}

// Valid reports whether t is one of the seven registered dynamic types.
func (t Type) Valid() bool {
	for _, x := range Types {
		if x == t {
			return true
		}
	}
	return false
}

// String returns the raw type value.
func (t Type) String() string { return string(t) }

// Bounds and column semantics mirroring v11 FeedService constants, the
// `dynamic` table migration (20260910000011_create_social_tables.php) and the
// source-table status/type columns.
const (
	// DefaultLimit mirrors FeedService::DEFAULT_LIMIT (20): the page size used
	// when a timeline is called without an explicit limit.
	DefaultLimit = 20
	// MaxLimit mirrors FeedService::MAX_LIMIT (100): the hard clamp a timeline
	// rejects above (v11 validation_failed).
	MaxLimit = 100

	// CreatedAtFormat is the v11 `date('Y-m-d H:i:s')` layout used for
	// dynamic.created_at on record.
	CreatedAtFormat = "2006-01-02 15:04:05"

	// favRecordType is the user_record.type value that marks a favourite
	// (收藏): 2. It is the authoritative value from
	// 20260913000001_fix_user_record_type_points_comments.php (1=浏览 2=收藏
	// 3=想看 4=播放 5=下载 6=顶踩 7=评分).
	favRecordType = 2
	// statusNormal is the visible status of a comment/danmaku/chat_message row:
	// 1 = 正常, 0 = 待审/屏蔽.
	statusNormal = 1
)

// Row is one dynamic row: the shape written by Record and read back by the two
// timelines. ID is zero on the write input and filled by the store; CreatedAt
// is set by the service.
type Row struct {
	ID     int64
	UserID int64
	Type   Type
	MID    int64
	RID    int64
	PID    int64
	Text   string
	// Extra is the decoded JSON extension map, or nil when the column is NULL.
	// comment/reply/danmaku/chat carry `source_id` here (the source table's
	// primary key) for the IsVisible re-check.
	Extra     map[string]any
	CreatedAt string
}

// Item is the public representation of one visible dynamic row, mirroring v11
// FeedService::format exactly (id, user_id, type, mid, rid, pid, text,
// created_at — `extra` is never exposed).
type Item struct {
	ID        int64
	UserID    int64
	Type      Type
	MID       int64
	RID       int64
	PID       int64
	Text      string
	CreatedAt string
}

// Page is one cursor page of a timeline, mirroring v11's
// `{items, next_cursor}` shape.
type Page struct {
	// Items holds the currently-visible rows of this page. It may be shorter
	// than the requested limit (or empty) when some raw rows failed the
	// IsVisible re-check — the client must use NextCursor, not len(Items), to
	// decide whether to keep paging.
	Items []Item
	// NextCursor is the id of this page's last RAW row, or nil when there is
	// no next page. Passing it back as `cursor` yields the following page with
	// no duplicates and no gaps.
	NextCursor *int64
}

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	// CodeValidationFailed mirrors v11 validation_failed (422): a timeline
	// limit below 1 or above MaxLimit.
	CodeValidationFailed = "validation_failed"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrValidationFailed mirrors v11 FeedService::normalizeLimit throwing
	// ApiException(ValidationFailed) for a limit outside [1, MaxLimit].
	ErrValidationFailed = errors.New("feed: validation_failed")
	// ErrInvalidType is returned when Record/IsVisible meet a type outside the
	// seven registered values. v11 throws InvalidArgumentException here — a
	// programming invariant (callers always pass a registered type), not a
	// client-facing error — so it carries no machine code.
	ErrInvalidType = errors.New("feed: invalid dynamic type")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// sourceID extracts the `source_id` from a row's extra map. JSON numbers decode
// to float64 after a store round-trip, while the in-memory double hands the
// original int/int64 through unchanged, so both shapes are accepted. It reports
// false when extra is nil or the key is absent/not an integer — the same
// `isset($extra['source_id'])` gate v11 applies before the source-table lookup.
func sourceID(extra map[string]any) (int64, bool) {
	if extra == nil {
		return 0, false
	}
	v, ok := extra["source_id"]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return i, true
	default:
		return 0, false
	}
}
