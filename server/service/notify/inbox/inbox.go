// Package inbox implements the D12 member notification inbox slice: the merged
// targeted ∪ broadcast timeline (List), the cached unread count (UnreadCount)
// and the precise mark-read invalidation of that cache. It mirrors v11
// NotifyService::list()/unreadCount()/markRead()/markAllRead() and the
// `notify`/`notify_read` table contract
// (app/common/service/notify/NotifyService.php:186,279,298,393,704-760).
//
// Core facts reproduced from v11:
//
//   - The timeline is the union of the member's own targeted rows
//     (notify.user_id = member) and every broadcast (notify.user_id = 0),
//     merged and sorted by created_at DESC, id DESC, then sliced by a single
//     page/per_page cursor. total is targetedTotal + broadcastTotal computed
//     with the same filters.
//   - A broadcast is a single notify row; a member's read state for it is a
//     notify_read(user_id, notify_id) row. A broadcast is read by the member
//     iff notify.is_read=1 (admin whole-site read) OR the member has a
//     notify_read row. The merged read state is readstate.BroadcastRead.
//   - ?unread=1 pushes the unread filter down to SQL, never as a post-fetch
//     skip over a created_at window: targeted rows filter is_read=0, broadcasts
//     filter is_read=0 AND NOT EXISTS notify_read (v11 whereBroadcastUnreadBy,
//     独立审核 10A 返工 P1-1). Fetching page*perPage rows then skipping the
//     already-read ones in Go would drop genuinely-unread broadcasts that sit
//     outside the window — this slice keeps the filter in the Store so it
//     cannot regress.
//   - The unread count is cached in Valkey under notify:unread:<uid> with TTL
//     config.notify.unread_cache_ttl (default 60s). MarkRead/MarkAllRead
//     precisely delete the key without waiting for the TTL. The counting logic
//     itself is NOT re-implemented here: it is delegated to
//     readstate.Service.UnreadCount (targeted unread + unread broadcasts).
//
// Known v11 limitation, faithfully reproduced and documented:
//
//   - Adding a broadcast (Broadcast, write slice) or deleting a broadcast
//     (AdminDelete, admin slice) does NOT proactively invalidate the whole-site
//     unread cache. There is no cheap "list of every member id" to fan the
//     invalidation across, so a cached count stays stale for up to the full
//     config.notify.unread_cache_ttl. This is a bounded-lag trade-off, not a
//     defect, and is asserted by TestBroadcastAddDoesNotInvalidateCache /
//     TestBroadcastDeleteDoesNotInvalidateCache.
//
// The package is self-contained: persistence is expressed through the Store
// interface (which embeds readstate.Store so the same adapter serves both the
// read-state rules and the timeline) and the cache through the Cache interface
// (a later integrator wires Valkey). Tests run against in-memory stores with
// synthetic values only; no database, cache network or real data is involved.
//
// Out of scope for this slice (left to the HTTP/service adapter or other
// slices): the config.notify.enabled gate (notify_disabled 403), the
// SocialRateLimiter windows (notify_mark_read / notify_read_all 429), the
// request validation and error-mapping (422 validation_failed for unknown
// keys), the defensive link blanking in v11 formatItem (NotifyLink::isAllowed),
// the NotifyTypeRegistry alias resolution for ?type=, SSE fan-out and the mail
// copy side effects.
package inbox

import (
	"context"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
)

// Config defaults mirroring the v11 config.notify values
// (ConfigService.php:1513-1523): pagesize default 20 (min 1 max 100),
// unread_cache_ttl default 60s.
const (
	// DefaultPageSize mirrors config.notify.pagesize's default.
	DefaultPageSize = 20
	// MaxPageSize mirrors config.notify.pagesize's max bound (per_page cap).
	MaxPageSize = 100
	// DefaultUnreadCacheTTL mirrors config.notify.unread_cache_ttl's default.
	DefaultUnreadCacheTTL = 60 * time.Second
)

// UnreadCacheKey renders the Valkey key for a member's unread count:
// notify:unread:<uid> (v11 NotifyService::unreadCacheKey).
func UnreadCacheKey(userID int64) string {
	const prefix = "notify:unread:"
	return prefix + strconv.FormatInt(userID, 10)
}

// Config carries the runtime knobs from config.notify that the inbox slice
// needs. The integrator derives them from config.notify; zero values fall back
// to the v11 defaults.
type Config struct {
	// PageSize is config.notify.pagesize: the per_page default when the query
	// omits it. <=0 -> DefaultPageSize.
	PageSize int
	// MaxPageSize caps per_page (config.notify.pagesize.max). <=0 -> MaxPageSize.
	MaxPageSize int
	// UnreadCacheTTL is config.notify.unread_cache_ttl. <=0 ->
	// DefaultUnreadCacheTTL.
	UnreadCacheTTL time.Duration
}

func (c Config) withDefaults() Config {
	if c.PageSize <= 0 {
		c.PageSize = DefaultPageSize
	}
	if c.MaxPageSize <= 0 {
		c.MaxPageSize = MaxPageSize
	}
	if c.UnreadCacheTTL <= 0 {
		c.UnreadCacheTTL = DefaultUnreadCacheTTL
	}
	return c
}

// ListQuery is the GET /api/notifications query (validated). The controller
// owns key whitelisting and the 422 validation_failed for unknown keys; the
// service only normalises page/per_page and applies the filters.
type ListQuery struct {
	Page    int
	PerPage int
	// UnreadOnly mirrors ?unread=1: the unread filter is pushed down to SQL.
	UnreadOnly bool
	// Type is the optional raw ?type= filter. Empty = no filter. This slice
	// matches the raw string (v11's fallback for legacy unregistered types);
	// NotifyTypeRegistry alias resolution is the write slice's concern.
	Type string
}

// Row is one notify row as the store returns it, scoped to the member. The
// store applies the v11 SQL predicates (user_id IN (uid, 0), the unread
// NOT EXISTS broadcast filter, the type filter) and returns only what the
// timeline needs. For a broadcast, HasReadRow reports whether the member has a
// notify_read row; the merged read state is readstate.BroadcastRead(IsRead,
// HasReadRow), computed by the service (single source of truth).
type Row struct {
	ID         int64
	UserID     int64 // 0 = broadcast, >0 = the member's own targeted row
	Type       string
	Title      string
	Content    string
	Link       string
	IsRead     bool   // raw notify.is_read
	HasReadRow bool   // broadcast only: member has a notify_read row
	CreatedAt  string // notify.created_at, v11 datetime layout
}

// Item is the member-facing view of one timeline row (v11 formatItem output).
type Item struct {
	ID          int64
	Type        string
	Title       string
	Content     string
	Link        string
	IsRead      bool
	IsBroadcast bool
	CreatedAt   string
}

// PageResult is the List result (v11 list() return shape: items/total/page/
// per_page).
type PageResult struct {
	Items   []Item
	Total   int
	Page    int
	PerPage int
}

// Cache is the Valkey boundary for the unread-count cache. The integrator
// implements it against Valkey key notify:unread:<uid> with TTL
// config.notify.unread_cache_ttl (default 60s).
//
// Get returns found=false on a miss. A non-nil error means the cache is
// unavailable, in which case the service degrades to a direct compute and still
// returns the correct count (the store is authoritative, the cache is only a
// read-mostly optimisation). Set and Delete are best-effort: a failure leaves a
// stale count for up to the TTL — the same bounded staleness the broadcast
// add/delete path accepts (see the package doc).
type Cache interface {
	Get(ctx context.Context, key string) (value string, found bool, err error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}

// Store is the persistence boundary for the inbox slice. It embeds
// readstate.Store so one adapter serves both the read-state rules
// (UnreadCount/MarkRead/MarkAllRead) and the timeline queries — a single source
// of truth, with no re-implemented counting logic. The integrator implements it
// against notify/notify_read; tests use MemoryStore.
//
// The timeline methods must preserve the v11 SQL semantics: TargetedItems/
// TargetedCount filter user_id = userID (and is_read=0 when unreadOnly);
// BroadcastItems/BroadcastCount filter user_id = 0 (and, when unreadOnly,
// is_read=0 AND NOT EXISTS notify_read for userID). All four apply the optional
// type filter (types empty = no filter) and return broadcasts with HasReadRow
// populated so the service can merge the member-relative read state.
type Store interface {
	readstate.Store

	// TargetedItems returns the member's own targeted rows, ordered
	// created_at DESC, id DESC, limited to at most limit rows.
	TargetedItems(ctx context.Context, userID int64, limit int, unreadOnly bool, types []string) ([]Row, error)

	// TargetedCount returns the matching targeted row count (same filters).
	TargetedCount(ctx context.Context, userID int64, unreadOnly bool, types []string) (int, error)

	// BroadcastItems returns broadcast rows, ordered created_at DESC, id DESC,
	// limited to at most limit rows. unreadOnly applies the NOT EXISTS unread
	// predicate. Each row's HasReadRow is set.
	BroadcastItems(ctx context.Context, userID int64, limit int, unreadOnly bool, types []string) ([]Row, error)

	// BroadcastCount returns the matching broadcast count (same filters).
	BroadcastCount(ctx context.Context, userID int64, unreadOnly bool, types []string) (int, error)
}
