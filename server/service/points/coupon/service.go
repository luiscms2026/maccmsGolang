package coupon

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store is the persistence boundary for the validity-window slice. A GORM
// adapter implements it in production against the `coupon` table; MemoryStore
// backs tests and local dev. It is deliberately read-only and unfiltered: the
// service applies the status/window filter so the 有效期 rule stays a single
// reusable, testable concern rather than being re-implemented in every adapter.
type Store interface {
	// List returns all coupon rows in no particular order.
	List(ctx context.Context) ([]Coupon, error)
	// Get returns the coupon with the given id, or (nil, nil) when absent.
	Get(ctx context.Context, id int64) (*Coupon, error)
}

// Page is the claimable-list result, mirroring the v11 listClaimable
// {items, total} shape (total counts all in-window rows, not just this page).
type Page struct {
	Items []Coupon
	Total int
}

// Service implements the D18 coupon validity-window slice on top of a Store.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// ListClaimable returns the coupons with status=1 that are inside their
// validity window at now, ordered by id descending, paginated with a 1-indexed
// page and perPage > 0 — mirroring v11 listClaimable's
// `status=1 AND (start_at IS NULL OR start_at<=now) AND (end_at IS NULL OR
// end_at>=now)` filter and `order('id','desc')`.
//
// The per-item `claimed` flag of v11 (whether the current user already claimed
// the coupon) depends on the coupon_user table and is left to the claim slice.
func (s *Service) ListClaimable(ctx context.Context, now time.Time, page, perPage int) (Page, error) {
	rows, err := s.store.List(ctx)
	if err != nil {
		return Page{}, err
	}

	inWindow := make([]Coupon, 0, len(rows))
	for _, c := range rows {
		if c.Status != StatusEnabled || !WithinWindow(c.StartAt, c.EndAt, now) {
			continue
		}
		inWindow = append(inWindow, c)
	}
	sort.Slice(inWindow, func(i, j int) bool { return inWindow[i].ID > inWindow[j].ID })

	return Page{Items: paginate(inWindow, page, perPage), Total: len(inWindow)}, nil
}

// UnavailableReason classifies why the coupon with id cannot be claimed, at
// now, mirroring v11 CouponService::unavailableReason. An absent coupon yields
// UnavailableOffline, exactly as v11's null/status!=1 branch does.
func (s *Service) UnavailableReason(ctx context.Context, id int64, now time.Time) (string, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return "", err
	}
	return UnavailableReasonFor(c, now), nil
}

// paginate slices rows for a 1-indexed page of perPage items. A page past the
// end returns nil; page or perPage below 1 return nil (the HTTP adapter has
// already enforced page>=1, per_page in [1,100]).
func paginate(rows []Coupon, page, perPage int) []Coupon {
	if page < 1 || perPage < 1 {
		return nil
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	byID map[int64]Coupon
}

// NewMemoryStore returns an in-memory store seeded with the given coupons.
func NewMemoryStore(seed ...Coupon) *MemoryStore {
	m := &MemoryStore{byID: make(map[int64]Coupon, len(seed))}
	for _, c := range seed {
		m.byID[c.ID] = c
	}
	return m
}

// List implements Store.
func (m *MemoryStore) List(_ context.Context) ([]Coupon, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Coupon, 0, len(m.byID))
	for _, c := range m.byID {
		out = append(out, c)
	}
	return out, nil
}

// Get implements Store.
func (m *MemoryStore) Get(_ context.Context, id int64) (*Coupon, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.byID[id]
	if !ok {
		return nil, nil
	}
	cp := c
	return &cp, nil
}
