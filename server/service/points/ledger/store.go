package ledger

import (
	"context"
	"sort"
	"sync"
	"time"
)

// DeltaOp describes one signed points mutation (v11 record()'s transaction).
// IdempotencyKey is the full `{bizType}:{uid}:{callerKey}` key already built by
// the service via BuildIdempotencyKey.
type DeltaOp struct {
	UID            int64
	BizType        string
	IdempotencyKey string
	Delta          int64 // signed; negative deducts via the conditional update
	BizID          string
	Remark         string
}

// NoteOp describes a zero-delta note write (v11 recordNote()), which leaves
// user.points untouched and records balance_after as the current balance.
type NoteOp struct {
	UID            int64
	BizType        string
	IdempotencyKey string
	BizID          string
	Remark         string
}

// SettleOp describes a frozen settle (v11 settleFrozen()): Amount is removed
// from user.points_froze and one ledger row with delta = -Amount is written.
// user.points is not changed; balance_after is its unchanged snapshot.
type SettleOp struct {
	UID            int64
	BizType        string
	IdempotencyKey string
	Amount         int64 // positive; the written delta is -Amount
	BizID          string
	Remark         string
}

// Result is the outcome of an atomic ledger mutation. Replay is true when an
// already-committed row for the same idempotency key was returned instead of a
// fresh write (the service surfaces it as Entry.IdempotentReplay).
type Result struct {
	Entry  Entry
	Replay bool
}

// Store is the persistence boundary for this slice. Each method is one
// database transaction mirroring v11 PointsLedgerService: the conditional
// update and the ledger insert are atomic, and a duplicate idempotency key
// rolls back the tentative points change and returns the already-committed row
// (Replay=true). A GORM adapter implements Store in the integration layer;
// MemoryStore backs tests and local dev.
type Store interface {
	// ApplyDelta atomically applies a signed delta and writes one ledger row.
	// A deduction whose conditional update matches 0 rows returns
	// ErrInsufficientBalance (account exists) or ErrNotFound (no account); a
	// credit to a missing account returns ErrNotFound.
	ApplyDelta(ctx context.Context, op DeltaOp) (Result, error)

	// ApplyNote atomically writes a zero-delta note row, returning ErrNotFound
	// when the account does not exist.
	ApplyNote(ctx context.Context, op NoteOp) (Result, error)

	// Freeze moves amount from user.points to user.points_froze with a
	// points >= amount guard. No ledger row is written. Returns
	// ErrInsufficientBalance or ErrNotFound.
	Freeze(ctx context.Context, uid, amount int64) error

	// Unfreeze moves amount from user.points_froze back to user.points with a
	// points_froze >= amount guard. No ledger row is written. A 0-row match
	// (missing account or insufficient frozen) returns ErrInternal — the
	// caller's own status guard should have prevented it.
	Unfreeze(ctx context.Context, uid, amount int64) error

	// SettleFrozen removes amount from user.points_froze and writes one
	// negative ledger row, atomically. A 0-row match returns ErrInternal.
	SettleFrozen(ctx context.Context, op SettleOp) (Result, error)

	// Balance returns the user's available points, or ErrNotFound.
	Balance(ctx context.Context, uid int64) (int64, error)

	// FindByIdempotencyKey returns the committed row for fullKey, or
	// (nil, nil) when none exists. It backs IsReplay and is a read-only,
	// non-locking lookup.
	FindByIdempotencyKey(ctx context.Context, fullKey string) (*Entry, error)
}

// createdLayout is the points_log.created_at format (PHP date('Y-m-d H:i:s')).
const createdLayout = "2006-01-02 15:04:05"

// MemoryStore also backs the read-only List path.
var _ LedgerLister = (*MemoryStore)(nil)

// account is one user's two-column points state (user.points / user.points_froze).
type account struct {
	points int64
	frozen int64
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It faithfully emulates the atomic semantics the GORM
// adapter must provide: conditional updates, single-transaction
// write+insert, and duplicate-idempotency-key replay.
type MemoryStore struct {
	mu       sync.Mutex
	accounts map[int64]*account
	rows     map[int64]Entry
	byKey    map[string]int64 // full idempotency key -> ledger row id
	nextID   int64

	// Now produces the created_at timestamp; override in tests. Defaults to
	// time.Now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Store with Now = time.Now.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		accounts: make(map[int64]*account),
		rows:     make(map[int64]Entry),
		byKey:    make(map[string]int64),
		nextID:   1,
		Now:      time.Now,
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// SeedUser sets the account for uid to (points, frozen). It is a test/dev
// helper for pre-seeding balances.
func (m *MemoryStore) SeedUser(uid, points, frozen int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accounts[uid] = &account{points: points, frozen: frozen}
}

// ApplyDelta implements Store.
func (m *MemoryStore) ApplyDelta(_ context.Context, op DeltaOp) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if id, ok := m.byKey[op.IdempotencyKey]; ok {
		return Result{Entry: m.rows[id], Replay: true}, nil
	}

	acct, ok := m.accounts[op.UID]
	if !ok {
		return Result{}, ErrNotFound
	}
	if op.Delta < 0 {
		if amount := -op.Delta; acct.points < amount {
			return Result{}, ErrInsufficientBalance
		}
	}
	acct.points += op.Delta

	entry := m.recordLocked(Entry{
		UserID:       op.UID,
		Delta:        op.Delta,
		BalanceAfter: acct.points,
		BizType:      op.BizType,
		BizID:        op.BizID,
		Remark:       op.Remark,
	}, op.IdempotencyKey)
	return Result{Entry: entry}, nil
}

// ApplyNote implements Store.
func (m *MemoryStore) ApplyNote(_ context.Context, op NoteOp) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if id, ok := m.byKey[op.IdempotencyKey]; ok {
		return Result{Entry: m.rows[id], Replay: true}, nil
	}

	acct, ok := m.accounts[op.UID]
	if !ok {
		return Result{}, ErrNotFound
	}

	entry := m.recordLocked(Entry{
		UserID:       op.UID,
		Delta:        0,
		BalanceAfter: acct.points,
		BizType:      op.BizType,
		BizID:        op.BizID,
		Remark:       op.Remark,
	}, op.IdempotencyKey)
	return Result{Entry: entry}, nil
}

// Freeze implements Store.
func (m *MemoryStore) Freeze(_ context.Context, uid, amount int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	acct, ok := m.accounts[uid]
	if !ok {
		return ErrNotFound
	}
	if acct.points < amount {
		return ErrInsufficientBalance
	}
	acct.points -= amount
	acct.frozen += amount
	return nil
}

// Unfreeze implements Store.
func (m *MemoryStore) Unfreeze(_ context.Context, uid, amount int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	acct, ok := m.accounts[uid]
	if !ok || acct.frozen < amount {
		return ErrInternal
	}
	acct.frozen -= amount
	acct.points += amount
	return nil
}

// SettleFrozen implements Store.
func (m *MemoryStore) SettleFrozen(_ context.Context, op SettleOp) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if id, ok := m.byKey[op.IdempotencyKey]; ok {
		return Result{Entry: m.rows[id], Replay: true}, nil
	}

	acct, ok := m.accounts[op.UID]
	if !ok || acct.frozen < op.Amount {
		return Result{}, ErrInternal
	}
	acct.frozen -= op.Amount

	entry := m.recordLocked(Entry{
		UserID:       op.UID,
		Delta:        -op.Amount,
		BalanceAfter: acct.points,
		BizType:      op.BizType,
		BizID:        op.BizID,
		Remark:       op.Remark,
	}, op.IdempotencyKey)
	return Result{Entry: entry}, nil
}

// Balance implements Store.
func (m *MemoryStore) Balance(_ context.Context, uid int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	acct, ok := m.accounts[uid]
	if !ok {
		return 0, ErrNotFound
	}
	return acct.points, nil
}

// FindByIdempotencyKey implements Store.
func (m *MemoryStore) FindByIdempotencyKey(_ context.Context, fullKey string) (*Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id, ok := m.byKey[fullKey]
	if !ok {
		return nil, nil
	}
	e := m.rows[id]
	return &e, nil
}

// ListEntries implements LedgerLister: every in-memory row for uid, in no
// particular order. Rows are stored with CreatedAt already in the
// createdLayout literal, so no normalization is needed here. The caller holds
// no lock; the returned entries are defensive copies.
func (m *MemoryStore) ListEntries(_ context.Context, uid int64) ([]Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Entry, 0)
	for _, r := range m.rows {
		if r.UserID == uid {
			out = append(out, r)
		}
	}
	return out, nil
}

// recordLocked assigns the next ledger id, stores the row and indexes its
// idempotency key. Callers must hold m.mu.
func (m *MemoryStore) recordLocked(e Entry, fullKey string) Entry {
	e.ID = m.nextID
	e.CreatedAt = m.now().Format(createdLayout)
	m.nextID++
	m.rows[e.ID] = e
	m.byKey[fullKey] = e.ID
	return e
}

// Rows returns a defensive copy of every persisted ledger row in ascending id
// order, for test assertions.
func (m *MemoryStore) Rows() []Entry {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Entry, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RowCount returns the number of persisted ledger rows.
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// Account returns the (points, frozen) snapshot for uid and whether it exists.
func (m *MemoryStore) Account(uid int64) (points, frozen int64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acct, ok := m.accounts[uid]
	if !ok {
		return 0, 0, false
	}
	return acct.points, acct.frozen, true
}
