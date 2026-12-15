// Package counter implements the D02 「播放计数与顶踩/评分」 hit-count slice
// for the vod domain: the visibility gate that admits only status=1 (已审) and
// not-recycled films, the four-segment hit-count echo returned by
// POST /api/vods/{id}/hit (v11 VodCounterService::hit → HitsRoller), and the
// CounterBuffer batch write-back transform (v11 CounterBuffer::incr/peek plus
// ContentHitsFlusher with rolling=true / totalOnly=true).
//
// Semantics mirror v11:
//
//   - VodCounterService::hit (app/common/service/VodCounterService.php): the
//     film must be visible — status==1 AND recycled_at IS NULL — or the call
//     fails with not_found (HTTP 404). The echo is the persisted snapshot read
//     BEFORE the increment, plus the pending buffered increment
//     (CounterBuffer::peek), plus this hit, rolled by day/week/month (v10
//     Ajax::hits, issue #827). The increment itself is buffered, not written
//     synchronously.
//
//   - VodCounterService::hitTotal: the legacy detail_inc_hits entry (issue #7)
//     increments only the hits column, performs NO visibility check and never
//     404s — a non-existent id is simply not buffered.
//
//   - CounterBuffer: Incr/Peek accumulate and read pending increments per
//     (name, member, field); the Flusher drains them in one atomic step and
//     merges them into the persisted snapshot, so a replayed flush is a no-op
//     (idempotent batch write-back). The rolling merge resets hits_day /
//     hits_week / hits_month to the buffered increment when hits_at is in an
//     earlier period, exactly as ContentHitsFlusher's UPDATE ... JOIN does;
//     the week starts on Sunday (YEARWEEK(x, 0), not ISO Monday).
//
// The package is a pure, self-contained slice: no database, cache or network.
// Persistence is expressed through the VisibilityStore / SnapshotStore
// interfaces and the accumulation through Buffer, so the integrator plugs the
// real vod table, the Valkey counter hash and the shared 16-domain flush
// transaction without editing this package; until then tests run against
// in-memory stores. The 300s visibility/existence cache (CacheKey) and the
// Valkey RENAME/HDEL/buffer_flush_log crash-recovery machinery are left to the
// integrator (see store.go and buffer.go notes).
package counter

import "time"

// MaxCount is the uint32 column cap for vod.hits / hits_day / hits_week /
// hits_month (MySQL INT UNSIGNED; v11 ContentHitsFlusher clamps with
// LEAST(..., 4294967295) to avoid the 1264 out-of-range error).
const MaxCount uint32 = 4294967295

// Snapshot is the persisted counter state of one vod row, read by v11
// HitsRoller::snapshot (app/common/util/HitsRoller.php): the four hit columns
// plus the last-hit timestamp. A missing row is all zeros (HitsAt=0).
type Snapshot struct {
	Hits      uint32
	HitsDay   uint32
	HitsWeek  uint32
	HitsMonth uint32
	// HitsAt is the last-hit unix timestamp in seconds; 0 means the film has
	// never been hit (hits_at NULL). v11 converts the DB DATETIME with
	// strtotime and maps empty/NULL to 0.
	HitsAt int64
}

// Counts is the four-segment echo returned by POST /api/vods/{id}/hit — the
// openapi HitCounts schema (hits, hits_day, hits_week, hits_month). It is the
// rolled snapshot (persisted + pending + this hit) and carries no hits_at.
type Counts struct {
	Hits      uint32
	HitsDay   uint32
	HitsWeek  uint32
	HitsMonth uint32
}

// Roll computes the echo returned by POST /api/vods/{id}/hit (v11
// HitsRoller::roll): snapshot + this hit (+1), with hits_day / hits_week /
// hits_month rolling reset relative to now, then the pending buffered
// increments added to all four counters. The week starts on Sunday (v11 Ajax::hits
// wday and ContentHitsFlusher YEARWEEK(x, 0) share this start-of-week).
//
// now carries the location used for the calendar boundaries (v11 getdate /
// mktime run in the server default timezone); snap.HitsAt is interpreted in
// the same location.
func Roll(snap Snapshot, pending uint32, now time.Time) Counts {
	out := Counts{Hits: snap.Hits, HitsDay: snap.HitsDay, HitsWeek: snap.HitsWeek, HitsMonth: snap.HitsMonth}
	old := time.Unix(snap.HitsAt, 0).In(now.Location())

	out.Hits = satAdd(out.Hits, 1)
	if sameDay(old, now) {
		out.HitsDay = satAdd(out.HitsDay, 1)
	} else {
		out.HitsDay = 1
	}
	if sameWeek(old, now) {
		out.HitsWeek = satAdd(out.HitsWeek, 1)
	} else {
		out.HitsWeek = 1
	}
	if sameMonth(old, now) {
		out.HitsMonth = satAdd(out.HitsMonth, 1)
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

// Merge computes the rolling flush merge (v11 ContentHitsFlusher with
// rolling=true, via VodHitsFlusher for name "vod_hits"): hits always increments
// by n; hits_day / hits_week / hits_month increment by n only when hits_at is
// in the same day / Sunday-starting week / month as now, and otherwise reset to
// n (the buffered chunk, because the previous period has passed). hits_at is
// set to now. All four counters saturate at MaxCount.
//
// A nil/NULL hits_at (HitsAt==0) is treated as "not in the current period", so
// a never-hit row resets day/week/month to n (v11 `hits_at IS NOT NULL AND ...`
// is false → LEAST(n, MAX)).
//
// n==0 is a no-op returning cur unchanged: v11 upsertChunk skips rows whose
// increment is not positive (`if ($n <= 0) continue`) and returns early when
// the whole chunk is empty, so no column — including hits_at — is touched.
func Merge(cur Snapshot, n uint32, now time.Time) Snapshot {
	if n == 0 {
		return cur
	}
	out := cur
	out.Hits = satAdd(cur.Hits, n)
	old := time.Unix(cur.HitsAt, 0).In(now.Location())
	if cur.HitsAt != 0 && sameDay(old, now) {
		out.HitsDay = satAdd(cur.HitsDay, n)
	} else {
		out.HitsDay = n
	}
	if cur.HitsAt != 0 && sameWeek(old, now) {
		out.HitsWeek = satAdd(cur.HitsWeek, n)
	} else {
		out.HitsWeek = n
	}
	if cur.HitsAt != 0 && sameMonth(old, now) {
		out.HitsMonth = satAdd(cur.HitsMonth, n)
	} else {
		out.HitsMonth = n
	}
	out.HitsAt = now.Unix()
	return out
}

// MergeTotal computes the total-only flush merge (v11 ContentHitsFlusher with
// totalOnly=true, via VodHitsTotalFlusher for name "vod_hits_total"): only hits
// increments by n; hits_day / hits_week / hits_month / hits_at are untouched.
// n==0 is a no-op, mirroring upsertChunk's skip of non-positive increments.
func MergeTotal(cur Snapshot, n uint32) Snapshot {
	if n == 0 {
		return cur
	}
	out := cur
	out.Hits = satAdd(cur.Hits, n)
	return out
}

// satAdd is the unsigned saturation add: the result is clamped to MaxCount
// (v11 LEAST(CAST(... AS SIGNED) + n, 4294967295) for the flush).
func satAdd(a, b uint32) uint32 {
	s := uint64(a) + uint64(b)
	if s > uint64(MaxCount) {
		return MaxCount
	}
	return uint32(s)
}

// sameDay reports whether a and b fall on the same calendar day in b's location.
func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// sameMonth reports whether a and b fall in the same calendar month in b's location.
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
