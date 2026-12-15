package inbox

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/readstate"
)

// Service implements the D12 member notification inbox slice: the merged
// targeted ∪ broadcast timeline (List), the cached unread count (UnreadCount)
// and the precise mark-read invalidation of that cache. The read-state rules
// are delegated to readstate.Service — UnreadCount/MarkRead/MarkAllRead are not
// re-implemented here, only wrapped with the Valkey cache and its invalidation.
type Service struct {
	store     Store
	readState *readstate.Service
	cache     Cache
	cfg       Config
}

// New returns a Service backed by store (timeline + read-state) and cache
// (Valkey unread-count). cfg's zero fields fall back to the v11 defaults.
func New(store Store, cache Cache, cfg Config) *Service {
	return &Service{
		store:     store,
		readState: readstate.New(store),
		cache:     cache,
		cfg:       cfg.withDefaults(),
	}
}

// List merges the member's targeted rows and the broadcasts into one timeline
// sorted by created_at DESC, id DESC, then applies a single page/per_page
// slice. total is targetedTotal + broadcastTotal, each computed with the same
// filters (mirroring v11 list()). When q.UnreadOnly, the unread filter is
// pushed down to the Store (targeted is_read=0; broadcast is_read=0 AND
// NOT EXISTS notify_read) — never applied as a post-fetch skip over a
// created_at window.
func (s *Service) List(ctx context.Context, userID int64, q ListQuery) (*PageResult, error) {
	page, perPage := s.normalize(q)
	types := normalizeTypes(q.Type)

	targetedTotal, err := s.store.TargetedCount(ctx, userID, q.UnreadOnly, types)
	if err != nil {
		return nil, err
	}
	broadcastTotal, err := s.store.BroadcastCount(ctx, userID, q.UnreadOnly, types)
	if err != nil {
		return nil, err
	}

	fetchLimit := page * perPage
	targeted, err := s.store.TargetedItems(ctx, userID, fetchLimit, q.UnreadOnly, types)
	if err != nil {
		return nil, err
	}
	broadcast, err := s.store.BroadcastItems(ctx, userID, fetchLimit, q.UnreadOnly, types)
	if err != nil {
		return nil, err
	}

	merged := make([]Item, 0, len(targeted)+len(broadcast))
	for _, r := range targeted {
		merged = append(merged, itemFrom(r, false))
	}
	for _, r := range broadcast {
		merged = append(merged, itemFrom(r, true))
	}
	sortItemsDesc(merged)

	offset := (page - 1) * perPage
	return &PageResult{
		Items:   slicePage(merged, offset, perPage),
		Total:   targetedTotal + broadcastTotal,
		Page:    page,
		PerPage: perPage,
	}, nil
}

// UnreadCount returns the member's unread total, cached under
// notify:unread:<uid> with TTL s.cfg.UnreadCacheTTL. On a cache miss it
// delegates the count to readstate.Service.UnreadCount (targeted unread +
// unread broadcasts) — the counting logic lives there, not here. A cache
// outage degrades to a direct compute; a failed Set leaves the value uncached
// but still returns the correct count (v11 ignores set()).
func (s *Service) UnreadCount(ctx context.Context, userID int64) (int, error) {
	key := UnreadCacheKey(userID)
	if v, found, err := s.cache.Get(ctx, key); err == nil && found {
		if n, perr := strconv.Atoi(v); perr == nil {
			return n, nil
		}
		// Corrupt cached value: fall through to recompute (self-healing).
	}

	n, err := s.readState.UnreadCount(ctx, userID)
	if err != nil {
		return 0, err
	}
	_ = s.cache.Set(ctx, key, strconv.Itoa(n), s.cfg.UnreadCacheTTL)
	return n, nil
}

// MarkRead marks one notification (targeted or broadcast, shared notify.id
// namespace) as read via readstate.Service, then precisely invalidates the
// member's unread-count cache. The 404 not_found / other store errors are
// returned verbatim and leave the cache untouched (a failed mark changes
// nothing to invalidate). A Delete failure is ignored, matching v11's void
// invalidateUnreadCache: the stale count survives at most the TTL.
func (s *Service) MarkRead(ctx context.Context, userID, id int64) error {
	if err := s.readState.MarkRead(ctx, userID, id); err != nil {
		return err
	}
	_ = s.cache.Delete(ctx, UnreadCacheKey(userID))
	return nil
}

// MarkAllRead marks every unread notification as read via readstate.Service,
// then precisely invalidates the member's unread-count cache (same semantics as
// MarkRead).
func (s *Service) MarkAllRead(ctx context.Context, userID int64) error {
	if err := s.readState.MarkAllRead(ctx, userID); err != nil {
		return err
	}
	_ = s.cache.Delete(ctx, UnreadCacheKey(userID))
	return nil
}

// normalize returns the effective page/per_page: page < 1 -> 1, per_page <= 0
// -> config pagesize, per_page > max -> max (mirroring the v11 controller
// validation + pagesize default).
func (s *Service) normalize(q ListQuery) (int, int) {
	page := q.Page
	if page < 1 {
		page = 1
	}
	perPage := q.PerPage
	if perPage <= 0 {
		perPage = s.cfg.PageSize
	}
	if perPage > s.cfg.MaxPageSize {
		perPage = s.cfg.MaxPageSize
	}
	return page, perPage
}

// normalizeTypes maps the raw ?type= string to the store filter. An empty or
// blank value means "no filter". The registry alias resolution is out of scope;
// the raw value is matched verbatim (v11's legacy-type fallback).
func normalizeTypes(raw string) []string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return nil
	}
	return []string{t}
}

// itemFrom renders one store Row into the member-facing Item, applying the
// single source of truth for broadcast read state.
func itemFrom(r Row, isBroadcast bool) Item {
	isRead := r.IsRead
	if isBroadcast {
		isRead = readstate.BroadcastRead(r.IsRead, r.HasReadRow)
	}
	return Item{
		ID:          r.ID,
		Type:        r.Type,
		Title:       r.Title,
		Content:     r.Content,
		Link:        r.Link,
		IsRead:      isRead,
		IsBroadcast: isBroadcast,
		CreatedAt:   r.CreatedAt,
	}
}

// sortItemsDesc orders the merged timeline by created_at DESC, id DESC. The
// created_at value uses the fixed-width v11 datetime layout
// (readstate.TimeLayout), so lexicographic comparison equals chronological
// comparison; id (the primary key) is the deterministic tie-breaker.
func sortItemsDesc(items []Item) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt > items[j].CreatedAt
		}
		return items[i].ID > items[j].ID
	})
}

// slicePage returns items[offset:offset+perPage], clamped to the slice bounds
// (an out-of-range offset yields an empty page, never a panic).
func slicePage(items []Item, offset, perPage int) []Item {
	if offset >= len(items) {
		return []Item{}
	}
	end := offset + perPage
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}
