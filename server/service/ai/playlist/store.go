package playlist

import (
	"context"
	"sync"
	"time"
)

// MemoryStore is an in-memory Repository for tests and local development only;
// it is not shared across processes and must not be used to persist real data.
// It faithfully emulates the atomic semantics the GORM adapter must provide: a
// single mutex serializes every transition, the ai_task status transitions are
// guarded by the expected old status (cancel only touches queued/processing,
// reclaim only touches queued), and IsActive checks both the processing status
// and the absence of canceled_at.
//
// The ai_task status/error/result/updated_at columns are folded into the stored
// rows (via Row.TaskStatus / Row.TaskError / Row.TaskResult / Row.TaskUpdatedAt)
// so the join reads and conditional transitions can be exercised without a
// separate ai_task store.
type MemoryStore struct {
	mu     sync.Mutex
	nextID int64
	rows   map[int64]*Row // taskID -> join row

	// Now produces the timestamps used by SeedRow when a timestamp is omitted;
	// override in tests. Defaults to time.Now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Repository with Now = time.Now.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		rows:   make(map[int64]*Row),
		nextID: 1,
		Now:    time.Now,
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *MemoryStore) nowString() string {
	return m.now().In(siteLocation).Format(DateTimeLayout)
}

// SeedRow inserts an arbitrary join row (bypassing any request-side flow) so
// tests can stage queued/running/succeeded/failed/canceled tasks. Test/dev
// helper.
func (m *MemoryStore) SeedRow(row Row) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.TaskID == 0 {
		row.TaskID = m.nextID
	}
	if row.TaskID >= m.nextID {
		m.nextID = row.TaskID + 1
	}
	if row.CreatedAt == "" {
		row.CreatedAt = m.nowString()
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

// FindByTaskID implements Repository.
func (m *MemoryStore) FindByTaskID(_ context.Context, taskID int64) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return nil, nil
	}
	return cloneRow(r), nil
}

// FindOwned implements Repository. A foreign or missing id yields (nil, nil).
func (m *MemoryStore) FindOwned(_ context.Context, userID, taskID int64) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil || r.UserID != userID {
		return nil, nil
	}
	return cloneRow(r), nil
}

// IsActive implements Repository: the task is active when its ai_task status is
// processing and its ai_playlist.canceled_at is unset.
func (m *MemoryStore) IsActive(_ context.Context, taskID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return false, nil
	}
	return r.TaskStatus == rawTaskProcessing && r.CanceledAt == nil, nil
}

// SetStage implements Repository.
func (m *MemoryStore) SetStage(_ context.Context, taskID int64, stage Stage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return nil
	}
	s := string(stage)
	r.Stage = &s
	return nil
}

// CancelActive implements Repository: the guarded cancel transition
// (queued/processing → failed with error=canceled) plus the canceled_at stamp.
func (m *MemoryStore) CancelActive(_ context.Context, taskID int64, now string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return false, nil
	}
	if r.TaskStatus != rawTaskQueued && r.TaskStatus != rawTaskProcessing {
		return false, nil
	}
	r.TaskStatus = rawTaskFailed
	r.TaskError = ErrorCanceled
	r.TaskUpdatedAt = now
	r.CanceledAt = &now
	return true, nil
}

// ReclaimStale implements Repository: the guarded queued→failed(stale_queued)
// transition.
func (m *MemoryStore) ReclaimStale(_ context.Context, taskID int64, now string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[taskID]
	if r == nil {
		return false, nil
	}
	if r.TaskStatus != rawTaskQueued {
		return false, nil
	}
	r.TaskStatus = rawTaskFailed
	r.TaskError = ErrorStaleQueued
	r.TaskUpdatedAt = now
	return true, nil
}

// ListStaleQueued implements Repository: the member's queued tasks whose
// updated_at is strictly older than threshold.
func (m *MemoryStore) ListStaleQueued(_ context.Context, userID int64, threshold string) ([]StaleRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []StaleRow
	for _, r := range m.rows {
		if r.UserID != userID || r.TaskStatus != rawTaskQueued {
			continue
		}
		if r.TaskUpdatedAt < threshold {
			out = append(out, StaleRow{TaskID: r.TaskID, LedgerID: r.LedgerID})
		}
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

// cloneRow returns a defensive copy of a row (pointer fields are copied by
// value so mutation of the copy cannot reach the stored row).
func cloneRow(r *Row) *Row {
	if r == nil {
		return nil
	}
	c := *r
	c.Stage = cloneStringPtr(r.Stage)
	c.CanceledAt = cloneStringPtr(r.CanceledAt)
	return &c
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// MemoryQuota is an in-memory Quota for tests and local dev. It emulates the
// conditional-update semantics the real memberquota slice must provide: Refund
// returns true only on the first call for a given ledger id (status 1 → 2),
// never twice. Ledgers are registered via SeedLedger (standing in for the
// creation-time Charge performed by the request-side Create slice). It is not
// shared across processes and must not be used to persist real data.
type MemoryQuota struct {
	mu      sync.Mutex
	used    map[int64]int
	ledgers map[int64]memoryLedger
}

type memoryLedger struct {
	userID int64
	amount int
	refund bool
}

// NewMemoryQuota returns an empty quota store.
func NewMemoryQuota() *MemoryQuota {
	return &MemoryQuota{
		used:    make(map[int64]int),
		ledgers: make(map[int64]memoryLedger),
	}
}

// SeedLedger registers a charged ledger (ledgerID, userID, amount) so Refund
// can be exercised against it; it also marks the user's used quota. Test helper.
func (q *MemoryQuota) SeedLedger(ledgerID, userID int64, amount int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ledgers[ledgerID] = memoryLedger{userID: userID, amount: amount, refund: false}
	q.used[userID] += amount
}

// Refund implements Quota: the conditional update (status 1 → 2) refunds at
// most once. ledgerID <= 0, a missing row or an already-refunded row yields
// (false, nil) without touching any data.
func (q *MemoryQuota) Refund(_ context.Context, ledgerID int64) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if ledgerID <= 0 {
		return false, nil
	}
	l, ok := q.ledgers[ledgerID]
	if !ok || l.refund {
		return false, nil
	}
	l.refund = true
	q.ledgers[ledgerID] = l
	if q.used[l.userID] >= l.amount {
		q.used[l.userID] -= l.amount
	} else {
		q.used[l.userID] = 0
	}
	return true, nil
}

// Used returns the member's current used quota. Test helper.
func (q *MemoryQuota) Used(userID int64) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.used[userID]
}

// LedgerRefunded reports whether the ledger id was refunded. Test helper.
func (q *MemoryQuota) LedgerRefunded(ledgerID int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.ledgers[ledgerID].refund
}
