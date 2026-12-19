package suggestion

import (
	"context"
	"sort"
	"sync"
	"time"
)

// PendingInput is the data needed to register one pending ai_suggestion row
// during Enqueue.
type PendingInput struct {
	Mid           int64
	RID           int64
	Type          string
	AITaskID      int64
	PromptVersion string
	Model         string
	OriginalValue string
	CreatedAt     string
	UpdatedAt     string
}

// ListQuery is the resolved list filter handed to Repository.List. Status is a
// *Status: nil means "no status filter" (the "all" label); a non-nil value
// filters to exactly that status.
type ListQuery struct {
	Mid     *int64
	RID     *int64
	Type    *string
	Status  *Status
	Page    int
	PerPage int
}

// StatusUpdate describes one conditional status transition (the
// `UPDATE ... WHERE id=? AND status=<from>` write). At is the processed_at /
// reverted_at / updated_at timestamp; By is the admin id (nil = system).
type StatusUpdate struct {
	To Status
	By *int64
	At string
}

// Tx is the transaction-scoped view handed to the Service's mutate callback
// inside Repository.Transact. It runs while the store holds the row lock(s), so
// the suggestion rows read via LockRow are serialized (FOR UPDATE) and the
// content write + conditional status update commit atomically.
type Tx interface {
	// LockRow locks the suggestion row by id (SELECT ... FOR UPDATE) and
	// returns it, or ErrNotFound when absent.
	LockRow(id int64) (*Suggestion, error)
	// ContentValue returns the current content value for (mid, rid, type) and
	// whether the content row exists. For tag it is the comma-joined tag string,
	// for type_id the id as a decimal string, otherwise the column value.
	ContentValue(mid, rid int64, typ string) (value string, ok bool, err error)
	// WriteValue overwrites the content value for (mid, rid, type): the content
	// column (type_id included) or, for tag, the tag set. The caller has already
	// applied adoptValue truncation.
	WriteValue(mid, rid int64, typ, value string) error
	// UpdateStatus performs the conditional status transition. It returns
	// matched=false when the row no longer has status `from` (a 0-row conditional
	// update), and nil error otherwise.
	UpdateStatus(id int64, from Status, u StatusUpdate) (bool, error)
	// ValueMatches reports whether the current persisted value for (mid, rid,
	// typ) still equals the value a write of `suggested` would produce (i.e.
	// what accept wrote). The store owns this comparison because it knows how
	// accept persisted the value: for tag it resolves the suggested names
	// against the tag table using the database's own collation and compares the
	// resolved id list against the current content_tag rows (order-sensitive),
	// so the accept-side per-name normalization and collation de-duplication are
	// not mistaken for a manual edit; for every other type it is
	// valuesEqual(current, adoptValue(typ, suggested)). It must be read-only
	// (never create rows or write content). A missing content row is not an
	// error here — the caller already gates on ContentValue for that.
	ValueMatches(mid, rid int64, typ, suggested string) (bool, error)
}

// Repository is the persistence boundary for the suggestion slice. The
// integrator implements it against the ai_suggestion and content (vod/art/manga
// + content_tag) tables; tests use MemoryStore.
type Repository interface {
	// Find returns the raw row by id, or (nil, nil) when absent.
	Find(ctx context.Context, id int64) (*Suggestion, error)
	// FindPending returns the highest-id pending row for (mid, rid, type), or
	// (nil, nil) when none — the application-layer de-duplication check (there is
	// deliberately no unique index on ai_suggestion).
	FindPending(ctx context.Context, mid, rid int64, typ string) (*Suggestion, error)
	// List returns one page of rows matching q, ordered updated_at DESC, id DESC.
	List(ctx context.Context, q ListQuery) (Page, error)
	// InsertPending registers a new pending row and returns it (with its id).
	InsertPending(ctx context.Context, in PendingInput) (*Suggestion, error)
	// ContentValue is the non-transactional read of the content value (used by
	// Enqueue to snapshot original_value and check content existence).
	ContentValue(ctx context.Context, mid, rid int64, typ string) (value string, ok bool, err error)
	// Transact runs fn inside a single transaction. The fn receives a Tx whose
	// LockRow holds FOR UPDATE locks; any error it returns rolls the transaction
	// back and is surfaced. The integrator wraps the commit in the shared
	// deadlock-retry (v11 DeadlockRetry); MemoryStore needs no retry because a
	// single mutex serializes every transaction.
	Transact(ctx context.Context, fn func(tx Tx) error) error
}

// contentKey is the (mid, rid) identity of one content row in MemoryStore.
type contentKey struct {
	mid int64
	rid int64
}

// MemoryStore is an in-memory Repository for tests and local development only;
// it is not shared across processes and must not be used to persist real data.
// It faithfully emulates the atomic semantics the GORM adapter must provide: a
// single mutex serializes every transaction (standing in for the FOR UPDATE row
// lock), the conditional status update checks the expected `from` status, and
// the content write + status transition are applied inside one locked section.
type MemoryStore struct {
	mu          sync.Mutex
	nextID      int64
	suggestions map[int64]*Suggestion
	content     map[contentKey]map[string]string // field -> value

	// Now produces the created_at / processed_at timestamps used by Seed
	// helpers that default a timestamp. Override in tests. Defaults to UTC now.
	Now func() time.Time
}

// NewMemoryStore returns an empty in-memory Repository.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		suggestions: make(map[int64]*Suggestion),
		content:     make(map[contentKey]map[string]string),
		nextID:      1,
		Now:         func() time.Time { return time.Now().UTC() },
	}
}

func (m *MemoryStore) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now().UTC()
}

// SeedContent sets the content row (mid, rid) fields. fields uses the content
// field keys ("blurb", "seo_title", "seo_des", "name", "content", "type_id",
// "tag"); missing keys read as "". Test/dev helper.
func (m *MemoryStore) SeedContent(mid, rid int64, fields map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := make(map[string]string, len(fields))
	for k, v := range fields {
		row[k] = v
	}
	m.content[contentKey{mid: mid, rid: rid}] = row
}

// SeedSuggestion inserts an arbitrary raw row (bypassing Enqueue) and returns
// its assigned id. It lets tests stage a pending row whose suggested_value is
// already backfilled (simulating a done AI task) or an accepted row. Test/dev
// helper.
func (m *MemoryStore) SeedSuggestion(row Suggestion) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.nextID
	}
	if row.ID >= m.nextID {
		m.nextID = row.ID + 1
	}
	if row.CreatedAt == "" {
		row.CreatedAt = m.now().Format(DateTimeLayout)
	}
	if row.UpdatedAt == "" {
		row.UpdatedAt = row.CreatedAt
	}
	c := clone(&row)
	m.suggestions[row.ID] = c
	return row.ID
}

// ContentField returns the value of one content field for (mid, rid), for test
// assertions. Test/dev helper.
func (m *MemoryStore) ContentField(mid, rid int64, field string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.content[contentKey{mid: mid, rid: rid}]
	if !ok {
		return "", false
	}
	v, ok := row[field]
	return v, ok
}

// Snapshot returns a defensive copy of the row by id, or nil. Test helper.
func (m *MemoryStore) Snapshot(id int64) *Suggestion {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.suggestions[id]
	if r == nil {
		return nil
	}
	return clone(r)
}

// Find implements Repository.
func (m *MemoryStore) Find(_ context.Context, id int64) (*Suggestion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.suggestions[id]
	if r == nil {
		return nil, nil
	}
	return clone(r), nil
}

// FindPending implements Repository.
func (m *MemoryStore) FindPending(_ context.Context, mid, rid int64, typ string) (*Suggestion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *Suggestion
	for _, r := range m.suggestions {
		if r.Mid == mid && r.RID == rid && r.Type == typ && r.Status == StatusPending {
			if best == nil || r.ID > best.ID {
				best = r
			}
		}
	}
	if best == nil {
		return nil, nil
	}
	return clone(best), nil
}

// List implements Repository.
func (m *MemoryStore) List(_ context.Context, q ListQuery) (Page, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rows := make([]*Suggestion, 0, len(m.suggestions))
	for _, r := range m.suggestions {
		if q.Mid != nil && r.Mid != *q.Mid {
			continue
		}
		if q.RID != nil && r.RID != *q.RID {
			continue
		}
		if q.Type != nil && r.Type != *q.Type {
			continue
		}
		if q.Status != nil && r.Status != *q.Status {
			continue
		}
		rows = append(rows, r)
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].UpdatedAt != rows[j].UpdatedAt {
			return rows[i].UpdatedAt > rows[j].UpdatedAt // updated_at DESC
		}
		return rows[i].ID > rows[j].ID // id DESC
	})

	total := len(rows)
	page := q.Page
	if page < 1 {
		page = 1
	}
	perPage := q.PerPage
	if perPage < 1 {
		return Page{Items: []Suggestion{}, Total: total}, nil
	}

	start := (page - 1) * perPage
	if start >= len(rows) {
		return Page{Items: []Suggestion{}, Total: total}, nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}

	items := make([]Suggestion, 0, end-start)
	for _, r := range rows[start:end] {
		items = append(items, *clone(r))
	}
	return Page{Items: items, Total: total}, nil
}

// InsertPending implements Repository.
func (m *MemoryStore) InsertPending(_ context.Context, in PendingInput) (*Suggestion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := &Suggestion{
		ID:            m.nextID,
		Mid:           in.Mid,
		RID:           in.RID,
		Type:          in.Type,
		Status:        StatusPending,
		AITaskID:      in.AITaskID,
		PromptVersion: in.PromptVersion,
		Model:         in.Model,
		OriginalValue: in.OriginalValue,
		CreatedAt:     in.CreatedAt,
		UpdatedAt:     in.UpdatedAt,
	}
	m.nextID++
	m.suggestions[row.ID] = row
	return clone(row), nil
}

// ContentValue implements Repository.
func (m *MemoryStore) ContentValue(_ context.Context, mid, rid int64, typ string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.contentValueLocked(mid, rid, typ)
}

func (m *MemoryStore) contentValueLocked(mid, rid int64, typ string) (string, bool, error) {
	row, ok := m.content[contentKey{mid: mid, rid: rid}]
	if !ok {
		return "", false, nil
	}
	return row[fieldFor(typ)], true, nil
}

func (m *MemoryStore) writeValueLocked(mid, rid int64, typ, value string) error {
	row, ok := m.content[contentKey{mid: mid, rid: rid}]
	if !ok {
		return ErrNotFound
	}
	row[fieldFor(typ)] = value
	return nil
}

// Transact implements Repository. The whole callback runs under the store
// mutex, so the row lock, content read/write and status transition are atomic
// relative to any other MemoryStore operation. If fn returns an error the
// store state is restored to its pre-transaction snapshot, emulating the GORM
// adapter's rollback-on-error.
func (m *MemoryStore) Transact(_ context.Context, fn func(tx Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapSuggestions := m.cloneSuggestionsLocked()
	snapContent := m.cloneContentLocked()
	if err := fn(&memTx{m: m}); err != nil {
		m.suggestions = snapSuggestions
		m.content = snapContent
		return err
	}
	return nil
}

func (m *MemoryStore) cloneSuggestionsLocked() map[int64]*Suggestion {
	out := make(map[int64]*Suggestion, len(m.suggestions))
	for id, r := range m.suggestions {
		out[id] = clone(r)
	}
	return out
}

func (m *MemoryStore) cloneContentLocked() map[contentKey]map[string]string {
	out := make(map[contentKey]map[string]string, len(m.content))
	for k, fields := range m.content {
		cp := make(map[string]string, len(fields))
		for f, v := range fields {
			cp[f] = v
		}
		out[k] = cp
	}
	return out
}

// memTx is the Tx view into a locked MemoryStore.
type memTx struct{ m *MemoryStore }

func (t *memTx) LockRow(id int64) (*Suggestion, error) {
	r := t.m.suggestions[id]
	if r == nil {
		return nil, ErrNotFound
	}
	return clone(r), nil
}

func (t *memTx) ContentValue(mid, rid int64, typ string) (string, bool, error) {
	return t.m.contentValueLocked(mid, rid, typ)
}

func (t *memTx) WriteValue(mid, rid int64, typ, value string) error {
	return t.m.writeValueLocked(mid, rid, typ, value)
}

func (t *memTx) UpdateStatus(id int64, from Status, u StatusUpdate) (bool, error) {
	r := t.m.suggestions[id]
	if r == nil || r.Status != from {
		return false, nil
	}
	r.Status = u.To
	r.UpdatedAt = u.At
	if u.To == StatusReverted {
		r.RevertedBy = u.By
		r.RevertedAt = &u.At
	} else {
		r.ProcessedBy = u.By
		r.ProcessedAt = &u.At
	}
	return true, nil
}

// ValueMatches implements Tx. The in-memory store persists a tag as the raw
// adopted string (no tag table / collation), so the comparison is the plain
// valuesEqual(current, adoptValue(typ, suggested)) the GORM adapter performs
// for content columns; there is no collation de-duplication to emulate here.
func (t *memTx) ValueMatches(mid, rid int64, typ, suggested string) (bool, error) {
	current, ok, err := t.m.contentValueLocked(mid, rid, typ)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	return valuesEqual(current, adoptValue(typ, suggested)), nil
}

// clone returns a defensive copy of a row (shallow pointer fields are copied by
// value, so mutation of the copy cannot reach the stored row).
func clone(r *Suggestion) *Suggestion {
	if r == nil {
		return nil
	}
	c := *r
	c.SuggestedValue = cloneStringPtr(r.SuggestedValue)
	c.GenerationError = cloneStringPtr(r.GenerationError)
	c.Confidence = cloneFloatPtr(r.Confidence)
	c.ProcessedBy = cloneIntPtr(r.ProcessedBy)
	c.ProcessedAt = cloneStringPtr(r.ProcessedAt)
	c.RevertedBy = cloneIntPtr(r.RevertedBy)
	c.RevertedAt = cloneStringPtr(r.RevertedAt)
	return &c
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneIntPtr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
