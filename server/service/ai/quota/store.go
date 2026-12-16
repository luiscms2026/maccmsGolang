package quota

import (
	"context"
	"sync"
)

// LedgerInput is what InsertLedger needs to write one charged ledger row. The
// Service has already applied the column caps and null-preserving truncation.
type LedgerInput struct {
	UserID    int64
	Day       int64
	Purpose   string
	Amount    int64
	RefType   *string
	RefID     *string
	CreatedAt string
}

// Ledger is one ai_member_quota_ledger row (read view). Refund needs UserID,
// Day and Amount to add the deduction back; the remaining fields round-trip for
// observability and tests.
type Ledger struct {
	ID         int64
	UserID     int64
	Day        int64
	Purpose    string
	Amount     int64
	RefType    *string
	RefID      *string
	Status     int8
	CreatedAt  string
	RefundedAt *string
}

// Tx is the transaction-scoped view handed to the Service's mutate callback
// inside Store.Transact. Charge runs its guarded conditional UPDATE + ledger
// insert atomically; Refund runs its guarded ledger transition + usage
// decrement atomically. The real adapter must perform each guarded step as a
// single conditional UPDATE (and inspect RowsAffected) — never read-then-write
// — so racing transactions serialize at the database level.
type Tx interface {
	// ChargeUsage performs the guarded deduction:
	//
	//	UPDATE ai_member_quota_usage SET used = used + ?, updated_at = ?
	//	 WHERE user_id = ? AND day = ? AND used + ? <= ?
	//
	// It returns whether exactly one row matched. A zero-row match means the
	// remaining balance is insufficient (or the day row is absent) and the
	// caller must NOT write a ledger.
	ChargeUsage(userID, day, amount, limit int64, updatedAt string) (bool, error)

	// InsertLedger writes one charged (status=1) ledger row and returns its id.
	InsertLedger(in LedgerInput) (int64, error)

	// FindLedger returns the ledger row by id, or found=false.
	FindLedger(ledgerID int64) (*Ledger, bool, error)

	// MarkRefunded performs the guarded 1→2 transition:
	//
	//	UPDATE ai_member_quota_ledger SET status = ?, refunded_at = ?
	//	 WHERE id = ? AND status = ?
	//
	// returning whether exactly one row matched (i.e. it was still charged). A
	// zero-row match means it was already refunded and must not be refunded
	// again.
	MarkRefunded(ledgerID int64, refundedAt string) (bool, error)

	// RefundUsage adds the amount back to the day's used, never below 0:
	//
	//	UPDATE ai_member_quota_usage
	//	   SET used = CASE WHEN used >= ? THEN used - ? ELSE 0 END, updated_at = ?
	//	 WHERE user_id = ? AND day = ?
	//
	// It is only reached after MarkRefunded matched exactly one row.
	RefundUsage(userID, day, amount int64, updatedAt string) error
}

// Store is the persistence boundary for the quota slice. The integrator binds
// it to the ai_member_quota_usage / ai_member_quota_ledger tables; tests use
// MemoryStore and a SQLite GormStore. The atomic conditional-update semantics
// are the contract: a real adapter must implement ChargeUsage / MarkRefunded
// each as one guarded UPDATE whose RowsAffected is the mutex.
type Store interface {
	// EnsureUsageRow inserts the day row when absent (INSERT IGNORE semantics).
	// v11 runs this OUTSIDE the charge transaction: concurrent INSERT IGNORE of
	// the same fresh primary key inside a transaction deadlocks (InnoDB 1213).
	// Once the row exists, the charge transaction only performs the guarded
	// UPDATE on it, so no insert-intention-lock cycle can form.
	EnsureUsageRow(ctx context.Context, userID, day int64, updatedAt string) error

	// UsedOn returns the current used value for (userID, day); a missing row
	// yields (0, nil).
	UsedOn(ctx context.Context, userID, day int64) (int64, error)

	// Transact runs fn inside a single transaction. Charge and Refund each run
	// their atomic steps inside fn; any error it returns rolls the transaction
	// back and is surfaced. The integrator wraps the commit in the shared
	// deadlock-retry (v11 DeadlockRetry); MemoryStore needs no retry because a
	// single mutex serializes every transaction.
	Transact(ctx context.Context, fn func(tx Tx) error) error
}

// usageKey is the (user_id, day) identity of one ai_member_quota_usage row.
type usageKey struct {
	userID int64
	day    int64
}

// MemoryStore is an in-memory Store for tests and local development only; it is
// not shared across processes and must not be used to persist real data. It
// faithfully emulates the atomic semantics the GORM adapter must provide: a
// single mutex serializes every transaction (standing in for the row lock), the
// guarded conditional updates check the expected `used + n <= limit` / `status
// = 1` precondition, and the two writes of a charge/refund are applied inside
// one locked section with rollback-on-error.
type MemoryStore struct {
	mu      sync.Mutex
	usage   map[usageKey]int64
	ledgers map[int64]*Ledger
	nextID  int64
}

// NewMemoryStore returns an empty in-memory Store. Ledger ids start at 1,
// mirroring the real auto-increment column (a returned id of 0 would otherwise
// be indistinguishable from "not charged" in Refund's `id <= 0` guard).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		usage:   make(map[usageKey]int64),
		ledgers: make(map[int64]*Ledger),
		nextID:  1,
	}
}

var _ Store = (*MemoryStore)(nil)

// EnsureUsageRow implements Store. It is a no-op when the day row already
// exists (INSERT IGNORE semantics).
func (m *MemoryStore) EnsureUsageRow(_ context.Context, userID, day int64, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := usageKey{userID: userID, day: day}
	if _, ok := m.usage[k]; !ok {
		m.usage[k] = 0
	}
	return nil
}

// UsedOn implements Store.
func (m *MemoryStore) UsedOn(_ context.Context, userID, day int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage[usageKey{userID: userID, day: day}], nil
}

// Transact implements Store. The whole callback runs under the store mutex, so
// the guarded charge/refund steps are atomic relative to any other MemoryStore
// operation. If fn returns an error the store state is restored to its
// pre-transaction snapshot, emulating the GORM adapter's rollback-on-error.
func (m *MemoryStore) Transact(_ context.Context, fn func(tx Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapUsage := m.cloneUsageLocked()
	snapLedgers := m.cloneLedgersLocked()
	snapNextID := m.nextID
	if err := fn(&memTx{m: m}); err != nil {
		m.usage = snapUsage
		m.ledgers = snapLedgers
		m.nextID = snapNextID
		return err
	}
	return nil
}

func (m *MemoryStore) cloneUsageLocked() map[usageKey]int64 {
	out := make(map[usageKey]int64, len(m.usage))
	for k, v := range m.usage {
		out[k] = v
	}
	return out
}

func (m *MemoryStore) cloneLedgersLocked() map[int64]*Ledger {
	out := make(map[int64]*Ledger, len(m.ledgers))
	for id, r := range m.ledgers {
		out[id] = cloneLedger(r)
	}
	return out
}

// memTx is the Tx view into a locked MemoryStore.
type memTx struct{ m *MemoryStore }

func (t *memTx) ChargeUsage(userID, day, amount, limit int64, _ string) (bool, error) {
	k := usageKey{userID: userID, day: day}
	used, ok := t.m.usage[k]
	if !ok {
		// The day row is normally ensured before the transaction; treat a
		// missing row as used=0 so a defensive direct call still behaves like
		// the SQL conditional update would on an existing row.
		used = 0
	}
	if used+amount > limit {
		return false, nil
	}
	t.m.usage[k] = used + amount
	return true, nil
}

func (t *memTx) InsertLedger(in LedgerInput) (int64, error) {
	id := t.m.nextID
	t.m.nextID++
	row := &Ledger{
		ID:        id,
		UserID:    in.UserID,
		Day:       in.Day,
		Purpose:   in.Purpose,
		Amount:    in.Amount,
		RefType:   cloneStringPtr(in.RefType),
		RefID:     cloneStringPtr(in.RefID),
		Status:    StatusCharged,
		CreatedAt: in.CreatedAt,
	}
	t.m.ledgers[id] = row
	return id, nil
}

func (t *memTx) FindLedger(ledgerID int64) (*Ledger, bool, error) {
	r, ok := t.m.ledgers[ledgerID]
	if !ok {
		return nil, false, nil
	}
	return cloneLedger(r), true, nil
}

func (t *memTx) MarkRefunded(ledgerID int64, refundedAt string) (bool, error) {
	r, ok := t.m.ledgers[ledgerID]
	if !ok || r.Status != StatusCharged {
		return false, nil
	}
	r.Status = StatusRefunded
	r.RefundedAt = &refundedAt
	return true, nil
}

func (t *memTx) RefundUsage(userID, day, amount int64, _ string) error {
	k := usageKey{userID: userID, day: day}
	used := t.m.usage[k]
	if used >= amount {
		used -= amount
	} else {
		used = 0
	}
	t.m.usage[k] = used
	return nil
}

// snapshotUsage returns a defensive copy of the used value for (userID, day).
// Test helper.
func (m *MemoryStore) snapshotUsage(userID, day int64) (int64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.usage[usageKey{userID: userID, day: day}]
	return v, ok
}

// snapshotLedger returns a defensive copy of the ledger by id, or nil. Test
// helper.
func (m *MemoryStore) snapshotLedger(ledgerID int64) *Ledger {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneLedger(m.ledgers[ledgerID])
}

// ledgerCount returns the number of ledger rows. Test helper.
func (m *MemoryStore) ledgerCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.ledgers)
}

// cloneLedger returns a defensive copy of a ledger row.
func cloneLedger(r *Ledger) *Ledger {
	if r == nil {
		return nil
	}
	c := *r
	c.RefType = cloneStringPtr(r.RefType)
	c.RefID = cloneStringPtr(r.RefID)
	c.RefundedAt = cloneStringPtr(r.RefundedAt)
	return &c
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
