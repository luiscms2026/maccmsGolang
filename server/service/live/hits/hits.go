// Package hits implements the D13 live-channel hit-count slice: the persisted
// counter snapshot (v11 HitsRoller::snapshot) and the two merge rules the
// counter flow applies to it.
//
//   - Roll — the rolling echo returned by POST /api/lives/{id}/hit (v11
//     HitsRoller::roll): snapshot + this hit, with hits_day/hits_week/
//     hits_month rolling reset relative to "now", then the pending buffered
//     increment added to all four counters.
//   - Merge — the non-rolling flush merge (v11 ContentHitsFlusher with
//     rolling=false, via LiveHitsFlusher): all four counters are incremented
//     by the buffered chunk unconditionally — day/week/month never reset —
//     and saturated at the uint32 column cap.
//
// The two rules are deliberately asymmetric, exactly as in v11: the echo rolls
// (it is the v10 Ajax::hits algorithm), while the persisted value does not
// (v10 api\Live::hit does `setInc` on all four columns and never rolls — PS
// D28 ruling). So a channel last hit 40 days ago echoes hits_day=1 but flushes
// hits_day=old+4.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Store interface (read) so the integrator can plug the `live`
// table without editing this package; until then tests run against an
// in-memory store with synthetic values. No database, cache or network is
// touched.
//
// Out of scope for this slice and left to the integrator:
//
//   - the visibility gate (LiveCounterService::isVisible — see the sibling
//     live/visibility package);
//   - the CounterBuffer peek/incr itself (16-domain buffer, not this slice);
//   - the actual SQL upsert (ContentHitsFlusher::upsertChunk, owned by the
//     16-domain shared flusher) and the BufferFlushService scheduling.
package hits

import (
	"context"
	"sync"
	"time"
)

// MaxCount is the uint32 column cap for live.hits / hits_day / hits_week /
// hits_month (MySQL INT UNSIGNED; v11 ContentHitsFlusher clamps with
// LEAST(..., 4294967295) to avoid the 1264 out-of-range error).
const MaxCount uint32 = 4294967295

// Snapshot is the persisted counter state of one live channel, read by v11
// HitsRoller::snapshot (app/common/util/HitsRoller.php): the four hit columns
// plus the last-hit timestamp. A missing row is all zeros (HitsAt=0).
type Snapshot struct {
	Hits      uint32
	HitsDay   uint32
	HitsWeek  uint32
	HitsMonth uint32
	// HitsAt is the last-hit unix timestamp in seconds; 0 means the channel has
	// never been hit (hits_at NULL). v11 converts the DB DATETIME with
	// strtotime and maps empty/NULL to 0.
	HitsAt int64
}

// Store is the persistence boundary for the counter snapshot read. The
// integrator implements it against the `live` table; MemoryStore backs tests.
type Store interface {
	// FindSnapshot returns the persisted counter state for id. A missing row
	// yields a zero Snapshot with a nil error (v11 HitsRoller::snapshot's
	// `?? 0` zero default); only a storage failure yields a non-nil error.
	FindSnapshot(ctx context.Context, id uint32) (Snapshot, error)
}

// Service implements the D13 live-channel hit-count snapshot read.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Snapshot returns the persisted counter state for id: zero when the row does
// not exist, the storage error otherwise.
func (s *Service) Snapshot(ctx context.Context, id uint32) (Snapshot, error) {
	return s.store.FindSnapshot(ctx, id)
}

// Roll computes the echo returned by POST /api/lives/{id}/hit (v11
// HitsRoller::roll): snapshot + this hit (+1), with hits_day / hits_week /
// hits_month rolling reset relative to now, then pending buffered increments
// added to all four counters. The week starts on Sunday (v11 Ajax::hits wday
// and ContentHitsFlusher YEARWEEK(x, 0) share this start-of-week). The
// returned HitsAt is left unchanged — v11's echo serializes only the four
// counters, not hits_at.
//
// now carries the location used for the calendar boundaries (v11 getdate /
// mktime run in the server default timezone); snap.HitsAt is interpreted in
// the same location.
func Roll(snap Snapshot, pending uint32, now time.Time) Snapshot {
	out := snap
	old := time.Unix(snap.HitsAt, 0).In(now.Location())

	out.Hits = satAdd(snap.Hits, 1)
	if sameDay(old, now) {
		out.HitsDay = satAdd(snap.HitsDay, 1)
	} else {
		out.HitsDay = 1
	}
	if sameWeek(old, now) {
		out.HitsWeek = satAdd(snap.HitsWeek, 1)
	} else {
		out.HitsWeek = 1
	}
	if sameMonth(old, now) {
		out.HitsMonth = satAdd(snap.HitsMonth, 1)
	} else {
		out.HitsMonth = 1
	}

	if pending > 0 {
		out.Hits = satAdd(out.Hits, pending)
		out.HitsDay = satAdd(out.HitsDay, pending)
		out.HitsWeek = satAdd(out.HitsWeek, pending)
		out.HitsMonth = satAdd(out.HitsMonth, pending)
	}
	return out
}

// Merge computes the non-rolling flush merge (v11 ContentHitsFlusher with
// rolling=false, via LiveHitsFlusher): all four counters are incremented by n
// unconditionally — day/week/month never reset — saturated at MaxCount, and
// HitsAt is set to now. This is the persisted row after a buffered chunk of n
// hits is flushed.
//
// n==0 is a no-op returning cur unchanged: v11 upsertChunk skips rows whose
// increment is not positive (`if ($n <= 0) continue`) and returns early when
// the whole chunk is empty (`if ($i === 0) return`), so no column — including
// hits_at — is touched. Callers must still drop a row that no longer exists
// (v11 UPDATE ... JOIN does not re-insert); Merge only transforms an existing
// row.
func Merge(cur Snapshot, n uint32, now time.Time) Snapshot {
	if n == 0 {
		return cur
	}
	out := cur
	out.Hits = satAdd(cur.Hits, n)
	out.HitsDay = satAdd(cur.HitsDay, n)
	out.HitsWeek = satAdd(cur.HitsWeek, n)
	out.HitsMonth = satAdd(cur.HitsMonth, n)
	out.HitsAt = now.Unix()
	return out
}

// satAdd is the unsigned saturation add used by both merge rules: the result
// is clamped to MaxCount (v11 LEAST(CAST(... AS SIGNED) + n, 4294967295) for
// the flush). v11's echo is a 64-bit PHP int and does not clamp, but the
// uint32 return type saturates instead of wrapping; the persisted columns can
// never exceed MaxCount anyway, so the divergence is unreachable after any
// flush.
func satAdd(a, b uint32) uint32 {
	s := uint64(a) + uint64(b)
	if s > uint64(MaxCount) {
		return MaxCount
	}
	return uint32(s)
}

// sameDay reports whether a and b fall on the same calendar day in b's
// location.
func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// sameMonth reports whether a and b fall in the same calendar month in b's
// location.
func sameMonth(a, b time.Time) bool {
	ay, am, _ := a.Date()
	by, bm, _ := b.Date()
	return ay == by && am == bm
}

// sameWeek reports whether a and b fall in the same Sunday-starting week (v11
// wday / YEARWEEK(x, 0): Sunday is the first day of the week).
func sameWeek(a, b time.Time) bool {
	return weekStart(a).Equal(weekStart(b))
}

// weekStart returns the Sunday 00:00:00 that begins the week containing t, in
// t's location. AddDate (not Add of a fixed duration) keeps this correct
// across DST and month boundaries.
func weekStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location()).AddDate(0, 0, -int(t.Weekday()))
}

// MemoryStore is an in-memory Store for tests and local development only. It
// is not shared across processes and must not be used to persist real data.
type MemoryStore struct {
	mu  sync.RWMutex
	row map[uint32]Snapshot
}

// NewMemoryStore returns an in-memory store seeded with the given id→snapshot
// pairs. A nil seed yields an empty store.
func NewMemoryStore(seed map[uint32]Snapshot) *MemoryStore {
	m := &MemoryStore{row: make(map[uint32]Snapshot, len(seed))}
	for id, s := range seed {
		m.row[id] = s
	}
	return m
}

// FindSnapshot implements Store.
func (m *MemoryStore) FindSnapshot(_ context.Context, id uint32) (Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.row[id], nil
}
