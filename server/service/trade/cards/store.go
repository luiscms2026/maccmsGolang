package cards

import (
	"context"
	"strings"
	"sync"
)

// Store is the persistence boundary for the redeem slice. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// FindByNo returns the card with the given number. The lookup is
	// case-insensitive (the `no` column is `_ci` collation in v11). It returns
	// (nil, nil) when no such card exists; the service folds that into
	// ErrCardInvalid for anti-probe parity.
	FindByNo(ctx context.Context, no string) (*Card, error)
	// Consume atomically consumes the card and runs credit inside the same
	// transaction, mirroring v11 CardService::redeem's Db::transaction:
	//
	//   UPDATE card SET use_status=1, sale_status=1, user_id=?, used_at=?
	//   WHERE no=? AND use_status=0
	//
	// It returns false (with a nil error) when zero rows were affected — the
	// card was already consumed (use_status != 0) and credit must not be
	// called. Otherwise it invokes credit with a context carrying the active
	// transaction (the adapter implements Ledger.Credit against that tx). If
	// credit returns an error, Consume rolls back the card update and returns
	// that error unchanged. The no argument is the canonical stored number.
	Consume(ctx context.Context, no string, userID uint64, usedAt string, credit func(context.Context) error) (bool, error)
}

// Ledger is the points-ledger credit boundary (v11 PointsLedgerService::record
// with bizType=card_redeem). The 18-domain adapter implements it; this package
// only declares the minimal credit contract the redeem path needs. Store.Consume
// invokes it with a transaction-bearing context and rolls the card update back
// when it returns a non-nil error.
//
// idempotencyKey is the v11 dedup key ('card:<no>') and bizID the bare card
// number <no>, so the adapter maps 1:1 to the 18-domain ledger's
// Record(ctx, int64(userID), bizType, idempotencyKey, points, bizID, remark).
type Ledger interface {
	Credit(ctx context.Context, userID uint64, bizType, idempotencyKey, bizID string, points int64) error
}

// Limiter is the injected rate limiter (v11 SocialRateLimiter::assert). A
// non-nil error from Assert means the identity exceeded the fixed window; the
// service maps it to ErrTooManyRequests. Max or Window <= 0 means "no limit"
// and is the limiter implementation's concern (v11 assert returns early).
type Limiter interface {
	Assert(domain, identity string, max, window int) error
}

// noopLimiter is the nil-limiter fallback: never blocks.
type noopLimiter struct{}

func (noopLimiter) Assert(_, _ string, _, _ int) error { return nil }

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. FindByNo is case-insensitive and Consume is atomic
// (mutex-guarded), so it faithfully models the `WHERE use_status=0` conditional
// update's mutual exclusion and transaction rollback under concurrent redeem.
type MemoryStore struct {
	mu    sync.Mutex
	cards map[string]*Card  // canonical No -> card
	index map[string]string // strings.ToLower(No) -> canonical No
}

// NewMemoryStore returns an in-memory store seeded with the given cards. Cards
// are stored by their canonical No; duplicate Nos (case-insensitively) last
// wins, mirroring the uk_no unique index.
func NewMemoryStore(seed ...Card) *MemoryStore {
	m := &MemoryStore{
		cards: make(map[string]*Card, len(seed)),
		index: make(map[string]string, len(seed)),
	}
	for _, c := range seed {
		m.seed(c)
	}
	return m
}

func (m *MemoryStore) seed(c Card) {
	cp := c
	m.cards[cp.No] = &cp
	m.index[strings.ToLower(cp.No)] = cp.No
}

// FindByNo implements Store, returning a defensive copy.
func (m *MemoryStore) FindByNo(_ context.Context, no string) (*Card, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	canonical, ok := m.index[strings.ToLower(no)]
	if !ok {
		return nil, nil
	}
	c := m.cards[canonical]
	cp := *c
	return &cp, nil
}

// Consume implements Store: under one lock it checks the conditional
// predicate use_status=0, invokes the credit callback, and only commits the
// card mutation if the callback succeeds (standing in for one InnoDB
// transaction that rolls the card update back on a ledger error).
func (m *MemoryStore) Consume(ctx context.Context, no string, userID uint64, usedAt string, credit func(context.Context) error) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cards[no]
	if !ok || c.UseStatus != 0 {
		return false, nil
	}
	if credit != nil {
		if err := credit(ctx); err != nil {
			return false, err
		}
	}
	c.UseStatus = 1
	c.SaleStatus = 1
	c.UserID = userID
	c.UsedAt = usedAt
	return true, nil
}

// Snapshot returns a defensive copy of every stored card, for test assertions.
// Cards are returned in no guaranteed order.
func (m *MemoryStore) Snapshot() []Card {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Card, 0, len(m.cards))
	for _, c := range m.cards {
		out = append(out, *c)
	}
	return out
}

// countingLimiter is a test/dev Limiter that implements v11 assert's fixed
// window: max<=0 or window<=0 means unlimited; otherwise the Nth call for the
// same (domain, identity) succeeds while N <= max and fails afterwards. It is
// not shared across processes.
type countingLimiter struct {
	mu     sync.Mutex
	counts map[string]int
}

// newCountingLimiter returns an empty counting limiter.
func newCountingLimiter() *countingLimiter {
	return &countingLimiter{counts: make(map[string]int)}
}

func (c *countingLimiter) Assert(domain, identity string, max, window int) error {
	if max <= 0 || window <= 0 {
		return nil
	}
	key := domain + ":" + identity
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[key]++
	if c.counts[key] > max {
		return ErrTooManyRequests
	}
	return nil
}
