package memberimage

import (
	"context"
	"sync"
	"time"
)

// MemoryStore is an in-memory Repository for tests and local development only;
// it is not shared across processes and must not be used to persist real data.
// It faithfully emulates the atomic semantics the GORM adapter must provide: a
// single mutex serializes every transaction (standing in for the member-row
// FOR UPDATE lock), ActiveCount reads and the enqueue / charge / insert writes
// happen inside one locked section, and a callback error rolls the whole
// transaction back — including the enqueued ai_task row, the quota usage and
// ledger row — so a mid-flight failure leaves no residual side effects.
//
// The ai_task status and result columns are folded into the stored rows (via
// Row.TaskStatus / Row.Result) so ActiveCount and the Show/Statuses join can be
// exercised without a separate ai_task store; the enqueued-task inputs are kept
// in a separate map solely so tests can assert "no orphan ai_task row" after a
// rollback.
type MemoryStore struct {
	mu     sync.Mutex
	nextID int64
	rows   map[int64]*Row         // taskID -> ai_member_image ⋈ ai_task join row
	queued map[int64]EnqueueInput // taskID -> enqueued ai_task input (assertion hook)

	// Quota state (v11 ai_member_quota_usage / ai_member_quota_ledger), kept
	// inside the store so Tx.Charge and Repository.Refund observe the same
	// conditional-update semantics and roll back together.
	quotaEnabled bool
	quotaLimit   int
	quotaUsed    map[int64]int
	quotaLedgers map[int64]memoryLedger
	quotaNextID  int64

	// EnqueueErr, when non-nil, is returned by Tx.Enqueue.
	EnqueueErr error
	// ChargeErr, when non-nil, is returned by Tx.Charge (before any write).
	ChargeErr error
	// InsertErr, when non-nil, is returned by Tx.InsertMemberImage.
	InsertErr error

	// Now produces the timestamps used when Create writes created_at; override
	// in tests. Defaults to time.Now.
	Now func() time.Time
}

type memoryLedger struct {
	userID int64
	amount int
	refund bool
}

// NewMemoryStore returns an empty in-memory Repository with Now = time.Now and
// quota disabled (v11 member_quota_enabled=false).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		rows:         make(map[int64]*Row),
		queued:       make(map[int64]EnqueueInput),
		quotaLimit:   1,
		quotaUsed:    make(map[int64]int),
		quotaLedgers: make(map[int64]memoryLedger),
		nextID:       1,
		quotaNextID:  1,
		Now:          time.Now,
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// SetQuotaEnabled toggles the quota switch (v11 member_quota_enabled).
func (m *MemoryStore) SetQuotaEnabled(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quotaEnabled = on
}

// SetQuotaLimit sets the per-member daily limit used by Tx.Charge (v11
// member_quota_daily).
func (m *MemoryStore) SetQuotaLimit(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quotaLimit = n
}

// SeedImage inserts an arbitrary join row (bypassing Create) so tests can stage
// queued/running/succeeded/failed tasks. Test/dev helper.
func (m *MemoryStore) SeedImage(row Row) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.TaskID == 0 {
		row.TaskID = m.nextID
	}
	if row.TaskID >= m.nextID {
		m.nextID = row.TaskID + 1
	}
	if row.CreatedAt == "" {
		row.CreatedAt = m.now().In(siteLocation).Format(DateTimeLayout)
	}
	m.rows[row.TaskID] = cloneRow(&row)
	return row.TaskID
}

// Snapshot returns a defensive copy of the row by task id, or nil. Test helper.
func (m *MemoryStore) Snapshot(taskID int64) *Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return nil
	}
	return cloneRow(r)
}

// Enqueued returns the enqueued ai_task input for taskID, or false when it is
// absent. Test helper for asserting no orphan task after a rollback.
func (m *MemoryStore) Enqueued(taskID int64) (EnqueueInput, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.queued[taskID]
	return in, ok
}

// Used returns the member's current used quota. Test helper.
func (m *MemoryStore) Used(userID int64) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quotaUsed[userID]
}

// LedgerRefunded reports whether the ledger id was refunded. Test helper.
func (m *MemoryStore) LedgerRefunded(ledgerID int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quotaLedgers[ledgerID].refund
}

// LedgerCount returns the number of quota ledger rows written. Test helper.
func (m *MemoryStore) LedgerCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.quotaLedgers)
}

// RowCount returns the number of ai_member_image rows. Test helper.
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// FindByID implements Repository.
func (m *MemoryStore) FindByID(_ context.Context, userID, taskID int64) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil || r.UserID != userID {
		return nil, nil
	}
	return cloneRow(r), nil
}

// ListByIDs implements Repository. Foreign/missing ids are omitted; the result
// preserves the input id order.
func (m *MemoryStore) ListByIDs(_ context.Context, userID int64, ids []int64) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Row, 0, len(ids))
	for _, id := range ids {
		r := m.rows[id]
		if r == nil || r.UserID != userID {
			continue
		}
		out = append(out, *cloneRow(r))
	}
	return out, nil
}

// LedgerID implements Repository. A missing row yields (0, nil).
func (m *MemoryStore) LedgerID(_ context.Context, taskID int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return 0, nil
	}
	return r.LedgerID, nil
}

// Refund implements Repository: the conditional update (status 1 → 2) refunds
// at most once. ledgerID <= 0, a missing row or an already-refunded row yields
// (false, nil) without touching any data.
func (m *MemoryStore) Refund(_ context.Context, ledgerID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ledgerID <= 0 {
		return false, nil
	}
	l, ok := m.quotaLedgers[ledgerID]
	if !ok || l.refund {
		return false, nil
	}
	l.refund = true
	m.quotaLedgers[ledgerID] = l
	if m.quotaUsed[l.userID] >= l.amount {
		m.quotaUsed[l.userID] -= l.amount
	} else {
		m.quotaUsed[l.userID] = 0
	}
	return true, nil
}

// Transact implements Repository. The whole callback runs under the store
// mutex, so LockMember (no-op), ActiveCount, Enqueue, Charge and
// InsertMemberImage are atomic relative to any other MemoryStore operation. If
// fn returns an error the entire store state — rows, enqueued tasks, quota
// usage and ledger rows — is restored to its pre-transaction snapshot,
// emulating the GORM adapter's rollback-on-error across all three tables.
func (m *MemoryStore) Transact(_ context.Context, fn func(tx Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := m.snapshotLocked()
	if err := fn(&memTx{m: m}); err != nil {
		m.restoreLocked(snap)
		return err
	}
	return nil
}

// storeSnapshot is the full mutable state captured before a transaction.
type storeSnapshot struct {
	nextID      int64
	rows        map[int64]*Row
	queued      map[int64]EnqueueInput
	quotaUsed   map[int64]int
	quotaLedger map[int64]memoryLedger
	quotaNextID int64
}

func (m *MemoryStore) snapshotLocked() storeSnapshot {
	return storeSnapshot{
		nextID:      m.nextID,
		rows:        m.cloneRowsLocked(),
		queued:      m.cloneQueuedLocked(),
		quotaUsed:   m.cloneUsedLocked(),
		quotaLedger: m.cloneLedgersLocked(),
		quotaNextID: m.quotaNextID,
	}
}

func (m *MemoryStore) restoreLocked(snap storeSnapshot) {
	m.nextID = snap.nextID
	m.rows = snap.rows
	m.queued = snap.queued
	m.quotaUsed = snap.quotaUsed
	m.quotaLedgers = snap.quotaLedger
	m.quotaNextID = snap.quotaNextID
}

func (m *MemoryStore) cloneRowsLocked() map[int64]*Row {
	out := make(map[int64]*Row, len(m.rows))
	for id, r := range m.rows {
		out[id] = cloneRow(r)
	}
	return out
}

func (m *MemoryStore) cloneQueuedLocked() map[int64]EnqueueInput {
	out := make(map[int64]EnqueueInput, len(m.queued))
	for id, in := range m.queued {
		out[id] = in
	}
	return out
}

func (m *MemoryStore) cloneUsedLocked() map[int64]int {
	out := make(map[int64]int, len(m.quotaUsed))
	for id, v := range m.quotaUsed {
		out[id] = v
	}
	return out
}

func (m *MemoryStore) cloneLedgersLocked() map[int64]memoryLedger {
	out := make(map[int64]memoryLedger, len(m.quotaLedgers))
	for id, l := range m.quotaLedgers {
		out[id] = l
	}
	return out
}

// memTx is the Tx view into a locked MemoryStore.
type memTx struct{ m *MemoryStore }

func (t *memTx) LockMember(context.Context, int64) error { return nil }

func (t *memTx) ActiveCount(_ context.Context, userID int64) (int, error) {
	n := 0
	for _, r := range t.m.rows {
		if r.UserID != userID {
			continue
		}
		if r.TaskStatus == rawTaskQueued || r.TaskStatus == rawTaskProcessing {
			n++
		}
	}
	return n, nil
}

func (t *memTx) Enqueue(_ context.Context, in EnqueueInput) (int64, error) {
	if t.m.EnqueueErr != nil {
		return 0, t.m.EnqueueErr
	}
	id := t.m.nextID
	t.m.nextID++
	t.m.queued[id] = in
	return id, nil
}

func (t *memTx) Charge(_ context.Context, in ChargeInput) (int64, error) {
	if t.m.ChargeErr != nil {
		return 0, t.m.ChargeErr
	}
	if !t.m.quotaEnabled {
		return 0, nil
	}
	amount := in.Amount
	if amount < 1 {
		amount = 1
	}
	if t.m.quotaUsed[in.UserID]+amount > t.m.quotaLimit {
		return 0, ErrQuotaExceeded
	}
	t.m.quotaUsed[in.UserID] += amount
	id := t.m.quotaNextID
	t.m.quotaNextID++
	t.m.quotaLedgers[id] = memoryLedger{userID: in.UserID, amount: amount, refund: false}
	return id, nil
}

func (t *memTx) InsertMemberImage(_ context.Context, row MemberImageRow) error {
	if t.m.InsertErr != nil {
		return t.m.InsertErr
	}
	t.m.rows[row.TaskID] = &Row{
		TaskID:     row.TaskID,
		UserID:     row.UserID,
		LedgerID:   row.LedgerID,
		ThreadID:   cloneStringPtr(row.ThreadID),
		CreatedAt:  row.CreatedAt,
		TaskStatus: rawTaskQueued,
		Result:     "",
	}
	return nil
}

// cloneRow returns a defensive copy of a row (the thread id pointer is copied
// by value so mutation of the copy cannot reach the stored row).
func cloneRow(r *Row) *Row {
	if r == nil {
		return nil
	}
	c := *r
	c.ThreadID = cloneStringPtr(r.ThreadID)
	return &c
}
