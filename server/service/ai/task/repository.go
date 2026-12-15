package task

import (
	"context"
	"sync"
	"time"
)

// createdLayout is the ai_task created_at / updated_at format (PHP
// date('Y-m-d H:i:s')).
const createdLayout = "2006-01-02 15:04:05"

// MemoryRepository is an in-memory Repository for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the conditional-update semantics the GORM
// adapter must provide: every Mark* transition matches 0 rows when the task is
// not in the expected old status, and a mutex makes each transition atomic so
// concurrent claims of the same queued row yield exactly one winner.
type MemoryRepository struct {
	mu     sync.Mutex
	rows   map[int64]*Task
	nextID int64

	// Now produces the created_at / updated_at timestamps; override in tests.
	// Defaults to time.Now.
	Now func() time.Time

	// InsertErr, when non-nil, is returned by Insert (for failure-branch tests).
	InsertErr error
	// FindErr, when non-nil, is returned by Find.
	FindErr error
	// MarkErr, when non-nil, is returned by MarkProcessing / MarkDone /
	// MarkFailed / RecordTransientError.
	MarkErr error
}

// NewMemoryRepository returns an empty in-memory Repository with Now =
// time.Now.
func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		rows:   make(map[int64]*Task),
		nextID: 1,
		Now:    time.Now,
	}
}

func (m *MemoryRepository) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Insert implements Repository: it writes a queued row (status=0, attempts=0)
// with both timestamps set to now, and returns its assigned id.
func (m *MemoryRepository) Insert(_ context.Context, in EnqueueInput) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.InsertErr != nil {
		return 0, m.InsertErr
	}
	ts := m.now().Format(createdLayout)
	id := m.nextID
	m.nextID++
	m.rows[id] = &Task{
		ID:              id,
		Status:          StatusQueued,
		Attempts:        0,
		Scope:           in.Scope,
		Driver:          in.Driver,
		Model:           in.Model,
		Prompt:          in.Prompt,
		PromptVersion:   in.PromptVersion,
		MaxOutputTokens: in.MaxOutputTokens,
		SystemPrompt:    in.SystemPrompt,
		TaskKind:        in.TaskKind,
		Context:         in.Context,
		Params:          in.Params,
		CreatedAt:       ts,
		UpdatedAt:       ts,
	}
	return id, nil
}

// Find implements Repository.
func (m *MemoryRepository) Find(_ context.Context, id int64) (*Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FindErr != nil {
		return nil, false, m.FindErr
	}
	row, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	cp := *row
	return &cp, true, nil
}

// MarkProcessing implements Repository: the guarded queued→processing claim.
func (m *MemoryRepository) MarkProcessing(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.MarkErr != nil {
		return false, m.MarkErr
	}
	row, ok := m.rows[id]
	if !ok || row.Status != StatusQueued {
		return false, nil
	}
	row.Status = StatusProcessing
	row.UpdatedAt = m.now().Format(createdLayout)
	return true, nil
}

// MarkDone implements Repository: the guarded processing→done completion.
func (m *MemoryRepository) MarkDone(_ context.Context, id int64, out DoneInput) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.MarkErr != nil {
		return false, m.MarkErr
	}
	row, ok := m.rows[id]
	if !ok || row.Status != StatusProcessing {
		return false, nil
	}
	row.Status = StatusDone
	row.Output = out.Output
	row.OutputTokens = out.OutputTokens
	row.CostCents = out.CostCents
	if out.Result != nil {
		row.Result = *out.Result
	}
	row.UpdatedAt = m.now().Format(createdLayout)
	return true, nil
}

// MarkFailed implements Repository: the guarded processing→failed transition.
func (m *MemoryRepository) MarkFailed(_ context.Context, id int64, reason string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.MarkErr != nil {
		return false, m.MarkErr
	}
	row, ok := m.rows[id]
	if !ok || row.Status != StatusProcessing {
		return false, nil
	}
	row.Status = StatusFailed
	row.Error = reason
	row.UpdatedAt = m.now().Format(createdLayout)
	return true, nil
}

// RecordTransientError implements Repository: it records a retryable failure
// on a processing task without changing its status, and increments attempts.
func (m *MemoryRepository) RecordTransientError(_ context.Context, id int64, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.MarkErr != nil {
		return m.MarkErr
	}
	row, ok := m.rows[id]
	if !ok || row.Status != StatusProcessing {
		return nil
	}
	row.Error = reason
	row.Attempts++
	row.UpdatedAt = m.now().Format(createdLayout)
	return nil
}

// ClaimRetry implements retryClaimer: the CAS that hands a retry-waiting
// processing task to exactly one worker. The expected old state is
// status=processing, attempts=expectedAttempts and error=expectedError; the
// winner clears error (the task is now actively being retried) and updates the
// timestamp. Concurrent duplicates match 0 rows and skip the work.
func (m *MemoryRepository) ClaimRetry(_ context.Context, id int64, expectedAttempts int, expectedError string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.MarkErr != nil {
		return false, m.MarkErr
	}
	row, ok := m.rows[id]
	if !ok || row.Status != StatusProcessing || row.Attempts != expectedAttempts || row.Error != expectedError {
		return false, nil
	}
	row.Error = ""
	row.UpdatedAt = m.now().Format(createdLayout)
	return true, nil
}

// snapshot returns a defensive copy of the task with the given id (for tests).
func (m *MemoryRepository) snapshot(id int64) (*Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[id]
	if !ok {
		return nil, false
	}
	cp := *row
	return &cp, true
}
