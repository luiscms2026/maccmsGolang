package coupon

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store is the persistence boundary for the coupon slice. A GORM adapter
// implements it in production against the `coupon` / `coupon_user` tables;
// MemoryStore backs tests and local dev. The read methods are deliberately
// unfiltered: the service applies the status/window filter so the 有效期 rule
// stays a single reusable, testable concern rather than being re-implemented
// in every adapter. Reserve is the single transaction owner of the two claim
// layers (conditional inventory update + per-user seq allocation).
type Store interface {
	// List returns all coupon rows in no particular order.
	List(ctx context.Context) ([]Coupon, error)
	// Get returns the coupon with the given id, or (nil, nil) when absent.
	Get(ctx context.Context, id int64) (*Coupon, error)
	// CountClaims returns the number of issued coupon_user rows for
	// (couponID, userID), used for the claim quick-fail pre-check.
	CountClaims(ctx context.Context, couponID, userID int64) (int, error)
	// ListUserCoupons returns every coupon_user row for userID, joined with
	// the coupon display fields (券名/面值/门槛/start_at/end_at), in no
	// particular order. The service applies the expired-at-query-time status
	// derivation, the id-desc ordering and the pagination.
	ListUserCoupons(ctx context.Context, userID int64) ([]UserCoupon, error)
	// Reserve atomically applies the two claim layers in one transaction:
	//   1. conditional update `received=received+1 WHERE id=? AND (total=0 OR
	//      received<total)` (0 affected rows -> ErrCouponNotAvailable);
	//   2. per-user seq allocation via uk(coupon_id,user_id,seq) starting at
	//      max(existing seq)+1 and retrying the next slot on duplicate key (no
	//      slot left -> ErrCouponLimitExceeded).
	// On any failure the whole reserve, including the received increment, is
	// rolled back. It returns the issued coupon_user row on success.
	Reserve(ctx context.Context, couponID, userID int64, perUser int, now time.Time) (*IssuedCoupon, error)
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
// shared across processes and must not be used to persist real data. Reserve
// holds a single write lock so the conditional received increment and the seq
// allocation are atomic, standing in for the one InnoDB transaction the GORM
// adapter must open around the two layers.
type MemoryStore struct {
	mu     sync.RWMutex
	byID   map[int64]Coupon
	claims map[claimKey]map[int]*IssuedCoupon // (coupon_id,user_id) -> seq -> issued row
	nextID int64                              // coupon_user.id auto-increment
}

// claimKey is the composite prefix of the coupon_user three-column unique key
// (coupon_id, user_id) that groups one user's issued rows for one coupon.
type claimKey struct {
	couponID int64
	userID   int64
}

// NewMemoryStore returns an in-memory store seeded with the given coupons.
func NewMemoryStore(seed ...Coupon) *MemoryStore {
	m := &MemoryStore{
		byID:   make(map[int64]Coupon, len(seed)),
		claims: make(map[claimKey]map[int]*IssuedCoupon),
	}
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

// CountClaims implements Store.
func (m *MemoryStore) CountClaims(_ context.Context, couponID, userID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.claims[claimKey{couponID, userID}]), nil
}

// ListUserCoupons implements Store. It walks every issued row for userID and
// joins the coupon display fields (券名/面值/门槛/start_at/end_at) from byID;
// the coupon always exists for an issued row (Reserve only issues against a
// present coupon), so a missing coupon defensively yields empty display fields
// rather than dropping the row. Order is the map iteration order — the service
// sorts by id desc.
func (m *MemoryStore) ListUserCoupons(_ context.Context, userID int64) ([]UserCoupon, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []UserCoupon
	for key, slots := range m.claims {
		if key.userID != userID {
			continue
		}
		c, ok := m.byID[key.couponID]
		for _, issued := range slots {
			uc := UserCoupon{
				ID:       issued.ID,
				CouponID: issued.CouponID,
				Status:   issued.Status,
			}
			if ok {
				uc.Name = c.Name
				uc.Value = c.Value
				uc.MinPrice = c.MinPrice
				uc.StartAt = c.StartAt
				uc.EndAt = c.EndAt
			}
			out = append(out, uc)
		}
	}
	return out, nil
}

// Reserve implements Store. It applies the conditional received increment and
// the per-user seq allocation atomically under one lock; the received increment
// is rolled back (i.e. not performed) when the seq allocation fails.
func (m *MemoryStore) Reserve(_ context.Context, couponID, userID int64, perUser int, now time.Time) (*IssuedCoupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.byID[couponID]
	if !ok {
		return nil, ErrCouponNotFound
	}
	// v11 conditional update predicate `(total=0 OR received<total)`: the
	// update affects 0 rows when total>0 and received>=total.
	if c.Total != 0 && c.Received >= c.Total {
		return nil, ErrCouponNotAvailable
	}

	key := claimKey{couponID, userID}
	slots := m.claims[key]
	used := make([]int, 0, len(slots))
	for seq := range slots {
		used = append(used, seq)
	}
	seq, ok := nextSeq(used, perUser)
	if !ok {
		return nil, ErrCouponLimitExceeded
	}

	if slots == nil {
		slots = make(map[int]*IssuedCoupon, perUser)
		m.claims[key] = slots
	}
	m.nextID++
	issued := &IssuedCoupon{
		ID:        m.nextID,
		CouponID:  couponID,
		UserID:    userID,
		Seq:       seq,
		Status:    CouponUserStatusUnused,
		CreatedAt: now,
	}
	slots[seq] = issued
	c.Received++
	m.byID[couponID] = c

	return issued, nil
}

// Received returns the current received count of a coupon (test/dev helper).
func (m *MemoryStore) Received(couponID int64) (int64, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.byID[couponID]
	if !ok {
		return 0, false
	}
	return c.Received, true
}

// Issued returns the seq values issued for (couponID, userID) (test/dev helper).
func (m *MemoryStore) Issued(couponID, userID int64) []int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	slots := m.claims[claimKey{couponID, userID}]
	out := make([]int, 0, len(slots))
	for seq := range slots {
		out = append(out, seq)
	}
	sort.Ints(out)
	return out
}
