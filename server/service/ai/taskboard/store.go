package taskboard

import (
	"context"
	"sort"
	"sync"
)

// ContentKey is the (mid, rid) identity used to resolve content names.
type ContentKey struct {
	Mid int64
	RID int64
}

// Repository is the persistence boundary for the task board slice. The
// integrator implements it against ai_task (scope=ai_content), ai_suggestion
// and the content tables (vod/art/topic/manga); tests use MemoryStore.
//
// The DeleteTasks contract is the one place a real adapter must be careful:
// it must run in a single transaction that selects the owned task ids
// (WHERE scope=? AND id IN (…)) FOR UPDATE, then deletes the pending
// ai_suggestion rows referencing those ids (WHERE ai_task_id IN (…) AND
// status=0), then deletes the tasks themselves (WHERE id IN (…)), and commits.
// The FOR UPDATE lock is what makes two concurrent batch deletes of the same
// tasks safe (v11 Db::transaction + ->lock(true)).
type Repository interface {
	// CountByStatus returns the status→count map for every scope row (used for
	// the four counters; it is NOT affected by any list filter).
	CountByStatus(ctx context.Context, scope string) (map[int]int, error)
	// ListTasks returns one page of scope rows ordered id DESC, optionally filtered
	// to the given status set (nil = all), plus the total matching count.
	ListTasks(ctx context.Context, scope string, statuses []int, page, perPage int) ([]TaskRow, int, error)
	// Find returns one scope row by id, or found=false when absent or out of
	// scope.
	Find(ctx context.Context, scope string, id int64) (*TaskRow, bool, error)
	// ContentNames resolves the content name for each (mid, rid) key; keys with
	// no matching row are absent from the result.
	ContentNames(ctx context.Context, keys []ContentKey) (map[ContentKey]string, error)
	// DeleteTasks transactionally deletes the owned (scope, id∈ids) tasks and
	// the pending suggestions referencing them (see the interface doc for the
	// lock/cascade contract).
	DeleteTasks(ctx context.Context, scope string, ids []int64) (DeleteResult, error)
}

// FeedbackRepository is the persistence boundary for the feedback admin list.
// The integrator implements it against ai_response_feedback and
// ai_thread_message; tests use MemoryStore.
type FeedbackRepository interface {
	// ListFeedback returns one page of feedback rows matching q ordered id DESC,
	// plus the total count.
	ListFeedback(ctx context.Context, q FeedbackListQuery) ([]FeedbackRow, int, error)
	// AnswerContent returns the assistant answer (role=assistant content) for
	// each response_id, absent when no such message.
	AnswerContent(ctx context.Context, responseIDs []string) (map[string]string, error)
}

// taskRecord is the MemoryStore's internal task row, including the scope used
// for the board's scope filter (scope is not part of the outward TaskRow view).
type taskRecord struct {
	scope string
	row   TaskRow
}

// suggestionRef is the MemoryStore's internal ai_suggestion row (only the
// columns delete needs).
type suggestionRef struct {
	aiTaskID int64
	status   int
}

// MemoryStore is an in-memory Repository + FeedbackRepository for tests and
// local development only; it is not shared across processes and must not be
// used to persist real data. A single mutex serializes every operation, so the
// transactional delete is atomic relative to any other operation (standing in
// for the GORM adapter's FOR UPDATE + transaction).
type MemoryStore struct {
	mu          sync.Mutex
	nextTaskID  int64
	nextSugID   int64
	nextFeedID  int64
	tasks       map[int64]*taskRecord
	suggestions map[int64]*suggestionRef
	content     map[ContentKey]string
	feedback    map[int64]*FeedbackRow
	answers     map[string]string
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		tasks:       make(map[int64]*taskRecord),
		suggestions: make(map[int64]*suggestionRef),
		content:     make(map[ContentKey]string),
		feedback:    make(map[int64]*FeedbackRow),
		answers:     make(map[string]string),
		nextTaskID:  1,
		nextSugID:   1,
		nextFeedID:  1,
	}
}

var (
	_ Repository         = (*MemoryStore)(nil)
	_ FeedbackRepository = (*MemoryStore)(nil)
)

// SeedTask inserts a raw task row with the given scope and returns its id. Test
// helper.
func (m *MemoryStore) SeedTask(scope string, row TaskRow) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.nextTaskID
	}
	if row.ID >= m.nextTaskID {
		m.nextTaskID = row.ID + 1
	}
	m.tasks[row.ID] = &taskRecord{scope: scope, row: row}
	return row.ID
}

// SeedSuggestion inserts an ai_suggestion reference (ai_task_id → status) and
// returns its id. Test helper.
func (m *MemoryStore) SeedSuggestion(aiTaskID int64, status int) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextSugID
	m.nextSugID++
	m.suggestions[id] = &suggestionRef{aiTaskID: aiTaskID, status: status}
	return id
}

// SeedContentName sets the content name for (mid, rid). Test helper.
func (m *MemoryStore) SeedContentName(mid, rid int64, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.content[ContentKey{Mid: mid, RID: rid}] = name
}

// SeedFeedback inserts a raw feedback row and returns its id. Test helper.
func (m *MemoryStore) SeedFeedback(row FeedbackRow) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.nextFeedID
	}
	if row.ID >= m.nextFeedID {
		m.nextFeedID = row.ID + 1
	}
	cp := row
	m.feedback[row.ID] = &cp
	return row.ID
}

// SeedAnswer sets the assistant answer content for a response_id. Test helper.
func (m *MemoryStore) SeedAnswer(responseID, content string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answers[responseID] = content
}

// TaskExists reports whether a task id is still present. Test helper.
func (m *MemoryStore) TaskExists(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.tasks[id]
	return ok
}

// SuggestionExists reports whether a suggestion id is still present. Test helper.
func (m *MemoryStore) SuggestionExists(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.suggestions[id]
	return ok
}

// TaskSnapshot returns a defensive copy of the task by id, or nil. Test helper.
func (m *MemoryStore) TaskSnapshot(id int64) *TaskRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.tasks[id]
	if !ok {
		return nil
	}
	return cloneTaskRow(&rec.row)
}

// FeedbackSnapshot returns a defensive copy of the feedback row by id, or nil.
// Test helper.
func (m *MemoryStore) FeedbackSnapshot(id int64) *FeedbackRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.feedback[id]
	if !ok {
		return nil
	}
	return cloneFeedbackRow(r)
}

// CountByStatus implements Repository.
func (m *MemoryStore) CountByStatus(_ context.Context, scope string) (map[int]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := make(map[int]int)
	for _, rec := range m.tasks {
		if rec.scope != scope {
			continue
		}
		counts[rec.row.Status]++
	}
	return counts, nil
}

// ListTasks implements Repository.
func (m *MemoryStore) ListTasks(_ context.Context, scope string, statuses []int, page, perPage int) ([]TaskRow, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	statusSet := make(map[int]struct{}, len(statuses))
	for _, s := range statuses {
		statusSet[s] = struct{}{}
	}

	rows := make([]*TaskRow, 0, len(m.tasks))
	for _, rec := range m.tasks {
		if rec.scope != scope {
			continue
		}
		if len(statusSet) > 0 {
			if _, ok := statusSet[rec.row.Status]; !ok {
				continue
			}
		}
		rows = append(rows, &rec.row)
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID }) // id DESC

	total := len(rows)
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return []TaskRow{}, total, nil
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []TaskRow{}, total, nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}

	out := make([]TaskRow, 0, end-start)
	for _, r := range rows[start:end] {
		out = append(out, *cloneTaskRow(r))
	}
	return out, total, nil
}

// Find implements Repository.
func (m *MemoryStore) Find(_ context.Context, scope string, id int64) (*TaskRow, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.tasks[id]
	if !ok || rec.scope != scope {
		return nil, false, nil
	}
	return cloneTaskRow(&rec.row), true, nil
}

// ContentNames implements Repository.
func (m *MemoryStore) ContentNames(_ context.Context, keys []ContentKey) (map[ContentKey]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[ContentKey]string, len(keys))
	for _, k := range keys {
		if name, ok := m.content[k]; ok {
			out[k] = name
		}
	}
	return out, nil
}

// DeleteTasks implements Repository. It runs under the store mutex (the
// transaction boundary): find the owned tasks, delete their pending
// suggestions, then delete the tasks.
func (m *MemoryStore) DeleteTasks(_ context.Context, scope string, ids []int64) (DeleteResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var owned []int64
	for _, id := range ids {
		if rec, ok := m.tasks[id]; ok && rec.scope == scope {
			owned = append(owned, id)
		}
	}
	if len(owned) == 0 {
		return DeleteResult{}, nil
	}

	ownedSet := make(map[int64]struct{}, len(owned))
	for _, id := range owned {
		ownedSet[id] = struct{}{}
	}

	suggestionsDeleted := 0
	for sid, s := range m.suggestions {
		if _, ok := ownedSet[s.aiTaskID]; ok && s.status == suggestionStatusPending {
			delete(m.suggestions, sid)
			suggestionsDeleted++
		}
	}

	for _, id := range owned {
		delete(m.tasks, id)
	}
	return DeleteResult{Deleted: len(owned), SuggestionsDeleted: suggestionsDeleted}, nil
}

// ListFeedback implements FeedbackRepository.
func (m *MemoryStore) ListFeedback(_ context.Context, q FeedbackListQuery) ([]FeedbackRow, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rows := make([]*FeedbackRow, 0, len(m.feedback))
	for _, r := range m.feedback {
		if q.Kind != nil && r.Kind != *q.Kind {
			continue
		}
		if q.Rating != nil && r.Rating != *q.Rating {
			continue
		}
		if q.ResponseID != nil && r.ResponseID != *q.ResponseID {
			continue
		}
		rows = append(rows, r)
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID }) // id DESC

	total := len(rows)
	page := q.Page
	if page < 1 {
		page = 1
	}
	perPage := q.PerPage
	if perPage < 1 {
		return []FeedbackRow{}, total, nil
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []FeedbackRow{}, total, nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}

	out := make([]FeedbackRow, 0, end-start)
	for _, r := range rows[start:end] {
		out = append(out, *cloneFeedbackRow(r))
	}
	return out, total, nil
}

// AnswerContent implements FeedbackRepository.
func (m *MemoryStore) AnswerContent(_ context.Context, responseIDs []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(responseIDs))
	for _, id := range responseIDs {
		if v, ok := m.answers[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func cloneTaskRow(r *TaskRow) *TaskRow {
	if r == nil {
		return nil
	}
	c := *r
	c.Error = cloneStringPtr(r.Error)
	c.Context = cloneStringPtr(r.Context)
	c.Params = cloneStringPtr(r.Params)
	c.Output = cloneStringPtr(r.Output)
	c.OutputTokens = cloneInt64Ptr(r.OutputTokens)
	c.CostCents = cloneInt64Ptr(r.CostCents)
	return &c
}

func cloneFeedbackRow(r *FeedbackRow) *FeedbackRow {
	if r == nil {
		return nil
	}
	c := *r
	c.Detail = cloneStringPtr(r.Detail)
	return &c
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
