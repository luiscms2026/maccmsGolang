package annextool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// previewRowsDisplayLimit mirrors v11 PREVIEW_ROWS_DISPLAY_LIMIT: the task
// detail view shows at most this many candidate rows.
const previewRowsDisplayLimit = 200

// CandidateRow is one annex_tool_task_row: the preview's per-row candidate,
// traced individually so the execute phase can re-check and skip safely.
type CandidateRow struct {
	ID      int64  // annex_tool_task_row.id (assigned when persisted)
	AnnexID *int64 // nil = null (init/scan rows have no annex row yet)
	Disk    string
	Path    string
}

// TaskView is one annex_tool_task row plus its candidate rows (v11
// previewDetail shape).
type TaskView struct {
	ID                 int64
	Type               string
	Status             Status
	CandidateCount     *int64
	Truncated          bool
	ConfirmFingerprint string
	ErrorMessage       string
	CreatedAt          time.Time
	StartedAt          *time.Time
	FinishedAt         *time.Time
	Rows               []CandidateRow
}

// ExecView is one annex_tool_execution row (v11 executionDetail shape).
type ExecView struct {
	ID                  int64
	Type                string
	Status              Status
	TaskID              int64
	ConfirmFingerprint  string // the preview fingerprint this execution was validated against
	TotalCandidateCount int
	ProcessedCount      *int
	SkippedCount        *int
	ErrorMessage        string
	CreatedBy           *int64
	CreatedAt           time.Time
	StartedAt           *time.Time
	FinishedAt          *time.Time
}

// ToolStore is the persistence boundary for the annex_tool_task /
// annex_tool_task_row / annex_tool_execution tables. Every transition is a
// guarded conditional update; a GORM adapter must express them as single
// statements with the stated WHERE guards (never read-then-write).
type ToolStore interface {
	// CreateTask inserts a queued preview task row.
	CreateTask(ctx context.Context, typ string, requestedBy int64, now time.Time) (TaskView, error)
	// ClaimTask performs queued→running on a task, returning the claim outcome.
	ClaimTask(ctx context.Context, id int64, now time.Time) (ClaimOutcome, error)
	// RestartTask refreshes started_at on a running task (crash recovery).
	RestartTask(ctx context.Context, id int64, now time.Time) error
	// CompleteTask replaces the task's candidate rows, computes and stores the
	// confirm fingerprint, and marks the task done. It returns the fingerprint.
	CompleteTask(ctx context.Context, id int64, rows []CandidateRow, truncated bool, now time.Time) (string, error)
	// MarkTaskFailed marks a queued/running task failed.
	MarkTaskFailed(ctx context.Context, id int64, msg string, now time.Time) error
	// TaskDetail returns a task row plus its first 200 candidate rows.
	TaskDetail(ctx context.Context, id int64) (TaskView, error)
	// HasActive reports whether any task or execution row is queued/running.
	HasActive(ctx context.Context) (bool, error)

	// CreateExecution inserts a queued execution row.
	CreateExecution(ctx context.Context, typ string, taskID int64, fingerprint string, total int, createdBy int64, now time.Time) (ExecView, error)
	// ClaimExecution performs queued→running on an execution.
	ClaimExecution(ctx context.Context, id int64, now time.Time) (ClaimOutcome, error)
	// RestartExecution refreshes started_at on a running execution.
	RestartExecution(ctx context.Context, id int64, now time.Time) error
	// ExecutionRowsPage returns one page of the task's candidate rows ordered by
	// id ascending, starting strictly after afterID (an id-cursor), limited to
	// limit rows. hasMore reports whether further rows follow the returned page.
	// A GORM adapter must express this as
	// `WHERE task_id=? AND id>? ORDER BY id LIMIT ?` (never a full-table load),
	// so the execute phase streams by id cursor.
	ExecutionRowsPage(ctx context.Context, taskID int64, afterID int64, limit int) ([]CandidateRow, bool, error)
	// UpdateExecutionProgress writes processed/skipped counters (per chunk).
	UpdateExecutionProgress(ctx context.Context, id int64, processed, skipped int, now time.Time) error
	// MarkExecutionDone marks a running execution done with final counters.
	MarkExecutionDone(ctx context.Context, id int64, processed, skipped int, now time.Time) error
	// MarkExecutionFailed marks a queued/running execution failed.
	MarkExecutionFailed(ctx context.Context, id int64, msg string, now time.Time) error
	// ExecutionDetail returns an execution row.
	ExecutionDetail(ctx context.Context, id int64) (ExecView, error)
}

// computeFingerprint mirrors v11 computeFingerprint: sha256 of
// "id:annex_id:disk:path;" per row (annex_id empty when null).
func computeFingerprint(rows []CandidateRow) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(strconv.FormatInt(r.ID, 10))
		b.WriteByte(':')
		if r.AnnexID != nil {
			b.WriteString(strconv.FormatInt(*r.AnnexID, 10))
		}
		b.WriteByte(':')
		b.WriteString(r.Disk)
		b.WriteByte(':')
		b.WriteString(r.Path)
		b.WriteByte(';')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// MemoryToolStore is an in-memory ToolStore for tests and local dev. It
// emulates the conditional-update semantics with a single mutex.
type MemoryToolStore struct {
	mu       sync.Mutex
	tasks    map[int64]*memTask
	rows     map[int64]map[int64]*CandidateRow // taskID → (rowID → row)
	execs    map[int64]*memExec
	nextTask int64
	nextRow  int64
	nextExec int64
}

type memTask struct {
	v TaskView
}

type memExec struct {
	v ExecView
}

// NewMemoryToolStore returns an empty in-memory tool store.
func NewMemoryToolStore() *MemoryToolStore {
	return &MemoryToolStore{
		tasks:    make(map[int64]*memTask),
		rows:     make(map[int64]map[int64]*CandidateRow),
		execs:    make(map[int64]*memExec),
		nextTask: 1,
		nextRow:  1,
		nextExec: 1,
	}
}

// CreateTask implements ToolStore.
func (m *MemoryToolStore) CreateTask(_ context.Context, typ string, requestedBy int64, now time.Time) (TaskView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextTask
	m.nextTask++
	t := TaskView{ID: id, Type: typ, Status: StatusQueued, CreatedAt: now}
	m.tasks[id] = &memTask{v: t}
	return t, nil
}

// ClaimTask implements ToolStore.
func (m *MemoryToolStore) ClaimTask(_ context.Context, id int64, now time.Time) (ClaimOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return AlreadyFinished, nil
	}
	if t.v.Status == StatusQueued {
		t.v.Status = StatusRunning
		t.v.StartedAt = &now
		return ClaimedFresh, nil
	}
	if t.v.Status == StatusRunning {
		return RecoveredFromCrash, nil
	}
	return AlreadyFinished, nil
}

// RestartTask implements ToolStore.
func (m *MemoryToolStore) RestartTask(_ context.Context, id int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tasks[id]; ok && t.v.Status == StatusRunning {
		t.v.StartedAt = &now
	}
	return nil
}

// CompleteTask implements ToolStore.
func (m *MemoryToolStore) CompleteTask(_ context.Context, id int64, rows []CandidateRow, truncated bool, now time.Time) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return "", ErrNotFound
	}
	rowMap := make(map[int64]*CandidateRow, len(rows))
	ordered := make([]CandidateRow, 0, len(rows))
	for _, r := range rows {
		rid := m.nextRow
		m.nextRow++
		cp := r
		cp.ID = rid
		rowMap[rid] = &cp
		ordered = append(ordered, cp)
	}
	m.rows[id] = rowMap

	count := int64(len(ordered))
	t.v.Status = StatusDone
	t.v.CandidateCount = &count
	t.v.Truncated = truncated
	t.v.ConfirmFingerprint = computeFingerprint(ordered)
	t.v.FinishedAt = &now
	return t.v.ConfirmFingerprint, nil
}

// MarkTaskFailed implements ToolStore.
func (m *MemoryToolStore) MarkTaskFailed(_ context.Context, id int64, msg string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return ErrNotFound
	}
	if t.v.Status.Active() {
		t.v.Status = StatusFailed
		t.v.ErrorMessage = msg
		t.v.FinishedAt = &now
	}
	return nil
}

// TaskDetail implements ToolStore.
func (m *MemoryToolStore) TaskDetail(_ context.Context, id int64) (TaskView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return TaskView{}, ErrNotFound
	}
	v := t.v
	rm := m.rows[id]
	ids := make([]int64, 0, len(rm))
	for rid := range rm {
		ids = append(ids, rid)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	rows := make([]CandidateRow, 0, len(ids))
	for i, rid := range ids {
		if i >= previewRowsDisplayLimit {
			break
		}
		rows = append(rows, *rm[rid])
	}
	v.Rows = rows
	return v, nil
}

// HasActive implements ToolStore.
func (m *MemoryToolStore) HasActive(_ context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.v.Status.Active() {
			return true, nil
		}
	}
	for _, e := range m.execs {
		if e.v.Status.Active() {
			return true, nil
		}
	}
	return false, nil
}

// CreateExecution implements ToolStore.
func (m *MemoryToolStore) CreateExecution(_ context.Context, typ string, taskID int64, fingerprint string, total int, createdBy int64, now time.Time) (ExecView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextExec
	m.nextExec++
	e := ExecView{
		ID:                  id,
		Type:                typ,
		Status:              StatusQueued,
		TaskID:              taskID,
		ConfirmFingerprint:  fingerprint,
		TotalCandidateCount: total,
		CreatedBy:           &createdBy,
		CreatedAt:           now,
	}
	m.execs[id] = &memExec{v: e}
	return e, nil
}

// ClaimExecution implements ToolStore.
func (m *MemoryToolStore) ClaimExecution(_ context.Context, id int64, now time.Time) (ClaimOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.execs[id]
	if !ok {
		return AlreadyFinished, nil
	}
	if e.v.Status == StatusQueued {
		e.v.Status = StatusRunning
		e.v.StartedAt = &now
		return ClaimedFresh, nil
	}
	if e.v.Status == StatusRunning {
		return RecoveredFromCrash, nil
	}
	return AlreadyFinished, nil
}

// RestartExecution implements ToolStore.
func (m *MemoryToolStore) RestartExecution(_ context.Context, id int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.execs[id]; ok && e.v.Status == StatusRunning {
		e.v.StartedAt = &now
	}
	return nil
}

// ExecutionRowsPage implements ToolStore: one id-cursor page of the task's
// candidate rows (id strictly greater than afterID, ascending, limited).
func (m *MemoryToolStore) ExecutionRowsPage(_ context.Context, taskID int64, afterID int64, limit int) ([]CandidateRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rm := m.rows[taskID]
	ids := make([]int64, 0, len(rm))
	for rid := range rm {
		if rid > afterID {
			ids = append(ids, rid)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if limit <= 0 {
		limit = toolChunkSize
	}
	hasMore := len(ids) > limit
	if hasMore {
		ids = ids[:limit]
	}
	out := make([]CandidateRow, 0, len(ids))
	for _, rid := range ids {
		out = append(out, *rm[rid])
	}
	return out, hasMore, nil
}

// UpdateExecutionProgress implements ToolStore.
func (m *MemoryToolStore) UpdateExecutionProgress(_ context.Context, id int64, processed, skipped int, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.execs[id]; ok && e.v.Status == StatusRunning {
		e.v.ProcessedCount = &processed
		e.v.SkippedCount = &skipped
	}
	return nil
}

// MarkExecutionDone implements ToolStore.
func (m *MemoryToolStore) MarkExecutionDone(_ context.Context, id int64, processed, skipped int, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.execs[id]; ok && e.v.Status == StatusRunning {
		e.v.Status = StatusDone
		e.v.ProcessedCount = &processed
		e.v.SkippedCount = &skipped
		e.v.FinishedAt = &now
	}
	return nil
}

// MarkExecutionFailed implements ToolStore.
func (m *MemoryToolStore) MarkExecutionFailed(_ context.Context, id int64, msg string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.execs[id]; ok && e.v.Status.Active() {
		e.v.Status = StatusFailed
		e.v.ErrorMessage = msg
		e.v.FinishedAt = &now
	}
	return nil
}

// ExecutionDetail implements ToolStore.
func (m *MemoryToolStore) ExecutionDetail(_ context.Context, id int64) (ExecView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.execs[id]
	if !ok {
		return ExecView{}, ErrNotFound
	}
	return e.v, nil
}

// SeedTask inserts (or overwrites) a task row with an explicit id (test
// helper for single-flight / fingerprint-stale fixtures).
func (m *MemoryToolStore) SeedTask(id int64, v TaskView) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id >= m.nextTask {
		m.nextTask = id + 1
	}
	v.ID = id
	m.tasks[id] = &memTask{v: v}
}

// TaskCount returns the number of task rows (test helper).
func (m *MemoryToolStore) TaskCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.tasks)
}
