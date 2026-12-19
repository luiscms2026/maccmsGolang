package statrollup

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// fixedNow is the frozen clock used by the service tests.
func fixedNow() time.Time {
	return time.Date(2026, 9, 20, 14, 37, 0, 0, time.UTC)
}

// errorStore fails ComputeMetrics with a fixed error; upserts are no-ops. It
// pins the failure-path contract: a persistence error is returned verbatim,
// never rewritten into a skip or a fake success.
type errorStore struct{ err error }

func (e *errorStore) ComputeMetrics(context.Context, string, string) (Metrics, error) {
	return Metrics{}, e.err
}
func (e *errorStore) UpsertHour(context.Context, string, Metrics) error { return nil }
func (e *errorStore) UpsertDay(context.Context, string, Metrics) error  { return nil }

// TestRollupHourFieldSemantics locks the v11 field semantics for the hour
// granularity (pv/uv/session/bounce/events), including the orphan-PV and
// lifetime-bounce rules, mirroring StatRollupServiceTest::rollupHour.
func TestRollupHourFieldSemantics(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	// sessionA: 2 PVs → not bounce; sessionB: 0 PVs → bounce; sessionC: 1 PV
	// → bounce; sessionD: next hour → excluded.
	store.SeedSession("sA", "v1", "2026-09-20 13:05:00")
	store.SeedSession("sB", "v1", "2026-09-20 13:10:00")
	store.SeedSession("sC", "v2", "2026-09-20 13:15:00")
	store.SeedSession("sD", "v3", "2026-09-20 14:05:00")
	store.SeedPV("sA", "2026-09-20 13:06:00")
	store.SeedPV("sA", "2026-09-20 13:06:30")
	store.SeedPV("sC", "2026-09-20 13:16:00")
	store.SeedPV("orphan", "2026-09-20 13:20:00") // orphan PV
	store.SeedEvent("vod_play_start", "2026-09-20 13:07:00")
	store.SeedEvent("vod_play_start", "2026-09-20 13:09:00")
	store.SeedEvent("search_submit", "2026-09-20 13:11:00")

	res, err := New(store, WithClock(fixedNow)).RollupHour(ctx, "2026-09-20 13:00")
	if err != nil {
		t.Fatalf("RollupHour: %v", err)
	}
	if res.BucketStart != "2026-09-20 13:00:00" {
		t.Fatalf("BucketStart = %q, want 2026-09-20 13:00:00", res.BucketStart)
	}
	if res.PvCount != 4 { // 2(A) + 0(B) + 1(C) + 1(orphan)
		t.Fatalf("PvCount = %d, want 4", res.PvCount)
	}
	if res.SessionCount != 3 { // A/B/C
		t.Fatalf("SessionCount = %d, want 3", res.SessionCount)
	}
	if res.UvCount != 2 { // A+B share v1, C is v2
		t.Fatalf("UvCount = %d, want 2", res.UvCount)
	}
	if res.BounceSessionCount != 2 { // B (0 PV), C (1 PV)
		t.Fatalf("BounceSessionCount = %d, want 2", res.BounceSessionCount)
	}
	wantEvents := map[string]int{"vod_play_start": 2, "search_submit": 1}
	if !reflect.DeepEqual(res.EventCounts, wantEvents) {
		t.Fatalf("EventCounts = %v, want %v", res.EventCounts, wantEvents)
	}
	if store.HourCount() != 1 {
		t.Fatalf("stat_hour rows = %d, want 1", store.HourCount())
	}
}

// TestRollupDayFieldSemantics locks the day window: same metrics, window from
// hour to day.
func TestRollupDayFieldSemantics(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 08:00:00")
	store.SeedSession("sB", "v2", "2026-09-20 23:59:00")
	store.SeedSession("sC", "v3", "2026-09-21 00:00:00") // next day, excluded
	store.SeedPV("sA", "2026-09-20 08:01:00")
	store.SeedPV("sB", "2026-09-20 23:59:30")
	store.SeedEvent("search_submit", "2026-09-20 08:02:00")

	res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "2026-09-20")
	if err != nil {
		t.Fatalf("RollupDay: %v", err)
	}
	if res.BucketDate != "2026-09-20" {
		t.Fatalf("BucketDate = %q, want 2026-09-20", res.BucketDate)
	}
	if res.PvCount != 2 || res.SessionCount != 2 || res.UvCount != 2 || res.BounceSessionCount != 2 {
		t.Fatalf("metrics = pv:%d session:%d uv:%d bounce:%d, want 2/2/2/2",
			res.PvCount, res.SessionCount, res.UvCount, res.BounceSessionCount)
	}
	if !reflect.DeepEqual(res.EventCounts, map[string]int{"search_submit": 1}) {
		t.Fatalf("EventCounts = %v, want {search_submit:1}", res.EventCounts)
	}
	if store.DayCount() != 1 {
		t.Fatalf("stat_day rows = %d, want 1", store.DayCount())
	}
}

// TestUvCountUsesVisitorID locks issue #1950: UV is COUNT(DISTINCT
// non-empty visitor_id) — not (ip_truncated, device_category).
func TestUvCountUsesVisitorID(t *testing.T) {
	ctx := context.Background()
	t.Run("distinct_nonempty_visitor_ids", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("a", "visitor-a", "2026-10-01 09:00:00")
		store.SeedSession("b", "visitor-b", "2026-10-01 09:05:00")
		res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "2026-10-01")
		if err != nil {
			t.Fatalf("RollupDay: %v", err)
		}
		if res.SessionCount != 2 || res.UvCount != 2 {
			t.Fatalf("session/uv = %d/%d, want 2/2", res.SessionCount, res.UvCount)
		}
	})
	t.Run("empty_visitor_ids_excluded", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("a", "", "2026-10-01 10:00:00")
		store.SeedSession("b", "", "2026-10-01 10:05:00")
		store.SeedSession("c", "v1", "2026-10-01 10:10:00")
		res, err := New(store, WithClock(fixedNow)).RollupHour(ctx, "2026-10-01 10:00")
		if err != nil {
			t.Fatalf("RollupHour: %v", err)
		}
		if res.SessionCount != 3 || res.UvCount != 1 {
			t.Fatalf("session/uv = %d/%d, want 3/1", res.SessionCount, res.UvCount)
		}
	})
	t.Run("all_empty_visitor_ids_zero_uv", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("a", "", "2026-10-02 09:00:00")
		store.SeedSession("b", "", "2026-10-02 09:05:00")
		res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "2026-10-02")
		if err != nil {
			t.Fatalf("RollupDay: %v", err)
		}
		if res.SessionCount != 2 || res.UvCount != 0 {
			t.Fatalf("session/uv = %d/%d, want 2/0", res.SessionCount, res.UvCount)
		}
	})
}

// TestRollupIdempotent locks the idempotency contract: replaying the same
// bucket converges to one row with stable counts (DELETE+INSERT), never a
// second row or an accumulated count.
func TestRollupIdempotent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
	store.SeedPV("sA", "2026-09-20 09:06:00")
	store.SeedEvent("ad_click", "2026-09-20 09:07:00")

	svc := New(store, WithClock(fixedNow))
	first, err := svc.RollupHour(ctx, "2026-09-20 09:00")
	if err != nil {
		t.Fatalf("first RollupHour: %v", err)
	}
	second, err := svc.RollupHour(ctx, "2026-09-20 09:00")
	if err != nil {
		t.Fatalf("second RollupHour: %v", err)
	}
	third, err := svc.RollupHour(ctx, "2026-09-20 09:00")
	if err != nil {
		t.Fatalf("third RollupHour: %v", err)
	}
	if store.HourCount() != 1 {
		t.Fatalf("stat_hour rows = %d, want 1", store.HourCount())
	}
	if first.PvCount != 1 {
		t.Fatalf("PvCount = %d, want 1 (not 3)", first.PvCount)
	}
	if !reflect.DeepEqual(first.Metrics, second.Metrics) || !reflect.DeepEqual(second.Metrics, third.Metrics) {
		t.Fatalf("replay drifted: %+v / %+v / %+v", first.Metrics, second.Metrics, third.Metrics)
	}
}

// TestRollupRecomputeReflectsLateData locks the "recompute from scratch, not
// accumulate" rule: late detail rows change the aggregate, and the row stays a
// single row.
func TestRollupRecomputeReflectsLateData(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 10:05:00")
	store.SeedPV("sA", "2026-09-20 10:06:00")

	svc := New(store, WithClock(fixedNow))
	first, err := svc.RollupHour(ctx, "2026-09-20 10:00")
	if err != nil {
		t.Fatalf("first RollupHour: %v", err)
	}
	if first.PvCount != 1 || first.SessionCount != 1 {
		t.Fatalf("first = pv:%d session:%d, want 1/1", first.PvCount, first.SessionCount)
	}

	store.SeedSession("sB", "v2", "2026-09-20 10:20:00")
	store.SeedPV("sB", "2026-09-20 10:21:00")

	second, err := svc.RollupHour(ctx, "2026-09-20 10:00")
	if err != nil {
		t.Fatalf("second RollupHour: %v", err)
	}
	if second.PvCount != 2 || second.SessionCount != 2 {
		t.Fatalf("second = pv:%d session:%d, want 2/2", second.PvCount, second.SessionCount)
	}
	if store.HourCount() != 1 {
		t.Fatalf("stat_hour rows = %d, want 1", store.HourCount())
	}
}

// TestRollupIdempotentScope locks the delete-condition scope bidirectionally:
// recomputing a later bucket must not delete an earlier bucket's row, and vice
// versa (the v11 delete uses `= bucket`, never `<=` or `>=`).
func TestRollupIdempotentScope(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-24 08:05:00")
	store.SeedPV("sA", "2026-09-24 08:06:00")
	store.SeedSession("sB", "v2", "2026-09-24 09:05:00")
	store.SeedPV("sB", "2026-09-24 09:06:00")
	store.SeedPV("sB", "2026-09-24 09:07:00")

	svc := New(store, WithClock(fixedNow))
	a1, err := svc.RollupHour(ctx, "2026-09-24 08:00")
	if err != nil {
		t.Fatalf("RollupHour 08:00: %v", err)
	}
	b1, err := svc.RollupHour(ctx, "2026-09-24 09:00")
	if err != nil {
		t.Fatalf("RollupHour 09:00: %v", err)
	}
	if store.HourCount() != 2 {
		t.Fatalf("stat_hour rows = %d, want 2", store.HourCount())
	}

	// Recompute the later bucket; the earlier one must survive.
	if _, err := svc.RollupHour(ctx, "2026-09-24 09:00"); err != nil {
		t.Fatalf("recompute 09:00: %v", err)
	}
	if store.HourCount() != 2 {
		t.Fatalf("stat_hour rows after recompute 09:00 = %d, want 2", store.HourCount())
	}
	aAfter, ok := store.Hour("2026-09-24 08:00:00")
	if !ok || aAfter.PvCount != a1.PvCount || aAfter.SessionCount != a1.SessionCount {
		t.Fatalf("earlier bucket drifted: %+v (want pv=%d session=%d)", aAfter, a1.PvCount, a1.SessionCount)
	}

	// Recompute the earlier bucket; the later one must survive.
	if _, err := svc.RollupHour(ctx, "2026-09-24 08:00"); err != nil {
		t.Fatalf("recompute 08:00: %v", err)
	}
	if store.HourCount() != 2 {
		t.Fatalf("stat_hour rows after recompute 08:00 = %d, want 2", store.HourCount())
	}
	bAfter, ok := store.Hour("2026-09-24 09:00:00")
	if !ok || bAfter.PvCount != b1.PvCount || bAfter.SessionCount != b1.SessionCount {
		t.Fatalf("later bucket drifted: %+v (want pv=%d session=%d)", bAfter, b1.PvCount, b1.SessionCount)
	}
}

// TestResolveHourBucketFormat locks the --at parsing for the hour granularity
// (v11 resolveHourBucket): "Y-m-d H:i" and "Y-m-d H:i:s" are accepted and
// floored to the hour; anything else is ErrInvalidAt.
func TestResolveHourBucketFormat(t *testing.T) {
	cases := []struct {
		name string
		at   string
		want string
	}{
		{"minute_form", "2026-09-20 13:00", "2026-09-20 13:00:00"},
		{"second_form", "2026-09-20 13:00:00", "2026-09-20 13:00:00"},
		{"floored_minute", "2026-09-20 13:30", "2026-09-20 13:00:00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveHourBucket(fixedNow(), tc.at)
			if err != nil {
				t.Fatalf("resolveHourBucket(%q) err = %v, want nil", tc.at, err)
			}
			if got != tc.want {
				t.Fatalf("resolveHourBucket(%q) = %q, want %q", tc.at, got, tc.want)
			}
		})
	}

	if _, err := resolveHourBucket(fixedNow(), "not-a-date"); !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("resolveHourBucket(not-a-date) err = %v, want ErrInvalidAt", err)
	}
	if _, err := resolveHourBucket(fixedNow(), "2026-09-20"); !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("resolveHourBucket(2026-09-20) err = %v, want ErrInvalidAt", err)
	}
}

// TestResolveDayBucketFormat locks the --at parsing for the day granularity
// (v11 resolveDayBucket): only a round-tripping "Y-m-d" is accepted.
func TestResolveDayBucketFormat(t *testing.T) {
	got, err := resolveDayBucket(fixedNow(), "2026-09-20")
	if err != nil || got != "2026-09-20" {
		t.Fatalf("resolveDayBucket(2026-09-20) = %q/%v, want 2026-09-20/nil", got, err)
	}
	if _, err := resolveDayBucket(fixedNow(), "2026/09/20"); !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("resolveDayBucket(2026/09/20) err = %v, want ErrInvalidAt", err)
	}
	if _, err := resolveDayBucket(fixedNow(), "2026-9-20"); !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("resolveDayBucket(2026-9-20) err = %v, want ErrInvalidAt", err)
	}
}

// TestDefaultBuckets locks the default bucket resolution: hour = previous
// complete hour (floor(now, hour) - 1h), day = yesterday.
func TestDefaultBuckets(t *testing.T) {
	hour, err := resolveHourBucket(fixedNow(), "")
	if err != nil {
		t.Fatalf("resolveHourBucket(default) err = %v", err)
	}
	// fixedNow = 2026-09-20 14:37 UTC → -1h = 13:37 → floor = 13:00.
	if hour != "2026-09-20 13:00:00" {
		t.Fatalf("default hour bucket = %q, want 2026-09-20 13:00:00", hour)
	}
	day, err := resolveDayBucket(fixedNow(), "")
	if err != nil {
		t.Fatalf("resolveDayBucket(default) err = %v", err)
	}
	if day != "2026-09-19" {
		t.Fatalf("default day bucket = %q, want 2026-09-19", day)
	}
}

// TestStoreNotWiredFailsClosed locks that a Service built with New(nil) fails
// closed with ErrStoreNotWired rather than panicking or faking success.
func TestStoreNotWiredFailsClosed(t *testing.T) {
	svc := New(nil, WithClock(fixedNow))
	if _, err := svc.RollupHour(context.Background(), "2026-09-20 13:00"); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("RollupHour(nil store) err = %v, want ErrStoreNotWired", err)
	}
	if _, err := svc.RollupDay(context.Background(), "2026-09-20"); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("RollupDay(nil store) err = %v, want ErrStoreNotWired", err)
	}
}

// TestStoreErrorPropagates pins that a store failure surfaces verbatim (a DB
// failure must be a visible failure, never a silent 0-count success).
func TestStoreErrorPropagates(t *testing.T) {
	want := errors.New("store unavailable")
	svc := New(&errorStore{err: want}, WithClock(fixedNow))
	if _, err := svc.RollupHour(context.Background(), "2026-09-20 13:00"); !errors.Is(err, want) {
		t.Fatalf("RollupHour store error = %v, want the raw error", err)
	}
	if _, err := svc.RollupDay(context.Background(), "2026-09-20"); !errors.Is(err, want) {
		t.Fatalf("RollupDay store error = %v, want the raw error", err)
	}
}

// TestInvalidAtDoesNotWriteOrBump locks that a malformed --at fails before any
// store write or cache bump.
func TestInvalidAtDoesNotWriteOrBump(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
	store.SeedPV("sA", "2026-09-20 09:06:00")

	bumps := 0
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		bumps++
		return nil
	}))

	if _, err := svc.RollupHour(context.Background(), "bogus"); !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("RollupHour(bogus) err = %v, want ErrInvalidAt", err)
	}
	if store.HourCount() != 0 {
		t.Fatalf("stat_hour rows after invalid at = %d, want 0", store.HourCount())
	}
	if bumps != 0 {
		t.Fatalf("bump calls = %d, want 0 (invalid at must not bump)", bumps)
	}
}

// TestBumpAfterWriteAndFailClosed locks the v11 cache invalidation step: a
// wired bump is called exactly once after a successful rollup, and a bump
// failure is a visible failure while the already-committed row is not rolled
// back.
func TestBumpAfterWriteAndFailClosed(t *testing.T) {
	ctx := context.Background()

	t.Run("bump_called_once_after_write", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
		store.SeedPV("sA", "2026-09-20 09:06:00")

		bumps := 0
		svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
			bumps++
			return nil
		}))
		if _, err := svc.RollupHour(ctx, "2026-09-20 09:00"); err != nil {
			t.Fatalf("RollupHour: %v", err)
		}
		if bumps != 1 {
			t.Fatalf("bump calls = %d, want 1", bumps)
		}
		if store.HourCount() != 1 {
			t.Fatalf("stat_hour rows = %d, want 1", store.HourCount())
		}
	})

	t.Run("bump_error_fails_closed_row_committed", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
		store.SeedPV("sA", "2026-09-20 09:06:00")

		want := errors.New("valkey unavailable")
		svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
			return want
		}))
		if _, err := svc.RollupHour(ctx, "2026-09-20 09:00"); !errors.Is(err, want) {
			t.Fatalf("RollupHour err = %v, want the bump error", err)
		}
		// v11 commits the aggregate before the bump; a bump failure does not
		// resurrect the already-written row.
		if store.HourCount() != 1 {
			t.Fatalf("stat_hour rows after bump failure = %d, want 1 (row already committed)", store.HourCount())
		}
	})

	t.Run("nil_bump_is_noop", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("sA", "v1", "2026-09-20 09:05:00")
		store.SeedPV("sA", "2026-09-20 09:06:00")
		if _, err := New(store, WithClock(fixedNow)).RollupHour(ctx, "2026-09-20 09:00"); err != nil {
			t.Fatalf("RollupHour (nil bump): %v", err)
		}
		if store.HourCount() != 1 {
			t.Fatalf("stat_hour rows = %d, want 1", store.HourCount())
		}
	})
}

// TestCode locks the machine-code mapping for this package's known errors.
func TestCode(t *testing.T) {
	if got := Code(ErrInvalidGranularity); got != CodeInvalidGranularity {
		t.Fatalf("Code(ErrInvalidGranularity) = %q, want %q", got, CodeInvalidGranularity)
	}
	if got := Code(ErrInvalidAt); got != CodeInvalidAt {
		t.Fatalf("Code(ErrInvalidAt) = %q, want %q", got, CodeInvalidAt)
	}
	if got := Code(ErrStoreNotWired); got != CodeStoreNotWire {
		t.Fatalf("Code(ErrStoreNotWired) = %q, want %q", got, CodeStoreNotWire)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
}

// TestMetricsComparable guards the fact that Metrics is a value type suitable
// for == comparison except for the EventCounts map; tests compare the map via
// reflect.DeepEqual explicitly.
func TestMetricsValueShape(t *testing.T) {
	m := Metrics{PvCount: 1, UvCount: 2, SessionCount: 3, BounceSessionCount: 4, EventCounts: nil}
	if m.PvCount != 1 || m.UvCount != 2 || m.SessionCount != 3 || m.BounceSessionCount != 4 {
		t.Fatalf("Metrics fields = %+v", m)
	}
}
