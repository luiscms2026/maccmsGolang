package recordwrite

import (
	"context"
	"errors"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
)

// Store is the persistence boundary for the record write slice. A GORM adapter
// implements it in production over the `user_record` table; MemoryStore backs
// tests and local dev.
//
// Upsert must be a single atomic INSERT ... ON DUPLICATE KEY UPDATE keyed by
// the uk_user_obj unique index [user_id, mid, type, rid, sid, nid]: inserting
// the row when the key is absent, otherwise updating it in the same statement.
// On a collision it must:
//
//   - set created_at to row.CreatedAt;
//   - set touch to GREATEST(row.Touch, touch + 1) — the microsecond monotonic
//     guarantee: two writes landing in the same microsecond still advance the
//     counter by at least one, and a backwards clock cannot move it backwards;
//   - overwrite position/duration with row.Position/row.Duration unless
//     progressOmitted is true (v11 vod play with neither position nor duration
//     supplied preserves the existing progress).
//
// It returns the stored row including the final touch value. On insert, the
// position/duration are always stored (even when progressOmitted, matching the
// v11 INSERT of the clamped values — 0 when omitted).
type Store interface {
	Upsert(ctx context.Context, row Row, progressOmitted bool) (Row, error)
}

// fullKey is the complete uk_user_obj unique key: the caller's user_id plus the
// normalized object key. It is what the Store indexes on so two writes to the
// same (user_id, object) fold into one row while the same object for another
// user stays a distinct row.
type fullKey struct {
	userID uint32
	key    records.ObjectKey
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It mirrors the single-statement upsert semantics
// (including the GREATEST touch bump) under one mutex, which is the closest a
// non-database double can get to InnoDB's per-statement atomicity; the
// production GORM adapter must emit the real ON DUPLICATE KEY UPDATE.
type MemoryStore struct {
	mu         sync.Mutex
	rows       map[fullKey]Row
	failUpsert error // test hook: when non-nil, Upsert returns it
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[fullKey]Row)}
}

// FailUpsert makes Upsert return err until cleared with err == nil. It is the
// fault-injection hook proving the service propagates a storage failure instead
// of swallowing it.
func (m *MemoryStore) FailUpsert(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failUpsert = err
}

// Upsert implements Store with the single-statement upsert semantics described
// on the Store interface, under one mutex so every operation is indivisible
// within a process.
func (m *MemoryStore) Upsert(_ context.Context, row Row, progressOmitted bool) (Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failUpsert != nil {
		return Row{}, m.failUpsert
	}

	k := fullKey{userID: row.UserID, key: row.Key}
	if existing, ok := m.rows[k]; ok {
		updated := existing
		updated.CreatedAt = row.CreatedAt
		updated.Touch = greatestUint64(row.Touch, existing.Touch+1)
		if !progressOmitted {
			updated.Position = row.Position
			updated.Duration = row.Duration
		}
		m.rows[k] = updated
		return updated, nil
	}

	m.rows[k] = row
	return row, nil
}

// Count returns the number of stored rows for userID. It is a test/local-dev
// helper for asserting the uk_user_obj "one row per object key" invariant.
func (m *MemoryStore) Count(userID uint32) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k := range m.rows {
		if k.userID == userID {
			n++
		}
	}
	return n
}

// Get returns the stored row for (userID, object key) and whether it exists.
// It is a test/local-dev helper for asserting the stored progress directly.
func (m *MemoryStore) Get(userID uint32, key records.ObjectKey) (Row, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[fullKey{userID: userID, key: key}]
	return r, ok
}

// greatestUint64 is GREATEST(a, b): the larger value, used for the touch
// monotonic bump (max(new touch, old touch + 1)).
func greatestUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

// errNotConfigured is returned by a nil store fallback so a misconfigured
// Service never silently succeeds a write path.
var errNotConfigured = errors.New("recordwrite: store not configured")

// nilStore is the nil-store fallback: every write fails.
type nilStore struct{}

func (nilStore) Upsert(_ context.Context, _ Row, _ bool) (Row, error) {
	return Row{}, errNotConfigured
}
