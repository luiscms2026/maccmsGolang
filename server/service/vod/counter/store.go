package counter

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
)

// CodeNotFound is the v11 machine code for the 404 raised by POST
// /api/vods/{id}/hit (ErrorCode::NotFound → HTTP 404).
const CodeNotFound = "not_found"

// ErrNotFound mirrors v11 ErrorCode::NotFound (404): the hit endpoint does not
// distinguish "does not exist" from "exists but invisible" — both are rejected
// with a single 404.
var ErrNotFound = errors.New("counter: not_found")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// Visible reports whether a vod film is publicly visible for hit counting:
// status==1 (已审, publish.StatusApproved) AND recycled_at IS NULL. This is the
// exact v11 VodCounterService::isVisible predicate
// (`(int)$row['status'] === 1 && $row['recycled_at'] === null`) — unlike live
// visibility (status=1 only), vod adds the recycle-bin condition.
func Visible(status publish.Status, recycledAt *time.Time) bool {
	return status == publish.StatusApproved && recycledAt == nil
}

// VisibilityStore is the persistence boundary for the visibility/existence
// resolution. A GORM adapter implements it in production against the `vod`
// table; MemoryVisibilityStore backs tests.
type VisibilityStore interface {
	// Find returns the vod row's status and recycled_at for id, and whether a
	// row with that id exists. A missing row yields (0, nil, false, nil); only
	// a storage failure yields a non-nil error. This mirrors v11
	// `Db::name('vod')->where('id', $id)->field(['status','recycled_at'])->find()`
	// and the `$row !== null` check in VodCounterService::isVisible / hitTotal.
	Find(ctx context.Context, id int64) (status publish.Status, recycledAt *time.Time, found bool, err error)
}

// SnapshotStore is the persistence boundary for the counter snapshot: read the
// persisted four-segment state (and hits_at) before an increment, and write the
// merged state back during a flush. The integrator implements it against the
// `vod` table (SELECT hits,hits_day,hits_week,hits_month,hits_at for the read;
// the ContentHitsFlusher UPDATE ... JOIN for the write); MemorySnapshotStore
// backs tests.
type SnapshotStore interface {
	// FindSnapshot returns the persisted counter state for id. A missing row
	// yields a zero Snapshot with a nil error (v11 HitsRoller::snapshot's
	// `?? 0` zero default); only a storage failure yields a non-nil error.
	FindSnapshot(ctx context.Context, id int64) (Snapshot, error)
	// WriteSnapshot persists snap for id. The flush only writes ids that
	// already carry a buffered increment, and only visible ids were incremented,
	// so an existing row is guaranteed by construction (v11 UPDATE ... JOIN
	// never inserts a missing row either).
	WriteSnapshot(ctx context.Context, id int64, snap Snapshot) error
}

// MemoryVisibility is one seeded visibility row for MemoryVisibilityStore.
type MemoryVisibility struct {
	Status     publish.Status
	RecycledAt *time.Time
}

// MemoryVisibilityStore is an in-memory VisibilityStore for tests and local
// development only. It is not shared across processes and must not be used to
// persist real data.
type MemoryVisibilityStore struct {
	mu   sync.RWMutex
	rows map[int64]memoryRow
}

type memoryRow struct {
	status     publish.Status
	recycledAt *time.Time
}

// NewMemoryVisibilityStore returns an in-memory store seeded with the given
// id→(status, recycledAt) pairs. A nil seed yields an empty store.
func NewMemoryVisibilityStore(seed map[int64]MemoryVisibility) *MemoryVisibilityStore {
	m := &MemoryVisibilityStore{rows: make(map[int64]memoryRow, len(seed))}
	for id, v := range seed {
		m.rows[id] = memoryRow{status: v.Status, recycledAt: v.RecycledAt}
	}
	return m
}

// Find implements VisibilityStore.
func (m *MemoryVisibilityStore) Find(_ context.Context, id int64) (publish.Status, *time.Time, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return 0, nil, false, nil
	}
	return r.status, r.recycledAt, true, nil
}

// MemorySnapshotStore is an in-memory SnapshotStore for tests and local
// development only. It is not shared across processes and must not be used to
// persist real data.
type MemorySnapshotStore struct {
	mu   sync.RWMutex
	rows map[int64]Snapshot
}

// NewMemorySnapshotStore returns an in-memory store seeded with the given
// id→snapshot pairs. A nil seed yields an empty store.
func NewMemorySnapshotStore(seed map[int64]Snapshot) *MemorySnapshotStore {
	m := &MemorySnapshotStore{rows: make(map[int64]Snapshot, len(seed))}
	for id, s := range seed {
		m.rows[id] = s
	}
	return m
}

// FindSnapshot implements SnapshotStore: a missing row yields the zero
// Snapshot with a nil error (v11 `?? 0`).
func (m *MemorySnapshotStore) FindSnapshot(_ context.Context, id int64) (Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rows[id], nil
}

// WriteSnapshot implements SnapshotStore.
func (m *MemorySnapshotStore) WriteSnapshot(_ context.Context, id int64, snap Snapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[id] = snap
	return nil
}
