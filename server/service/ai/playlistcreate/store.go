package playlistcreate

import (
	"context"
	"sync"
	"time"
)

// Row is the ai_playlist ⋈ ai_task join row used by the seeding / snapshot
// helpers and by ActiveCount. The ai_task status and updated_at columns are
// folded in (TaskStatus / TaskUpdatedAt) so the join and the stale-queued
// threshold can be exercised without a separate ai_task store.
type Row struct {
	TaskID        int64
	UserID        int64
	LedgerID      int64
	Mode          string
	Theme         string
	AnnexID       int64
	TypeIDs       string
	ItemCount     int
	Stage         *string
	CreatedAt     string
	TaskStatus    int8
	TaskUpdatedAt string
}

// MemoryStore is an in-memory Repository for tests and local development only;
// it is not shared across processes and must not be used to persist real data.
// It faithfully emulates the atomic semantics the GORM adapter must provide: a
// single mutex serializes every transaction (standing in for the member-row
// FOR UPDATE lock), ActiveCount reads and the enqueue / charge / insert writes
// happen inside one locked section, and a callback error rolls the whole
// transaction back — including the enqueued ai_task row, the quota usage and
// ledger row — so a mid-flight failure leaves no residual side effects.
//
// The enqueued-task inputs are kept in a separate map solely so tests can
// assert "no orphan ai_task row" after a rollback; the quota state (v11
// ai_member_quota_usage / ai_member_quota_ledger) is kept inside the store so
// Tx.Charge observes the same conditional-update semantics and rolls back
// together.
type MemoryStore struct {
	mu     sync.Mutex
	nextID int64
	rows   map[int64]*Row         // taskID -> ai_playlist ⋈ ai_task join row
	queued map[int64]EnqueueInput // taskID -> enqueued ai_task input (assertion hook)

	// Quota state (v11 ai_member_quota_usage / ai_member_quota_ledger), kept
	// inside the store so Tx.Charge observes the same conditional-update
	// semantics and rolls back together with the rest of the transaction.
	quotaEnabled bool
	quotaLimit   int
	quotaUsed    map[int64]int
	quotaLedgers map[int64]memoryLedger
	quotaNextID  int64

	// EnqueueErr, when non-nil, is returned by Tx.Enqueue.
	EnqueueErr error
	// ChargeErr, when non-nil, is returned by Tx.Charge (before any write).
	ChargeErr error
	// InsertErr, when non-nil, is returned by Tx.InsertPlaylist.
	InsertErr error

	// Now produces the timestamps used by Create (created_at) and by
	// ActiveCount's stale-queued threshold; override in tests. Defaults to
	// time.Now.
	Now func() time.Time
}

type memoryLedger struct {
	userID int64
	amount int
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

// SeedPlaylist inserts an arbitrary join row (bypassing Create) so tests can
// stage queued/running tasks for the concurrency path. Test/dev helper.
func (m *MemoryStore) SeedPlaylist(row Row) int64 {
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
	if row.TaskUpdatedAt == "" {
		row.TaskUpdatedAt = row.CreatedAt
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

// EnqueuedCount returns the number of enqueued ai_task rows. Test helper.
func (m *MemoryStore) EnqueuedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queued)
}

// Used returns the member's current used quota. Test helper.
func (m *MemoryStore) Used(userID int64) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quotaUsed[userID]
}

// LedgerCount returns the number of quota ledger rows written. Test helper.
func (m *MemoryStore) LedgerCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.quotaLedgers)
}

// RowCount returns the number of ai_playlist rows. Test helper.
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// Transact implements Repository. The whole callback runs under the store
// mutex, so LockMember (no-op), ActiveCount, Enqueue, Charge and InsertPlaylist
// are atomic relative to any other MemoryStore operation. If fn returns an
// error the entire store state — rows, enqueued tasks, quota usage and ledger
// rows — is restored to its pre-transaction snapshot, emulating the GORM
// adapter's rollback-on-error across all three tables.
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
	threshold := t.m.now().Add(-LeaseSeconds * time.Second).In(siteLocation).Format(DateTimeLayout)
	n := 0
	for _, r := range t.m.rows {
		if r.UserID != userID {
			continue
		}
		if r.TaskStatus == rawTaskProcessing {
			n++
			continue
		}
		// A queued task counts only while its updated_at is within the lease;
		// a stale queued task (left behind by a crashed worker) no longer pins
		// the member's concurrency (v11 activeCount, issue #2234).
		if r.TaskStatus == rawTaskQueued && r.TaskUpdatedAt >= threshold {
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
	t.m.quotaLedgers[id] = memoryLedger{userID: in.UserID, amount: amount}
	return id, nil
}

func (t *memTx) InsertPlaylist(_ context.Context, row PlaylistRow) error {
	if t.m.InsertErr != nil {
		return t.m.InsertErr
	}
	stage := row.Stage
	t.m.rows[row.TaskID] = &Row{
		TaskID:        row.TaskID,
		UserID:        row.UserID,
		LedgerID:      row.LedgerID,
		Mode:          row.Mode,
		Theme:         row.Theme,
		AnnexID:       row.AnnexID,
		TypeIDs:       row.TypeIDs,
		ItemCount:     row.ItemCount,
		Stage:         &stage,
		CreatedAt:     row.CreatedAt,
		TaskStatus:    rawTaskQueued,
		TaskUpdatedAt: row.CreatedAt,
	}
	return nil
}

// cloneRow returns a defensive copy of a row (the stage pointer is copied by
// value so mutation of the copy cannot reach the stored row).
func cloneRow(r *Row) *Row {
	if r == nil {
		return nil
	}
	c := *r
	c.Stage = cloneStringPtr(r.Stage)
	return &c
}
