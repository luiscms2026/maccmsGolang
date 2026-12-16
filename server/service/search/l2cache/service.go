package l2cache

import (
	"context"
	"time"
)

// Store is the persistence boundary for the `vod_search` second-level cache.
// The integrator implements it against the real `vod_search` table; a GORM
// adapter is in store.go and tests use an in-memory implementation plus a
// temp-file SQLite database.
//
// The two hit-count operations are deliberately expressed as single atomic SQL
// statements (not read-modify-write) so concurrent hits cannot lose counts —
// the v11 "hit_count 用 SQL 原地 +1" contract:
//
//   - IncrementHit is the fresh-hit UPDATE: `SET hit_count = hit_count + 1,
//     last_hit_at = now WHERE search_key = ?`.
//   - Upsert is the rebuild write: INSERT ... ON DUPLICATE KEY UPDATE that on
//     conflict overwrites word/field/result_count/result_ids/last_hit_at/
//     updated_at and does `hit_count = hit_count + 1`.
type Store interface {
	// Get returns the row for searchKey; found is false when no such row
	// exists. The returned Row's UpdatedAt drives the fresh check.
	Get(ctx context.Context, searchKey string) (Row, bool, error)

	// IncrementHit atomically increments hit_count in place and sets
	// last_hit_at = now for the row with searchKey. It must be a single SQL
	// `hit_count = hit_count + 1` update, never a read then write back.
	IncrementHit(ctx context.Context, searchKey string, now time.Time) error

	// Upsert writes row, inserting it or, on a duplicate search_key, updating
	// the cache columns and incrementing hit_count in place (hit_count =
	// hit_count + 1). It must be one atomic INSERT ... ON DUPLICATE KEY UPDATE.
	Upsert(ctx context.Context, row Row) error

	// DeleteExpired physically deletes rows whose updated_at <= cutoff and
	// returns the number deleted.
	DeleteExpired(ctx context.Context, cutoff time.Time) (int64, error)
}

// Service implements the D04 `vod_search` second-level cache slice: the read
// (fresh-hit with in-place hit count), the write (atomic upsert), and the
// expired-row cleanup.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Read fetches the cached id list for a keyword and match profile. On a fresh
// hit it atomically increments hit_count (Store.IncrementHit) and returns the
// stored ids with hit=true. On a miss — the row is absent or its updated_at is
// expired — it returns hit=false and performs no write; the caller then
// rebuilds via the seven-table UNION and calls Write. A read never writes the
// table, which is what keeps the Meili-hit path (which never reaches this
// package) from creating or refreshing `vod_search` rows.
func (s *Service) Read(ctx context.Context, word string, profile Profile, identity string, cacheMinutes int, now time.Time) ([]ResultID, bool, error) {
	key := Key(word, profile, identity)
	row, found, err := s.store.Get(ctx, key)
	if err != nil {
		return nil, false, err
	}
	if !found || !IsFresh(row.UpdatedAt, cacheMinutes, now) {
		return nil, false, nil
	}
	if err := s.store.IncrementHit(ctx, key, now); err != nil {
		return nil, false, err
	}
	return row.ResultIDs, true, nil
}

// Write stores (or refreshes) the cached id list for a keyword and match
// profile via one atomic INSERT ... ON DUPLICATE KEY UPDATE: on insert
// hit_count starts at 1, on conflict the cache columns are overwritten and
// hit_count is incremented in place. ids is truncated to MaxCachedIDs entries.
// This is the rebuild write path only — call it solely after a miss was
// rebuilt; a Meili hit must not reach it.
func (s *Service) Write(ctx context.Context, word string, profile Profile, identity string, ids []ResultID, now time.Time) error {
	if len(ids) > MaxCachedIDs {
		ids = ids[:MaxCachedIDs]
	}
	return s.store.Upsert(ctx, Row{
		SearchKey:   Key(word, profile, identity),
		Word:        word,
		Field:       CacheField,
		HitCount:    1,
		ResultCount: len(ids),
		ResultIDs:   ids,
		LastHitAt:   now,
		UpdatedAt:   now,
	})
}

// ClearExpired physically deletes rows whose updated_at <= now - cacheMinutes
// minutes and returns the number deleted, mirroring v11 clearExpiredCache. It
// uses the exact complement boundary of IsFresh so a row is either fresh or
// deletable, with no gap or overlap.
func (s *Service) ClearExpired(ctx context.Context, cacheMinutes int, now time.Time) (int64, error) {
	return s.store.DeleteExpired(ctx, ExpiryCutoff(cacheMinutes, now))
}
