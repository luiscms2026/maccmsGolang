package mail

import (
	"context"
	"sync"
	"time"
)

// Store is the persistence boundary for the mail slice. The integrator
// implements it against the msg and user tables; tests use MemoryStore. The
// verification-code ledger is msg (type=0); unsubscribe reads/writes
// user.mail_notify_pref.
type Store interface {
	// FindLatestUnconsumed returns the newest (id DESC) still-unconsumed row for
	// (target, scene, type), or found=false. consumed_at IS NULL is the
	// one-time guard: a consumed row can never be verified again.
	FindLatestUnconsumed(ctx context.Context, target, scene string, typ int) (*Message, bool, error)

	// InsertMessage inserts one msg row and returns its id. The service
	// assembles the full row (code is the sha256 hex, never plaintext).
	InsertMessage(ctx context.Context, m Message) (int64, error)

	// TryConsume atomically marks consumed_at=at on the row identified by id
	// only if it is still unconsumed (consumed_at IS NULL). It returns
	// consumed=true when this call performed the consume (the row was
	// previously unconsumed); consumed=false when the row is missing or was
	// already consumed (nothing changed). The conditional update is the
	// one-time guard: a concurrent consumer's win makes consumed=false, so
	// the service can refuse the replay instead of double-consuming. Any
	// storage error is returned and must be surfaced (never swallowed into a
	// false success).
	TryConsume(ctx context.Context, id int64, at time.Time) (consumed bool, err error)

	// TryIncrementAttempts atomically increments attempts by one on the
	// still-unconsumed row id, and when the new count reaches max also sets
	// consumed_at=at in the same update (v11's single UPDATE on a failed
	// verify). The increment is computed from the store's current value, not a
	// caller-supplied count, so concurrent wrong attempts cannot lose counts.
	// It returns applied=false when the row is missing or was already consumed
	// (no change), so a concurrent consumer's win is observable.
	TryIncrementAttempts(ctx context.Context, id int64, max int, at time.Time) (applied bool, err error)

	// ConsumeUnconsumed marks every still-unconsumed row for (target, scene,
	// type) as consumed_at=at (a new code invalidates the old ones).
	ConsumeUnconsumed(ctx context.Context, target, scene string, typ int, at time.Time) error

	// MarkSent sets status=1 on a row (deliver success).
	MarkSent(ctx context.Context, id int64) error

	// MarkFailed records a failure reason into content (deliver failure).
	MarkFailed(ctx context.Context, id int64, reason string) error

	// ListLogs returns msg rows (email channel) matching q, ordered id DESC,
	// paginated, plus the total count before pagination.
	ListLogs(ctx context.Context, q LogQuery) ([]LogRow, int64, error)

	// FindUserMailPref loads user.mail_notify_pref (JSON map[type]bool) for a
	// member. found=false means the member row is missing; a NULL/empty column
	// returns found=true with an empty map (the member exists, default receive).
	FindUserMailPref(ctx context.Context, userID int64) (map[string]bool, bool, error)

	// UpdateUserMailPref writes user.mail_notify_pref (JSON map[type]bool).
	UpdateUserMailPref(ctx context.Context, userID int64, pref map[string]bool) error
}

// LogQuery is the already-validated filter for ListLogs, mirroring v11
// adminListLogs' query handling (target/scene exact, type/status exact,
// optional paired from/to).
type LogQuery struct {
	Target string
	Scene  string
	Type   *int
	Status *int
	From   *time.Time
	To     *time.Time
	Offset int
	Limit  int
}

// MemoryStore is an in-memory Store for tests and local development. It is not
// shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu       sync.RWMutex
	rows     []*Message
	userPref map[int64]map[string]bool
	next     int64
	now      func() time.Time
}

// NewMemoryStore returns an empty in-memory store. now defaults to time.Now.
func NewMemoryStore(now func() time.Time) *MemoryStore {
	if now == nil {
		now = time.Now
	}
	return &MemoryStore{userPref: make(map[int64]map[string]bool), next: 1, now: now}
}

// FindLatestUnconsumed implements Store.
func (m *MemoryStore) FindLatestUnconsumed(_ context.Context, target, scene string, typ int) (*Message, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var found *Message
	for _, r := range m.rows {
		if r.Target == target && r.Scene == scene && r.Type == typ && r.ConsumedAt == nil {
			if found == nil || r.ID > found.ID {
				found = r
			}
		}
	}
	if found == nil {
		return nil, false, nil
	}
	return cloneMessage(found), true, nil
}

// InsertMessage implements Store.
func (m *MemoryStore) InsertMessage(_ context.Context, msg Message) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.ID = m.next
	m.next++
	cp := cloneMessage(&msg)
	m.rows = append(m.rows, cp)
	return cp.ID, nil
}

// TryConsume implements Store with the consumed_at IS NULL condition.
func (m *MemoryStore) TryConsume(_ context.Context, id int64, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil || r.ConsumedAt != nil {
		return false, nil
	}
	t := at
	r.ConsumedAt = &t
	return true, nil
}

// TryIncrementAttempts implements Store: it increments the counter from the
// stored value (not a caller-supplied one) and consumes the row once the new
// count reaches max, all under the same lock.
func (m *MemoryStore) TryIncrementAttempts(_ context.Context, id int64, max int, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil || r.ConsumedAt != nil {
		return false, nil
	}
	r.Attempts++
	if r.Attempts >= max {
		t := at
		r.ConsumedAt = &t
	}
	return true, nil
}

// ConsumeUnconsumed implements Store.
func (m *MemoryStore) ConsumeUnconsumed(_ context.Context, target, scene string, typ int, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.Target == target && r.Scene == scene && r.Type == typ && r.ConsumedAt == nil {
			t := at
			r.ConsumedAt = &t
		}
	}
	return nil
}

// MarkSent implements Store.
func (m *MemoryStore) MarkSent(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		r.Status = 1
	}
	return nil
}

// MarkFailed implements Store.
func (m *MemoryStore) MarkFailed(_ context.Context, id int64, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		r.Content = truncateRunes("[failed] "+reason, 255)
	}
	return nil
}

// ListLogs implements Store.
func (m *MemoryStore) ListLogs(_ context.Context, q LogQuery) ([]LogRow, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var matched []*Message
	for _, r := range m.rows {
		if r.Type != TypeEmail {
			continue
		}
		if q.Target != "" && r.Target != q.Target {
			continue
		}
		if q.Scene != "" && r.Scene != q.Scene {
			continue
		}
		if q.Type != nil && r.Type != *q.Type {
			continue
		}
		if q.Status != nil && r.Status != *q.Status {
			continue
		}
		if q.From != nil && r.CreatedAt.Before(*q.From) {
			continue
		}
		if q.To != nil && r.CreatedAt.After(*q.To) {
			continue
		}
		matched = append(matched, r)
	}
	total := int64(len(matched))
	// id DESC
	for i := len(matched) - 1; i >= 0; i-- {
		for j := 0; j < i; j++ {
			if matched[j].ID < matched[j+1].ID {
				matched[j], matched[j+1] = matched[j+1], matched[j]
			}
		}
	}
	out := make([]LogRow, 0, len(matched))
	for i := q.Offset; i < len(matched) && len(out) < q.Limit; i++ {
		out = append(out, toLogRow(matched[i]))
	}
	return out, total, nil
}

// FindUserMailPref implements Store.
func (m *MemoryStore) FindUserMailPref(_ context.Context, userID int64) (map[string]bool, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pref, ok := m.userPref[userID]
	if !ok {
		return nil, false, nil
	}
	cp := make(map[string]bool, len(pref))
	for k, v := range pref {
		cp[k] = v
	}
	return cp, true, nil
}

// UpdateUserMailPref implements Store.
func (m *MemoryStore) UpdateUserMailPref(_ context.Context, userID int64, pref map[string]bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make(map[string]bool, len(pref))
	for k, v := range pref {
		cp[k] = v
	}
	m.userPref[userID] = cp
	return nil
}

// SetUserMailPref is a test convenience to seed user.mail_notify_pref before
// exercising the unsubscribe path.
func (m *MemoryStore) SetUserMailPref(userID int64, pref map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make(map[string]bool, len(pref))
	for k, v := range pref {
		cp[k] = v
	}
	m.userPref[userID] = cp
}

// Snapshot returns defensive copies of the stored rows (insertion order) for
// test assertions.
func (m *MemoryStore) Snapshot() []Message {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Message, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *cloneMessage(r))
	}
	return out
}

func (m *MemoryStore) find(id int64) *Message {
	for _, r := range m.rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func cloneMessage(r *Message) *Message {
	if r == nil {
		return nil
	}
	cp := *r
	if r.ExpiresAt != nil {
		t := *r.ExpiresAt
		cp.ExpiresAt = &t
	}
	if r.ConsumedAt != nil {
		t := *r.ConsumedAt
		cp.ConsumedAt = &t
	}
	return &cp
}

func toLogRow(r *Message) LogRow {
	var created *time.Time
	if !r.CreatedAt.IsZero() {
		t := r.CreatedAt
		created = &t
	}
	return LogRow{
		ID:        r.ID,
		UserID:    r.UserID,
		Type:      r.Type,
		Scene:     r.Scene,
		Status:    r.Status,
		Target:    r.Target,
		Content:   r.Content,
		CreatedAt: created,
	}
}

// truncateRunes mirrors PHP mb_substr($s, 0, max): it truncates to at most max
// characters (runes), not bytes.
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
