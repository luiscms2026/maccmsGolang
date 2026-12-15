package message

import (
	"context"
	"sync"
	"time"
)

// Store is the persistence boundary for the message write slice. The
// integrator implements it against the `notify` and `push_queue` tables; tests
// use MemoryStore. InsertNotify writes exactly one notify row (a broadcast is
// one user_id=0 row — never per-user copies); EnqueuePush writes exactly one
// push_queue row in the pending state and performs no network I/O.
type Store interface {
	// InsertNotify inserts one notify row and returns its id.
	InsertNotify(ctx context.Context, n Notify) (int64, error)
	// EnqueuePush inserts one push_queue row with status=0 (pending), sent=0,
	// failed=0, last_id=0 and fresh timestamps. It only writes; it never sends
	// network traffic.
	EnqueuePush(ctx context.Context, q PushQueueRow) error
}

// PushRecord is a stored push_queue row: the caller-supplied payload plus the
// store-managed status/counter/timestamp fields (v11 PushQueueService::
// adminCreate()).
type PushRecord struct {
	PushQueueRow
	Status    int8   // push_queue.status (0 = pending)
	Sent      int64  // push_queue.sent
	Failed    int64  // push_queue.failed
	LastID    int64  // push_queue.last_id
	CreatedAt string // push_queue.created_at
	UpdatedAt string // push_queue.updated_at
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu        sync.RWMutex
	notifies  []Notify
	pushQueue []PushRecord
	members   map[int64]struct{}
	next      int64
	now       func() time.Time
}

// NewMemoryStore returns an in-memory store. now defaults to time.Now.
func NewMemoryStore(now func() time.Time) *MemoryStore {
	if now == nil {
		now = time.Now
	}
	return &MemoryStore{members: make(map[int64]struct{}), next: 1, now: now}
}

// AddMember records a member id. It is a test convenience for the "50 members"
// scenario; the write path never fans a broadcast out to members, so members
// are bookkeeping only and are not consulted by InsertNotify/EnqueuePush.
func (m *MemoryStore) AddMember(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.members[id] = struct{}{}
}

// MemberCount returns the number of recorded members (test convenience).
func (m *MemoryStore) MemberCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.members)
}

// InsertNotify implements Store.
func (m *MemoryStore) InsertNotify(_ context.Context, n Notify) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n.ID = m.next
	m.next++
	m.notifies = append(m.notifies, n)
	return n.ID, nil
}

// EnqueuePush implements Store.
func (m *MemoryStore) EnqueuePush(_ context.Context, q PushQueueRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().Format(TimeLayout)
	m.pushQueue = append(m.pushQueue, PushRecord{
		PushQueueRow: q,
		Status:       0, // pending
		Sent:         0,
		Failed:       0,
		LastID:       0,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	return nil
}

// Snapshot returns defensive copies of the stored notify rows (insertion
// order) and push_queue rows, for test assertions.
func (m *MemoryStore) Snapshot() ([]Notify, []PushRecord) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ns := append([]Notify(nil), m.notifies...)
	ps := append([]PushRecord(nil), m.pushQueue...)
	return ns, ps
}
