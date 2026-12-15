package hits

import (
	"context"
	"testing"
	"time"
)

func utc(y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC)
}

func TestMaxCount(t *testing.T) {
	if MaxCount != 4294967295 {
		t.Fatalf("MaxCount = %d, want 4294967295", MaxCount)
	}
}

func TestRoll(t *testing.T) {
	now := utc(2024, time.June, 5, 12, 0, 0)
	cases := []struct {
		name    string
		snap    Snapshot
		pending uint32
		want    Snapshot
	}{
		{
			name: "first hit, zero snapshot -> all ones",
			snap: Snapshot{},
			want: Snapshot{Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1},
		},
		{
			name: "same day/week/month -> all +1",
			snap: Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
			want: Snapshot{Hits: 11, HitsDay: 6, HitsWeek: 7, HitsMonth: 8, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
		},
		{
			name: "next day (same week/month) -> day resets",
			snap: Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 3, 8, 0, 0).Unix()},
			want: Snapshot{Hits: 11, HitsDay: 1, HitsWeek: 7, HitsMonth: 8, HitsAt: utc(2024, time.June, 3, 8, 0, 0).Unix()},
		},
		{
			name: "40 days ago -> day/week/month all reset",
			snap: Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: now.AddDate(0, 0, -40).Unix()},
			want: Snapshot{Hits: 101, HitsDay: 1, HitsWeek: 1, HitsMonth: 1, HitsAt: now.AddDate(0, 0, -40).Unix()},
		},
		{
			name: "Saturday -> following Wednesday resets day and week, keeps month",
			snap: Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 1, 23, 59, 59).Unix()},
			// now is 2024-06-05 (Wednesday): a different day and a different
			// Sunday-starting week than the snapshot, so day and week reset while
			// month (June) does not. The true Sunday boundary is pinned separately
			// by TestRollWeekStartsSunday.
			want: Snapshot{Hits: 11, HitsDay: 1, HitsWeek: 1, HitsMonth: 8, HitsAt: utc(2024, time.June, 1, 23, 59, 59).Unix()},
		},
		{
			name:    "pending added to all four counters",
			snap:    Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
			pending: 3,
			want:    Snapshot{Hits: 14, HitsDay: 9, HitsWeek: 10, HitsMonth: 11, HitsAt: utc(2024, time.June, 5, 0, 0, 0).Unix()},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Roll(c.snap, c.pending, now)
			if got != c.want {
				t.Fatalf("Roll(%+v, %d, %v) = %+v, want %+v", c.snap, c.pending, now, got, c.want)
			}
		})
	}
}

func TestRollUsesNowLocation(t *testing.T) {
	// The same instant expressed in two zones must not change the echo: the
	// calendar boundaries follow now's location, not the snapshot's.
	nowUTC := utc(2024, time.June, 5, 12, 0, 0)
	nowShanghai := nowUTC.In(time.FixedZone("CST", 8*3600))
	snap := Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: nowUTC.Add(-2 * time.Hour).Unix()}

	gotUTC := Roll(snap, 0, nowUTC)
	gotCST := Roll(snap, 0, nowShanghai)
	if gotUTC != gotCST {
		t.Fatalf("Roll in UTC = %+v, Roll in CST = %+v, want equal", gotUTC, gotCST)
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

// TestRollWeekStartsSunday pins the Sunday start-of-week boundary the echo
// uses (v11 getdate()['wday'] / YEARWEEK(x,0)): crossing Saturday→Sunday resets
// hits_week, but crossing Sunday→Monday does NOT (both fall in the same
// Sunday-starting week). This is the real-week boundary the white-box unit
// tests previously did not pin down (wave5 R16 P2#3).
func TestRollWeekStartsSunday(t *testing.T) {
	cases := []struct {
		name string
		old  time.Time
		now  time.Time
		want Snapshot
	}{
		{
			name: "Saturday 23:59:59 -> Sunday 00:00:01 resets day and week, keeps month",
			old:  utc(2024, time.June, 1, 23, 59, 59),
			now:  utc(2024, time.June, 2, 0, 0, 1),
			want: Snapshot{Hits: 11, HitsDay: 1, HitsWeek: 1, HitsMonth: 8},
		},
		{
			name: "Sunday 23:59:59 -> Monday 00:00:01 resets day only, keeps week",
			old:  utc(2024, time.June, 2, 23, 59, 59),
			now:  utc(2024, time.June, 3, 0, 0, 1),
			want: Snapshot{Hits: 11, HitsDay: 1, HitsWeek: 7, HitsMonth: 8},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap := Snapshot{Hits: 10, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: c.old.Unix()}
			got := Roll(snap, 0, c.now)
			want := c.want
			want.HitsAt = c.old.Unix() // Roll leaves HitsAt unchanged.
			if got != want {
				t.Fatalf("Roll(snap, 0, %v) = %+v, want %+v", c.now, got, want)
			}
		})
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
			name: "non-rolling: 40-day-old channel keeps day/week/month accumulating (PHP LiveCounterHttpTest D28)",
			cur:  Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: now.AddDate(0, 0, -40).Unix()},
			n:    4,
			want: Snapshot{Hits: 104, HitsDay: 9, HitsWeek: 10, HitsMonth: 11, HitsAt: now.Unix()},
		},
		{
			name: "null hits_at never-hit channel accumulates from its own values (PHP LiveCounterHttpTest liveNew)",
			cur:  Snapshot{Hits: 10, HitsDay: 1, HitsWeek: 2, HitsMonth: 3, HitsAt: 0},
			n:    1,
			want: Snapshot{Hits: 11, HitsDay: 2, HitsWeek: 3, HitsMonth: 4, HitsAt: now.Unix()},
		},
		{
			name: "saturate at column cap without wrapping",
			cur:  Snapshot{Hits: MaxCount - 1, HitsDay: MaxCount, HitsWeek: 0, HitsMonth: 0},
			n:    2,
			want: Snapshot{Hits: MaxCount, HitsDay: MaxCount, HitsWeek: 2, HitsMonth: 2, HitsAt: now.Unix()},
		},
		{
			name: "hits_at always advances to flush time",
			cur:  Snapshot{Hits: 1, HitsDay: 1, HitsWeek: 1, HitsMonth: 1, HitsAt: now.Add(-time.Hour).Unix()},
			n:    1,
			want: Snapshot{Hits: 2, HitsDay: 2, HitsWeek: 2, HitsMonth: 2, HitsAt: now.Unix()},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Merge(c.cur, c.n, now)
			if got != c.want {
				t.Fatalf("Merge(%+v, %d, %v) = %+v, want %+v", c.cur, c.n, now, got, c.want)
			}
		})
	}
}

// TestMergeZeroIsNoop locks the v11 upsertChunk skip contract for a zero
// increment: `if ($n <= 0) continue` / `if ($i === 0) return` means no column —
// including hits_at — is touched for n=0 (wave5 R16 P2#1).
func TestMergeZeroIsNoop(t *testing.T) {
	now := utc(2024, time.June, 5, 12, 0, 0)
	cur := Snapshot{Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: now.Add(-time.Hour).Unix()}
	got := Merge(cur, 0, now)
	if got != cur {
		t.Fatalf("Merge(cur, 0, now) = %+v, want unchanged %+v", got, cur)
	}
}

func TestServiceSnapshot(t *testing.T) {
	seed := map[uint32]Snapshot{
		1: {Hits: 100, HitsDay: 5, HitsWeek: 6, HitsMonth: 7, HitsAt: 1700000000},
	}
	svc := New(NewMemoryStore(seed))
	ctx := context.Background()

	got, err := svc.Snapshot(ctx, 1)
	if err != nil {
		t.Fatalf("Snapshot(1) err = %v, want nil", err)
	}
	if got != seed[1] {
		t.Fatalf("Snapshot(1) = %+v, want %+v", got, seed[1])
	}

	// A missing row is a zero snapshot with no error (v11 `?? 0` default).
	got, err = svc.Snapshot(ctx, 999999)
	if err != nil {
		t.Fatalf("Snapshot(999999) err = %v, want nil", err)
	}
	if got != (Snapshot{}) {
		t.Fatalf("Snapshot(999999) = %+v, want zero Snapshot", got)
	}
}
