package sms

import (
	"context"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store and Queue double for tests and local
// development. It is not shared across processes and must not be used to
// persist real data. It models the msg-table semantics faithfully: the
// verification flow only sees unconsumed type=1 rows, InvalidateOldCodes
// supersedes every unconsumed (target, scene) row, and FindLatestUnconsumed
// picks the highest id.
type MemoryStore struct {
	mu   sync.Mutex
	rows []MsgRow
	next int64

	jobs []SendJob
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{next: 1}
}

// InvalidateOldCodes implements Store.
func (m *MemoryStore) InvalidateOldCodes(_ context.Context, target, scene string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		r := &m.rows[i]
		if r.Type == TypeSMS && r.Target == target && r.Scene == scene && r.ConsumedAt == nil {
			t := at
			r.ConsumedAt = &t
		}
	}
	return nil
}

// Insert implements Store.
func (m *MemoryStore) Insert(_ context.Context, row MsgRow) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row.ID = m.next
	m.next++
	m.rows = append(m.rows, row)
	return row.ID, nil
}

// FindLatestUnconsumed implements Store (highest id among matches).
func (m *MemoryStore) FindLatestUnconsumed(_ context.Context, target, scene string) (*MsgRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found *MsgRow
	for i := range m.rows {
		r := &m.rows[i]
		if r.Type == TypeSMS && r.Target == target && r.Scene == scene && r.ConsumedAt == nil {
			if found == nil || r.ID > found.ID {
				found = r
			}
		}
	}
	if found == nil {
		return nil, false, nil
	}
	cp := *found
	return &cp, true, nil
}

// MarkConsumed implements Store.
func (m *MemoryStore) MarkConsumed(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == id {
			t := at
			m.rows[i].ConsumedAt = &t
			return nil
		}
	}
	return nil
}

// SetAttempts implements Store.
func (m *MemoryStore) SetAttempts(_ context.Context, id int64, attempts int, consume bool, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == id {
			m.rows[i].Attempts = attempts
			if consume {
				t := at
				m.rows[i].ConsumedAt = &t
			}
			return nil
		}
	}
	return nil
}

// MarkSent implements Store.
func (m *MemoryStore) MarkSent(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == id {
			m.rows[i].Status = StatusSent
			return nil
		}
	}
	return nil
}

// MarkFailed implements Store.
func (m *MemoryStore) MarkFailed(_ context.Context, id int64, content string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].ID == id {
			m.rows[i].Content = content
			return nil
		}
	}
	return nil
}

// PushSMS implements Queue: record the job in memory (no real enqueue).
func (m *MemoryStore) PushSMS(_ context.Context, job SendJob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobs = append(m.jobs, job)
	return nil
}

// Snapshot returns defensive copies of the stored rows and queued jobs, for
// test assertions.
func (m *MemoryStore) Snapshot() ([]MsgRow, []SendJob) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := append([]MsgRow(nil), m.rows...)
	jobs := make([]SendJob, len(m.jobs))
	for i, j := range m.jobs {
		jobs[i] = SendJob{MsgID: j.MsgID, To: j.To, TemplateCode: j.TemplateCode, Params: cloneParams(j.Params)}
	}
	return rows, jobs
}

// Jobs returns the queued jobs in enqueue order (test convenience).
func (m *MemoryStore) Jobs() []SendJob {
	_, jobs := m.Snapshot()
	return jobs
}

func cloneParams(p map[string]string) map[string]string {
	if p == nil {
		return nil
	}
	out := make(map[string]string, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}
