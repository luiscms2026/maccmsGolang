package counter

import (
	"context"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
)

func utc(y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC)
}

// fixedNow is a deterministic clock shared by the G04 test so the echo and the
// flush merge agree on the same calendar boundaries.
var fixedNow = utc(2024, time.June, 5, 12, 0, 0)

// newCounter builds a Service and a Flusher over the same in-memory stores,
// both pinned to fixedNow, plus the in-memory buffer. It returns the buffer so
// tests can assert buffered state and drive the flush.
func newCounter(t *testing.T, visSeed map[int64]MemoryVisibility, snapSeed map[int64]Snapshot) (*Service, *Flusher, *MemorySnapshotStore, *MemoryBuffer) {
	t.Helper()
	vis := NewMemoryVisibilityStore(visSeed)
	snaps := NewMemorySnapshotStore(snapSeed)
	buf := NewMemoryBuffer()

	svc := New(vis, snaps, buf)
	svc.now = func() time.Time { return fixedNow }

	fl := NewFlusher(snaps)
	fl.now = func() time.Time { return fixedNow }

	return svc, fl, snaps, buf
}

// wantNotFound asserts err is ErrNotFound with the not_found machine code.
func wantNotFound(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want ErrNotFound (404 not_found)")
	}
	if code := Code(err); code != CodeNotFound {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", code, CodeNotFound, err)
	}
}

// TestD02 is the domain-02 entry for this slice. It owns the G04 acceptance
// 「播放计数可见性」 (docs/reference/domains/02-vod.md G.4): a status=1 film
// POST /api/vods/{id}/hit returns 200 with the four-segment count and two
// replays add exactly +2; a status=0 or recycled film returns 404 not_found.
// It is selected by `go test -run '^TestD02$'`, mirroring the other
// domain-slice entries (vodstate/vodaccess/vodsource).
func TestD02(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("hit_visible_returns_200_snapshot_and_replay_adds_two", testG04VisibleHit)
		t.Run("hit_invisible_or_recycled_returns_404_not_found", testG04InvisibleHit)
	})
}

// testG04VisibleHit reproduces the G04 acceptance verbatim: a status=1,
// not-recycled film hit twice returns the four-segment echo (first 1, second 2)
// and, after one flush, the persisted counters are exactly +2 with no double
// count.
func testG04VisibleHit(t *testing.T) {
	ctx := context.Background()
	svc, fl, snaps, buf := newCounter(t,
		map[int64]MemoryVisibility{1: {Status: publish.StatusApproved}},
		nil, // id 1 has a zero persisted snapshot (never hit)
	)

	first, err := svc.Hit(ctx, 1)
	if err != nil {
		t.Fatalf("Hit(1) first err = %v, want nil (200)", err)
	}
	if first != (Counts{Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1}) {
		t.Fatalf("Hit(1) first = %+v, want {1,1,1,1}", first)
	}

	// Replay: the echo must include the still-unflushed pending increment, so
	// the second hit reports 2 without the table having been written yet.
	second, err := svc.Hit(ctx, 1)
	if err != nil {
		t.Fatalf("Hit(1) second err = %v, want nil (200)", err)
	}
	if second != (Counts{Hits: 2, HitsDay: 2, HitsWeek: 2, HitsMonth: 2}) {
		t.Fatalf("Hit(1) second = %+v, want {2,2,2,2} (replay +2)", second)
	}

	// Persisted counters are still untouched before the flush (buffered).
	if snap, _ := snaps.FindSnapshot(ctx, 1); snap != (Snapshot{}) {
		t.Fatalf("pre-flush snapshot = %+v, want zero (still buffered)", snap)
	}

	res, err := fl.Flush(ctx, buf, NameHits)
	if err != nil {
		t.Fatalf("Flush(vod_hits) err = %v, want nil", err)
	}
	if res.Members != 1 {
		t.Fatalf("Flush members = %d, want 1", res.Members)
	}

	snap, _ := snaps.FindSnapshot(ctx, 1)
	// rolling merge on a never-hit row (hits_at=0) resets day/week/month to the
	// buffered chunk n=2; hits=2 and hits_at advances to the flush time.
	if snap.Hits != 2 || snap.HitsDay != 2 || snap.HitsWeek != 2 || snap.HitsMonth != 2 {
		t.Fatalf("post-flush snapshot = %+v, want hits/day/week/month all 2", snap)
	}
	if snap.HitsAt != fixedNow.Unix() {
		t.Fatalf("post-flush HitsAt = %d, want %d", snap.HitsAt, fixedNow.Unix())
	}
}

// testG04InvisibleHit reproduces the G04 negative half: status=0/2/3/4 (待审/
// 驳回/草稿/定时), a recycled status=1 film, and a missing id are all 404
// not_found, and none of them leaves a buffered increment.
func testG04InvisibleHit(t *testing.T) {
	ctx := context.Background()
	recycled := time.Now().Add(-time.Hour)
	svc, _, _, buf := newCounter(t,
		map[int64]MemoryVisibility{
			1: {Status: publish.StatusPending},
			2: {Status: publish.StatusRejected},
			3: {Status: publish.StatusDraft},
			4: {Status: publish.StatusScheduled},
			5: {Status: publish.StatusApproved, RecycledAt: &recycled},
		},
		nil,
	)

	for _, id := range []int64{1, 2, 3, 4, 5, 999999} {
		if _, err := svc.Hit(ctx, id); err == nil || Code(err) != CodeNotFound {
			t.Fatalf("Hit(%d) err = %v, want ErrNotFound (404 not_found)", id, err)
		}
	}

	// No buffered increment for any rejected id (v11 throws before incr).
	if pending, err := buf.Drain(ctx, NameHits); err != nil || len(pending) != 0 {
		t.Fatalf("after 404s, buffered pending = %+v (err=%v), want empty", pending, err)
	}
}

func TestVisible(t *testing.T) {
	now := time.Now()
	if !Visible(publish.StatusApproved, nil) {
		t.Fatal("Visible(1, nil) = false, want true")
	}
	if Visible(publish.StatusApproved, &now) {
		t.Fatal("Visible(1, recycled) = true, want false")
	}
	if Visible(publish.StatusPending, nil) {
		t.Fatal("Visible(0, nil) = true, want false")
	}
}

func TestHitTotal(t *testing.T) {
	ctx := context.Background()
	svc, fl, snaps, buf := newCounter(t,
		map[int64]MemoryVisibility{1: {Status: publish.StatusPending}}, // existence, not visibility
		nil,
	)

	// A non-approved film still exists, so HitTotal increments hits only.
	if err := svc.HitTotal(ctx, 1); err != nil {
		t.Fatalf("HitTotal(1) err = %v, want nil", err)
	}
	// A non-existent id is silently skipped (no buffer entry, no 404).
	if err := svc.HitTotal(ctx, 999999); err != nil {
		t.Fatalf("HitTotal(999999) err = %v, want nil", err)
	}

	if pending, _ := buf.Peek(ctx, NameHitsTotal, "1", FieldHits); pending != 1 {
		t.Fatalf("buffered vod_hits_total delta = %d, want 1", pending)
	}

	if _, err := fl.Flush(ctx, buf, NameHitsTotal); err != nil {
		t.Fatalf("Flush(vod_hits_total) err = %v, want nil", err)
	}

	snap, _ := snaps.FindSnapshot(ctx, 1)
	if snap.Hits != 1 || snap.HitsDay != 0 || snap.HitsWeek != 0 || snap.HitsMonth != 0 || snap.HitsAt != 0 {
		t.Fatalf("post total-only flush snapshot = %+v, want only Hits=1, others untouched", snap)
	}
}

func TestRoll(t *testing.T) {
	now := utc(2024, time.June, 5, 12, 0, 0)
	cases := []struct {
		name    string
		snap    Snapshot
		pending uint32
		want    Counts
	}{
		{
			name: "never hit -> all ones",
			snap: Snapshot{},
			want: Counts{Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1},
		},
		{
			name: "same day/week/month -> all +1",
			snap: Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
			want: Counts{Hits: 11, HitsDay: 6, HitsWeek: 7, HitsMonth: 8},
		},
		{
			name: "next day same week/month -> day resets",
			snap: Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 3, 8, 0, 0).Unix()},
			want: Counts{Hits: 11, HitsDay: 1, HitsWeek: 7, HitsMonth: 8},
		},
		{
			name: "40 days ago -> day/week/month all reset",
			snap: Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: now.AddDate(0, 0, -40).Unix()},
			want: Counts{Hits: 101, HitsDay: 1, HitsWeek: 1, HitsMonth: 1},
		},
		{
			name:    "pending added to all four",
			snap:    Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
			pending: 3,
			want:    Counts{Hits: 14, HitsDay: 9, HitsWeek: 10, HitsMonth: 11},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Roll(c.snap, c.pending, now); got != c.want {
				t.Fatalf("Roll(%+v, %d, %v) = %+v, want %+v", c.snap, c.pending, now, got, c.want)
			}
		})
	}
}

func TestRollWeekStartsSunday(t *testing.T) {
	// Saturday 23:59:59 → Sunday 00:00:01 resets day and week; Sunday→Monday
	// resets day only (both in the same Sunday-starting week).
	cases := []struct {
		name string
		old  time.Time
		now  time.Time
		want Counts
	}{
		{
			name: "saturday to sunday resets day and week",
			old:  utc(2024, time.June, 1, 23, 59, 59),
			now:  utc(2024, time.June, 2, 0, 0, 1),
			want: Counts{Hits: 11, HitsDay: 1, HitsWeek: 1, HitsMonth: 8},
		},
		{
			name: "sunday to monday resets day only",
			old:  utc(2024, time.June, 2, 23, 59, 59),
			now:  utc(2024, time.June, 3, 0, 0, 1),
			want: Counts{Hits: 11, HitsDay: 1, HitsWeek: 7, HitsMonth: 8},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap := Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: c.old.Unix()}
			if got := Roll(snap, 0, c.now); got != c.want {
				t.Fatalf("Roll(snap, 0, %v) = %+v, want %+v", c.now, got, c.want)
			}
		})
	}
}

func TestRollSaturatesAtMaxCount(t *testing.T) {
	now := utc(2024, time.June, 5, 12, 0, 0)
	snap := Snapshot{Hits: MaxCount, HitsDay: MaxCount, HitsWeek: MaxCount, HitsMonth: MaxCount, HitsAt: now.Unix()}
	got := Roll(snap, 1, now)
	if got.Hits != MaxCount || got.HitsDay != MaxCount || got.HitsWeek != MaxCount || got.HitsMonth != MaxCount {
		t.Fatalf("Roll at MaxCount = %+v, want all MaxCount", got)
	}
}

func TestMerge(t *testing.T) {
	now := utc(2024, time.June, 5, 12, 0, 0)
	cases := []struct {
		name string
		cur  Snapshot
		n    uint32
		want Snapshot
	}{
		{
			name: "same period accumulates all four",
			cur:  Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
			n:    3,
			want: Snapshot{Hits: 13, HitsDay: 8, HitsWeek: 9, HitsMonth: 10, HitsAt: now.Unix()},
		},
		{
			name: "40-day-old row resets day/week/month to n (rolling flush)",
			cur:  Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: now.AddDate(0, 0, -40).Unix()},
			n:    4,
			want: Snapshot{Hits: 104, HitsDay: 4, HitsWeek: 4, HitsMonth: 4, HitsAt: now.Unix()},
		},
		{
			name: "never-hit row (hits_at=0) resets day/week/month to n",
			cur:  Snapshot{Hits: 0, HitsDay: 0, HitsWeek: 0, HitsMonth: 0, HitsAt: 0},
			n:    2,
			want: Snapshot{Hits: 2, HitsDay: 2, HitsWeek: 2, HitsMonth: 2, HitsAt: now.Unix()},
		},
		{
			name: "saturate at column cap without wrapping",
			cur:  Snapshot{Hits: MaxCount - 1, HitsDay: MaxCount, HitsWeek: 0, HitsMonth: 0, HitsAt: now.Unix()},
			n:    2,
			want: Snapshot{Hits: MaxCount, HitsDay: MaxCount, HitsWeek: 2, HitsMonth: 2, HitsAt: now.Unix()},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Merge(c.cur, c.n, now); got != c.want {
				t.Fatalf("Merge(%+v, %d, %v) = %+v, want %+v", c.cur, c.n, now, got, c.want)
			}
		})
	}
}

func TestMergeZeroIsNoop(t *testing.T) {
	now := utc(2024, time.June, 5, 12, 0, 0)
	cur := Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: now.Add(-time.Hour).Unix()}
	if got := Merge(cur, 0, now); got != cur {
		t.Fatalf("Merge(cur, 0, now) = %+v, want unchanged %+v", got, cur)
	}
	if got := MergeTotal(cur, 0); got != cur {
		t.Fatalf("MergeTotal(cur, 0) = %+v, want unchanged %+v", got, cur)
	}
}

func TestMergeTotal(t *testing.T) {
	cur := Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: 1700000000}
	got := MergeTotal(cur, 4)
	want := Snapshot{Hits: 14, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: 1700000000}
	if got != want {
		t.Fatalf("MergeTotal(%+v, 4) = %+v, want %+v", cur, got, want)
	}
}

func TestFlushIdempotent(t *testing.T) {
	ctx := context.Background()
	snaps := NewMemorySnapshotStore(map[int64]Snapshot{1: {Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: fixedNow.Unix()}})
	buf := NewMemoryBuffer()
	fl := NewFlusher(snaps)
	fl.now = func() time.Time { return fixedNow }

	if err := buf.Incr(ctx, NameHits, "1", FieldHits, 1); err != nil {
		t.Fatal(err)
	}
	if err := buf.Incr(ctx, NameHits, "1", FieldHits, 1); err != nil {
		t.Fatal(err)
	}

	// First flush applies the +2 batch.
	res, err := fl.Flush(ctx, buf, NameHits)
	if err != nil {
		t.Fatalf("first Flush err = %v", err)
	}
	if res.Members != 1 {
		t.Fatalf("first Flush members = %d, want 1", res.Members)
	}
	snap, _ := snaps.FindSnapshot(ctx, 1)
	if snap.Hits != 12 || snap.HitsDay != 7 || snap.HitsWeek != 8 || snap.HitsMonth != 9 {
		t.Fatalf("after first flush snapshot = %+v, want {12,7,8,9}", snap)
	}

	// Second flush over the same (now empty) buffer is a no-op: no double count.
	res, err = fl.Flush(ctx, buf, NameHits)
	if err != nil {
		t.Fatalf("second Flush err = %v", err)
	}
	if res.Members != 0 {
		t.Fatalf("second Flush members = %d, want 0", res.Members)
	}
	snap2, _ := snaps.FindSnapshot(ctx, 1)
	if snap2 != snap {
		t.Fatalf("second flush changed snapshot: %+v -> %+v (must be idempotent)", snap, snap2)
	}
}

func TestModeForName(t *testing.T) {
	if m, err := ModeForName(NameHits); err != nil || m != ModeRolling {
		t.Fatalf("ModeForName(vod_hits) = %d, %v; want ModeRolling, nil", m, err)
	}
	if m, err := ModeForName(NameHitsTotal); err != nil || m != ModeTotal {
		t.Fatalf("ModeForName(vod_hits_total) = %d, %v; want ModeTotal, nil", m, err)
	}
	if _, err := ModeForName("vod_play_fail"); err != ErrUnknownBuffer {
		t.Fatalf("ModeForName(vod_play_fail) err = %v, want ErrUnknownBuffer", err)
	}
}

func TestFlushUnknownName(t *testing.T) {
	ctx := context.Background()
	fl := NewFlusher(NewMemorySnapshotStore(nil))
	buf := NewMemoryBuffer()
	if err := buf.Incr(ctx, "nope", "1", FieldHits, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := fl.Flush(ctx, buf, "nope"); err != ErrUnknownBuffer {
		t.Fatalf("Flush(unknown) err = %v, want ErrUnknownBuffer", err)
	}
}
