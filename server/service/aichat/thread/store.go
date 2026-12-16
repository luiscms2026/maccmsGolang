package thread

import (
	"context"
	"sort"
	"sync"
)

// Repository is the persistence boundary for the thread slice. The integrator
// implements it against the ai_thread / ai_thread_message tables (migration
// 20261015117801); tests use MemoryStore. The ownership filter is part of the
// contract: List and Find must scope to exactly the caller's threads (member by
// user_id, guest by user_id=0 AND client_id) and must NOT distinguish a missing
// uid from a non-owned uid (both return nil). Delete must remove the thread and
// its messages in one transaction (physical delete).
type Repository interface {
	// List returns the owner's threads with the given status, ordered
	// updated_at DESC, id DESC, capped at limit.
	List(ctx context.Context, owner ThreadOwner, status Status, limit int) ([]Thread, error)
	// Find returns the owner's thread by uid, or nil when the uid is absent or
	// not owned (both map to 404).
	Find(ctx context.Context, owner ThreadOwner, uid string) (*Thread, error)
	// Messages returns the thread's messages ordered id ASC.
	Messages(ctx context.Context, threadID int64) ([]Message, error)
	// SetStatus updates a thread's status (archive). A missing row is a silent
	// no-op, mirroring v11's unconditional update.
	SetStatus(ctx context.Context, threadID int64, status Status) error
	// Delete removes the thread and all of its messages in one transaction
	// (physical delete). A missing row is a silent no-op.
	Delete(ctx context.Context, threadID int64) error
}

// ownedBy reports whether row is owned by owner: a member owns by user_id, a
// guest by user_id=0 AND client_id. Anonymous owners (empty client id) never
// match a stored row (guest threads always carry a non-empty client id).
func ownedBy(owner ThreadOwner, row *Thread) bool {
	if owner.IsMember() {
		return row.UserID == owner.UserID
	}
	return row.UserID == 0 && row.ClientID == owner.ClientID
}

// MemoryStore is an in-memory Repository for tests and local development only;
// it is not shared across processes and must not be used to persist real data.
// It faithfully emulates the ownership filter and the physical-delete semantics
// (thread + messages removed atomically under one lock) that the GORM adapter
// must provide.
type MemoryStore struct {
	mu            sync.Mutex
	nextThreadID  int64
	nextMessageID int64
	threads       map[int64]*Thread
	messages      map[int64][]*Message // keyed by thread id, insertion order
}

// NewMemoryStore returns an empty in-memory Repository.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		threads:       make(map[int64]*Thread),
		messages:      make(map[int64][]*Message),
		nextThreadID:  1,
		nextMessageID: 1,
	}
}

// SeedThread inserts a thread row (bypassing the service) and returns its
// internal id. Test/dev helper.
func (m *MemoryStore) SeedThread(row Thread) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.nextThreadID
	}
	if row.ID >= m.nextThreadID {
		m.nextThreadID = row.ID + 1
	}
	cp := row
	m.threads[row.ID] = &cp
	return row.ID
}

// SeedMessage inserts a message row and returns its id. Test/dev helper.
func (m *MemoryStore) SeedMessage(row Message) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID == 0 {
		row.ID = m.nextMessageID
	}
	if row.ID >= m.nextMessageID {
		m.nextMessageID = row.ID + 1
	}
	cp := row
	m.messages[row.ThreadID] = append(m.messages[row.ThreadID], &cp)
	return row.ID
}

// Snapshot returns a defensive copy of the thread by internal id, or nil.
// Test helper.
func (m *MemoryStore) Snapshot(id int64) *Thread {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.threads[id]
	if r == nil {
		return nil
	}
	return cloneThread(r)
}

// MessageSnapshot returns defensive copies of a thread's messages (in insertion
// order). Test helper.
func (m *MemoryStore) MessageSnapshot(threadID int64) []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.messages[threadID]
	out := make([]Message, 0, len(rows))
	for _, r := range rows {
		out = append(out, *cloneMessage(r))
	}
	return out
}

// List implements Repository.
func (m *MemoryStore) List(_ context.Context, owner ThreadOwner, status Status, limit int) ([]Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rows := make([]*Thread, 0, len(m.threads))
	for _, r := range m.threads {
		if r.Status != status || !ownedBy(owner, r) {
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

	if limit < 1 {
		return []Thread{}, nil
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]Thread, 0, len(rows))
	for _, r := range rows {
		out = append(out, *cloneThread(r))
	}
	return out, nil
}

// Find implements Repository.
func (m *MemoryStore) Find(_ context.Context, owner ThreadOwner, uid string) (*Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.threads {
		if r.UID == uid && ownedBy(owner, r) {
			return cloneThread(r), nil
		}
	}
	return nil, nil
}

// Messages implements Repository.
func (m *MemoryStore) Messages(_ context.Context, threadID int64) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.messages[threadID]
	sorted := make([]*Message, len(rows))
	copy(sorted, rows)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	out := make([]Message, 0, len(sorted))
	for _, r := range sorted {
		out = append(out, *cloneMessage(r))
	}
	return out, nil
}

// SetStatus implements Repository. A missing row is a silent no-op.
func (m *MemoryStore) SetStatus(_ context.Context, threadID int64, status Status) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.threads[threadID]; r != nil {
		r.Status = status
	}
	return nil
}

// Delete implements Repository: it removes the thread and its messages
// atomically (physical delete). A missing row is a silent no-op.
func (m *MemoryStore) Delete(_ context.Context, threadID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.threads, threadID)
	delete(m.messages, threadID)
	return nil
}

func cloneThread(r *Thread) *Thread {
	if r == nil {
		return nil
	}
	c := *r
	return &c
}

func cloneMessage(r *Message) *Message {
	if r == nil {
		return nil
	}
	c := *r
	c.Payload = cloneStrPtr(r.Payload)
	c.Context = cloneStrPtr(r.Context)
	return &c
}

func cloneStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
