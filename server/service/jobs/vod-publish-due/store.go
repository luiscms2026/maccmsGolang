package vodpublishdue

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store is the persistence boundary for the due-scan. A GORM adapter implements
// it in production over the `vod` table (reusing service/vod/entity.Vod);
// MemoryStore backs tests and local dev.
type Store interface {
	// DueIDs returns the ids of vod rows that are due: status IN (3,4) AND
	// published_at <= now, ordered by published_at ascending then id ascending,
	// limited to at most limit rows. Rows whose published_at is NULL never match
	// (SQL NULL comparison is false), exactly as v11.
	DueIDs(ctx context.Context, now time.Time, limit int) ([]uint32, error)

	// PublishDueRow conditionally publishes one row: WHERE id = ? AND status IN
	// (3,4) AND published_at <= now → status=1, audit_remark='', published_at
	// NULL, updated_at=now. It reports whether the row actually transitioned
	// (the affected-row count is the concurrency verdict: a row another instance
	// already published affects zero rows and is not double-counted). This is
	// the "每条只上架一次" guarantee.
	PublishDueRow(ctx context.Context, id uint32, now time.Time) (bool, error)
}

// Lock is the cross-instance mutual exclusion for one due-scan (v11 SET NX PX
// lock:vod:publish-due). It only prevents two workers from scanning the same
// due batch concurrently; the real "publish each row exactly once" guarantee is
// the conditional update in PublishDueRow.
type Lock interface {
	// Acquire tries to take the lock. ok=false means another instance holds it
	// (the caller returns 0, no work). A non-nil error is a real infrastructure
	// failure and must fail closed.
	Acquire(ctx context.Context) (ok bool, err error)

	// Release drops the lock. It is only called after a successful Acquire.
	Release(ctx context.Context) error
}

// DomainInvalidator bumps the vod-domain cache version after a non-empty
// publish (v11 CacheKey::bumpDomain('vod')). The production adapter is the 05
// ssr wiring (pagewire.ContentVersion.Bump); the integrator supplies it. A bump
// failure must fail closed because a published-but-stale-cache state would make
// the just-published rows invisible on cached pages.
type DomainInvalidator interface {
	Bump(ctx context.Context) error
}

// Seed is one synthetic vod row handed to NewMemoryStore: its id, review state
// and scheduled publish time. PublishedAt nil means the row has no scheduled
// time (never due).
type Seed struct {
	ID          uint32
	Status      int
	PublishedAt *time.Time
}

// memRow is the in-memory vod row shape the MemoryStore models.
type memRow struct {
	id          uint32
	status      int
	publishedAt *time.Time
}

// MemoryStore is an in-memory Store for tests and local development only. It is
// not shared across processes and must not be used to persist real data. A
// single mutex serializes every access; the due-scan filter, the ordering and
// the conditional-publish affected-row semantics mirror what the GORM adapter
// must produce.
type MemoryStore struct {
	mu      sync.Mutex
	rows    map[uint32]*memRow
	failDue error // test hook: when non-nil, DueIDs returns it
	failPub error // test hook: when non-nil, PublishDueRow returns it
}

// NewMemoryStore returns an in-memory store seeded with the given rows.
func NewMemoryStore(seed ...Seed) *MemoryStore {
	m := &MemoryStore{rows: make(map[uint32]*memRow, len(seed))}
	for _, s := range seed {
		m.rows[s.ID] = &memRow{id: s.ID, status: s.Status, publishedAt: cloneTime(s.PublishedAt)}
	}
	return m
}

// Seed inserts (or overwrites) one row. It is a test/dev helper.
func (m *MemoryStore) Seed(s Seed) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[s.ID] = &memRow{id: s.ID, status: s.Status, publishedAt: cloneTime(s.PublishedAt)}
}

// FailDue makes DueIDs return err until cleared with err == nil. Fault-injection
// hook proving the service propagates a read failure instead of swallowing it.
func (m *MemoryStore) FailDue(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDue = err
}

// FailPublish makes PublishDueRow return err until cleared with err == nil.
// Fault-injection hook.
func (m *MemoryStore) FailPublish(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPub = err
}

// DueIDs implements Store. Rows with status 3/4 and a non-nil published_at <=
// now are returned ordered by published_at then id, truncated to limit.
func (m *MemoryStore) DueIDs(_ context.Context, now time.Time, limit int) ([]uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failDue != nil {
		return nil, m.failDue
	}

	type due struct {
		id          uint32
		publishedAt time.Time
	}
	var dues []due
	for _, r := range m.rows {
		if (r.status == statusDraft || r.status == statusScheduled) &&
			r.publishedAt != nil && !r.publishedAt.After(now) {
			dues = append(dues, due{id: r.id, publishedAt: *r.publishedAt})
		}
	}
	sort.Slice(dues, func(i, j int) bool {
		if !dues[i].publishedAt.Equal(dues[j].publishedAt) {
			return dues[i].publishedAt.Before(dues[j].publishedAt)
		}
		return dues[i].id < dues[j].id
	})
	if limit < len(dues) {
		dues = dues[:limit]
	}
	out := make([]uint32, len(dues))
	for i, d := range dues {
		out[i] = d.id
	}
	return out, nil
}

// PublishDueRow implements Store. The conditional transition mirrors the GORM
// adapter's WHERE status IN (3,4) AND published_at <= now; a row already
// published (or never due) affects nothing and returns false.
func (m *MemoryStore) PublishDueRow(_ context.Context, id uint32, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failPub != nil {
		return false, m.failPub
	}
	r, ok := m.rows[id]
	if !ok {
		return false, nil
	}
	if (r.status == statusDraft || r.status == statusScheduled) &&
		r.publishedAt != nil && !r.publishedAt.After(now) {
		r.status = statusApproved
		r.publishedAt = nil
		return true, nil
	}
	return false, nil
}

// Status returns the stored status for id, or -1 when the row is absent (test
// helper).
func (m *MemoryStore) Status(id uint32) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return -1
	}
	return r.status
}

// PublishedAt returns the stored published_at for id, or nil when absent (test
// helper).
func (m *MemoryStore) PublishedAt(id uint32) *time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil
	}
	return cloneTime(r.publishedAt)
}

// RowCount returns the number of stored rows (test helper).
func (m *MemoryStore) RowCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rows)
}

// cloneTime returns a defensive copy of t (nil-safe).
func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}
