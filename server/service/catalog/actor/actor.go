// Package actor implements the D03 catalog actor recycle/restore slice: the
// `recycled_at` soft-delete visibility rules and the two operations that move
// rows in and out of the recycle bin. It mirrors v11 RecycleBinService::recycle/
// restore for the `actor` table and ActorService::applyFilter's `recycle`
// visibility filter.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `actor` table without touching
// this package. Tests run against the in-memory store with synthetic values
// only; no database, network or real data is involved.
package actor

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Actor is the minimal view of an actor row needed by the recycle/restore
// visibility rules. A nil RecycledAt means the row is visible
// (`recycled_at IS NULL`); a non-nil RecycledAt means the row is in the
// recycle bin.
type Actor struct {
	ID         int32
	Name       string
	Status     int8
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Recycled reports whether the actor is currently in the recycle bin.
func (a Actor) Recycled() bool {
	return a.RecycledAt != nil
}

// Store is the persistence boundary for actor recycle/restore visibility. A
// GORM adapter implements it in production; MemoryStore backs tests and local
// dev. Each write method applies the same conditional semantics as the current
// query (`WHERE id IN (...) AND recycled_at IS [NOT] NULL`) so a row already
// in the desired state is never counted twice.
type Store interface {
	// ListVisible returns actors with `recycled_at IS NULL`.
	ListVisible(ctx context.Context) ([]Actor, error)
	// ListRecycled returns actors with `recycled_at IS NOT NULL`.
	ListRecycled(ctx context.Context) ([]Actor, error)
	// SetRecycled sets `recycled_at = at` on the visible rows among ids and
	// returns the number of rows changed.
	SetRecycled(ctx context.Context, ids []int32, at time.Time) (int64, error)
	// ClearRecycled sets `recycled_at = NULL` on the recycled rows among ids
	// and returns the number of rows changed.
	ClearRecycled(ctx context.Context, ids []int32) (int64, error)
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	actors map[int32]*Actor
}

// NewMemoryStore returns an in-memory store seeded with the given actors.
func NewMemoryStore(seed ...Actor) *MemoryStore {
	m := &MemoryStore{actors: make(map[int32]*Actor, len(seed))}
	for _, a := range seed {
		m.put(a)
	}
	return m
}

// put stores a defensive copy of a so callers cannot mutate stored state.
func (m *MemoryStore) put(a Actor) {
	cp := a
	if a.RecycledAt != nil {
		t := *a.RecycledAt
		cp.RecycledAt = &t
	}
	m.actors[cp.ID] = &cp
}

// ListVisible implements Store.
func (m *MemoryStore) ListVisible(ctx context.Context) ([]Actor, error) {
	return m.list(ctx, false)
}

// ListRecycled implements Store.
func (m *MemoryStore) ListRecycled(ctx context.Context) ([]Actor, error) {
	return m.list(ctx, true)
}

// list filters by recycle state and applies the current query ordering:
// `updated_at DESC, id DESC`.
func (m *MemoryStore) list(_ context.Context, recycled bool) ([]Actor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Actor, 0, len(m.actors))
	for _, a := range m.actors {
		if a.Recycled() == recycled {
			cp := *a
			if a.RecycledAt != nil {
				t := *a.RecycledAt
				cp.RecycledAt = &t
			}
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// SetRecycled implements Store.
func (m *MemoryStore) SetRecycled(_ context.Context, ids []int32, at time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var changed int64
	for _, id := range ids {
		a, ok := m.actors[id]
		if !ok || a.RecycledAt != nil {
			continue
		}
		t := at
		a.RecycledAt = &t
		changed++
	}
	return changed, nil
}

// ClearRecycled implements Store.
func (m *MemoryStore) ClearRecycled(_ context.Context, ids []int32) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var changed int64
	for _, id := range ids {
		a, ok := m.actors[id]
		if !ok || a.RecycledAt == nil {
			continue
		}
		a.RecycledAt = nil
		changed++
	}
	return changed, nil
}

// Service implements the D03 actor recycle/restore visibility slice. The now
// function is the injected clock so recycle timestamps are deterministic in
// tests; it defaults to time.Now.
type Service struct {
	store Store
	now   func() time.Time
}

// New returns a Service backed by the given store. A nil now defaults to
// time.Now.
func New(store Store, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, now: now}
}

// Recycle moves visible actors into the recycle bin by setting recycled_at to
// the current time. Only rows already visible (`recycled_at IS NULL`) among ids
// are affected; rows already recycled or missing are ignored. It returns the
// number of rows changed.
func (s *Service) Recycle(ctx context.Context, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.store.SetRecycled(ctx, ids, s.now())
}

// Restore moves recycled actors back to visible by clearing recycled_at. Only
// rows currently recycled (`recycled_at IS NOT NULL`) among ids are affected;
// rows already visible or missing are ignored. It returns the number of rows
// changed.
func (s *Service) Restore(ctx context.Context, ids []int32) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.store.ClearRecycled(ctx, ids)
}

// List returns actors filtered by recycle-bin visibility, matching the current
// query's recycle filter: recycle=false returns visible rows, recycle=true
// returns rows in the recycle bin.
func (s *Service) List(ctx context.Context, recycle bool) ([]Actor, error) {
	if recycle {
		return s.store.ListRecycled(ctx)
	}
	return s.store.ListVisible(ctx)
}
