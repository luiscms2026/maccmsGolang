// Package history implements the D04 member search-history slice for
// `GET /api/search/history` and `DELETE /api/search/history`: reading the
// logged-in member's recent search keywords from `search_query_log`
// (de-duplicated by keyword, most recent first) and clearing that member's
// history.
//
// It mirrors v11 SearchService::userHistory / clearUserHistory
// (app/common/service/SearchService.php:785/830) and the Search controller's
// history / clearHistory actions (app/api/controller/Search.php:100/108):
//
//   - a logged-in member (userID > 0) gets at most `limit` items (default 20,
//     clamped to 1..50), one per distinct keyword: each keyword contributes the
//     row with the greatest id (MAX(id)), and the items are ordered by that id
//     descending (most recent first). `mid`/`lang`/`created_at` come from that
//     same most-recent row, so a keyword that was searched again later is
//     reported with the fields of its latest log row;
//   - a guest (userID <= 0) always reads as an empty list and clearing is a
//     no-op (the HTTP adapter maps those to `{"items":[]}` 200 and 204
//     respectively);
//   - clearing deletes every `search_query_log` row for the member.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface so the integrator can plug the
// search_query_log table without editing this package; until then tests run
// against a synthetic in-memory repository. No database, cache or network is
// touched.
//
// Out of scope here and left to the integrator: the `search.enabled=false`
// 403 gate (`assertEnabled` in v11), which is owned by the guard slice, and the
// HTTP status mapping (guest read → 200 with an empty `items`, guest clear →
// 204 no-op).
package history

import (
	"context"
	"sort"
	"time"
)

const (
	// DefaultLimit is the result size when the caller does not pass a limit,
	// mirroring v11's `userHistory(int $userId, int $limit = 20)` parameter
	// default. The HTTP adapter passes this when the `limit` query param is
	// absent.
	DefaultLimit = 20

	// MinLimit is the lower clamp for limit, mirroring v11's
	// `max(1, min(50, $limit))`.
	MinLimit = 1

	// MaxLimit is the upper clamp for limit, mirroring v11's
	// `max(1, min(50, $limit))`.
	MaxLimit = 50
)

// Item is one history entry, mirroring v11's
// `{keyword: string, mid: int, lang: string, created_at: string|null}` row
// shape. CreatedAt is nil when the underlying created_at column is NULL.
type Item struct {
	Keyword   string
	Mid       int
	Lang      string
	CreatedAt *time.Time
}

// Row is one search_query_log row for a member: the auto-increment id (the
// "recency" key — v11 uses MAX(id), not MAX(created_at), because rows flushed
// in the same batch share an identical created_at) plus the passthrough display
// fields.
type Row struct {
	ID        int64
	Keyword   string
	Mid       int
	Lang      string
	CreatedAt *time.Time
}

// Repository is the persistence boundary for the history slice. The integrator
// implements it against the search_query_log table; tests use an in-memory
// implementation.
type Repository interface {
	// Rows returns the search_query_log rows for userID. The adapter may push
	// down the `WHERE user_id = ?` predicate and any ordering; Select
	// de-duplicates by keyword (greatest id wins) and applies the final id-DESC
	// ordering and the limit, so any row order is acceptable.
	Rows(ctx context.Context, userID int64) ([]Row, error)

	// Clear deletes all search_query_log rows for userID.
	Clear(ctx context.Context, userID int64) error
}

// Service implements the D04 member search-history slice.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// Limit clamps limit to v11's `max(1, min(50, $limit))`. Note this is distinct
// from the DefaultLimit parameter default: a caller that explicitly passes 0
// still gets at least 1 item (v11 clamps 0 → 1), while the default 20 is only
// applied when the caller omits the limit entirely.
func Limit(limit int) int {
	if limit < MinLimit {
		return MinLimit
	}
	if limit > MaxLimit {
		return MaxLimit
	}
	return limit
}

// Select de-duplicates rows by keyword (greatest id wins), orders the survivors
// by id descending and truncates to the clamped limit, mirroring v11's
// `GROUP BY keyword` + `MAX(id) AS last_id` + `ORDER BY last_id DESC` +
// `LIMIT max(1, min(50, limit))` followed by the `id IN (...)` +
// `ORDER BY id DESC` fetch. Because each survivor is the MAX(id) row of its
// keyword, the id-DESC order of the survivors is exactly the last_id-DESC order
// of the grouped result. limit is clamped via Limit.
func Select(rows []Row, limit int) []Item {
	limit = Limit(limit)

	best := make(map[string]Row, len(rows))
	for _, r := range rows {
		cur, ok := best[r.Keyword]
		if !ok || r.ID > cur.ID {
			best[r.Keyword] = r
		}
	}

	survivors := make([]Row, 0, len(best))
	for _, r := range best {
		survivors = append(survivors, r)
	}
	// The id column is unique, so this sort is total (no ties) and the result
	// is deterministic regardless of map iteration order.
	sort.Slice(survivors, func(i, j int) bool { return survivors[i].ID > survivors[j].ID })

	if len(survivors) > limit {
		survivors = survivors[:limit]
	}

	items := make([]Item, len(survivors))
	for i, r := range survivors {
		items[i] = Item{Keyword: r.Keyword, Mid: r.Mid, Lang: r.Lang, CreatedAt: r.CreatedAt}
	}
	return items
}

// UserHistory returns the member's search history: an empty list for a guest
// (userID <= 0), otherwise de-duplicated by keyword, most recent (greatest id)
// first, truncated to the clamped limit. The guest path never touches the
// repository.
func (s *Service) UserHistory(ctx context.Context, userID int64, limit int) ([]Item, error) {
	if userID <= 0 {
		return []Item{}, nil
	}
	rows, err := s.repo.Rows(ctx, userID)
	if err != nil {
		return nil, err
	}
	return Select(rows, limit), nil
}

// ClearUserHistory deletes the member's search history. For a guest
// (userID <= 0) it is a no-op (the HTTP adapter maps it to 204) and never
// touches the repository.
func (s *Service) ClearUserHistory(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return nil
	}
	return s.repo.Clear(ctx, userID)
}
