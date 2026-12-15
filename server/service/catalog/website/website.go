// Package website implements the D03 website-directory (网址导航) slice for
// collection status and recycle rules: the two-state audit/collection status
// (website.status, 0=待审 pending / 1=已审·收录 approved), the
// public-visibility predicate that folds status and the recycled_at soft
// delete together, and the recycle / restore / physical-delete transitions on
// the recycled_at timestamp.
//
// website uses a timestamp soft delete (recycled_at), not GORM's deleted_at:
// recycle sets recycled_at = now only on rows that are not yet recycled,
// restore clears it only on rows that are recycled, and delete physically
// removes rows only from the recycle bin. An existing non-recycled row among
// the requested ids rejects the whole delete batch with website_not_in_recycle
// (all-or-nothing, v11 WebsiteService::purgeLockedRows with requireRecycled);
// ids that do not exist are ignored. Semantics mirror v11
// RecycleBinService::recycle/restore (app/common/service/content/
// RecycleBinService.php) and WebsiteService::recycle/restore/delete
// (app/common/service/WebsiteService.php); public visibility mirrors
// WebsitePublicService::visibleQuery() (app/common/service/
// WebsitePublicService.php).
//
// The package is self-contained and side-effect free. Persistence is
// expressed through the Store interface so a later GORM adapter can plug the
// website / website_i18n / content_tag / content_class tables without touching
// this package; until then tests run against an in-memory store.
//
// Out of scope for this slice and left to the integrator: create/update field
// validation (website_type_invalid, name/pic/url guards), list filtering and
// ordering, batch operations, the repeat-name dedupe, and the cache/Meili/page
// invalidation that v11 fires after a successful recycle/restore/delete.
package website

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// MID is the website-directory module id shared by the type / content_tag /
// content_class tables (v11 WebsiteService::MID, corrected to 11 rather than
// the v10 legacy value 9).
const MID = 11

// Status is the two-state audit/collection status of a website row
// (website.status, tinyint: 0=待审/未收录, 1=已审/已收录).
type Status int8

const (
	// StatusPending is 待审/未收录 (0): the website is not yet approved and is
	// not visible on the public navigation.
	StatusPending Status = 0
	// StatusApproved is 已审/已收录 (1): the website is approved and, when not
	// recycled, visible on the public navigation.
	StatusApproved Status = 1
)

// Valid reports whether the status is one of the two defined states.
func (s Status) Valid() bool {
	return s == StatusPending || s == StatusApproved
}

// String returns a stable name for the status, for error/debug output only.
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "pending"
	case StatusApproved:
		return "approved"
	default:
		return "invalid"
	}
}

// Visible reports whether a website row is publicly listed in the navigation:
// it must be approved (status=1) and not recycled (recycled_at is nil). These
// are the only two conditions the public read path checks — v11
// WebsitePublicService::visibleQuery() — with no dependency on the owning
// type's visibility (unlike vod/art, issue #1388).
func Visible(status Status, recycledAt *time.Time) bool {
	return status == StatusApproved && recycledAt == nil
}

// ErrNotInRecycle corresponds to v11 website_not_in_recycle (422): a physical
// delete requested an id that is an existing, non-recycled website row, so the
// whole batch is rejected and nothing is deleted.
var ErrNotInRecycle = errors.New("website: website_not_in_recycle")

// Store is the persistence boundary for the recycle/restore/delete rules. A
// GORM adapter implements it in production against the website table (and its
// website_i18n / content_tag / content_class related rows); MemoryStore backs
// tests and local dev.
type Store interface {
	// Recycle sets recycled_at = at on the non-recycled rows among ids and
	// returns how many rows were actually updated. Rows already recycled and
	// ids that do not exist are not counted, matching v11's whereNull guard.
	Recycle(ctx context.Context, ids []int32, at time.Time) (int, error)
	// Restore clears recycled_at on the recycled rows among ids and returns
	// how many rows were actually updated.
	Restore(ctx context.Context, ids []int32) (int, error)
	// PurgeRecycled physically deletes the recycled rows among ids (and their
	// related rows). It is all-or-nothing: if any id refers to an existing
	// non-recycled row it deletes nothing and reports hasLive=true so the
	// service can reject the whole batch; ids that do not exist are ignored.
	// It returns the ids actually deleted in ascending order.
	PurgeRecycled(ctx context.Context, ids []int32) (deleted []int32, hasLive bool, err error)
}

// Service implements the D03 website collection-status and recycle slice.
type Service struct {
	store Store
	now   func() time.Time
}

// New returns a Service backed by store. The recycle timestamp is produced by
// time.Now; tests may override the unexported now field to fix the clock.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// Recycle moves the given websites into the recycle bin by setting recycled_at
// on each non-recycled row, returning the number of rows actually updated.
// Rows already recycled are left untouched (idempotent).
func (s *Service) Recycle(ctx context.Context, ids []int32) (int, error) {
	return s.store.Recycle(ctx, ids, s.now())
}

// Restore moves the given websites out of the recycle bin by clearing
// recycled_at on each recycled row, returning the number of rows actually
// updated. Rows that were not recycled are left untouched.
func (s *Service) Restore(ctx context.Context, ids []int32) (int, error) {
	return s.store.Restore(ctx, ids)
}

// Delete physically removes the given websites. Only rows already in the
// recycle bin are deleted; if any id refers to an existing non-recycled row
// the whole batch is rejected with ErrNotInRecycle (v11 website_not_in_recycle)
// and nothing is deleted. Ids that do not exist are ignored. It returns the
// number of rows deleted.
func (s *Service) Delete(ctx context.Context, ids []int32) (int, error) {
	deleted, hasLive, err := s.store.PurgeRecycled(ctx, ids)
	if err != nil {
		return 0, err
	}
	if hasLive {
		return 0, ErrNotInRecycle
	}
	return len(deleted), nil
}

// Row is the minimal website row state the status/recycle rules need.
type Row struct {
	ID         int32
	Status     Status
	RecycledAt *time.Time
}

// cloneRow returns a defensive copy of r (including a fresh RecycledAt value)
// so callers cannot mutate stored state through a shared pointer.
func cloneRow(r Row) Row {
	cp := r
	if r.RecycledAt != nil {
		t := *r.RecycledAt
		cp.RecycledAt = &t
	}
	return cp
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Related rows (website_i18n / content_tag / content_class)
// are not modelled: they carry no information the status/recycle rules need
// and their deletion is the GORM adapter's concern.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int32]*Row
	next int32
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed (the store is
// read-only with respect to id assignment in this slice; no row creation is
// exposed).
func NewMemoryStore(seed ...Row) *MemoryStore {
	m := &MemoryStore{
		rows: make(map[int32]*Row, len(seed)),
		next: 1,
	}
	for _, r := range seed {
		cp := cloneRow(r)
		if cp.ID >= m.next {
			m.next = cp.ID + 1
		}
		m.rows[cp.ID] = &cp
	}
	return m
}

// Recycle implements Store.
func (m *MemoryStore) Recycle(_ context.Context, ids []int32, at time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, id := range ids {
		if r, ok := m.rows[id]; ok && r.RecycledAt == nil {
			t := at
			r.RecycledAt = &t
			count++
		}
	}
	return count, nil
}

// Restore implements Store.
func (m *MemoryStore) Restore(_ context.Context, ids []int32) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, id := range ids {
		if r, ok := m.rows[id]; ok && r.RecycledAt != nil {
			r.RecycledAt = nil
			count++
		}
	}
	return count, nil
}

// PurgeRecycled implements Store. The all-or-nothing check runs before any
// deletion, matching v11 purgeLockedRows (lock, verify all recycled, then
// delete).
func (m *MemoryStore) PurgeRecycled(_ context.Context, ids []int32) ([]int32, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range ids {
		if r, ok := m.rows[id]; ok && r.RecycledAt == nil {
			return nil, true, nil
		}
	}
	deleted := make([]int32, 0, len(ids))
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			deleted = append(deleted, id)
		}
	}
	sort.Slice(deleted, func(i, j int) bool { return deleted[i] < deleted[j] })
	return deleted, false, nil
}
