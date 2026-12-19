package statrollupday

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the frozen clock used by the tests: 2026-01-15 12:00:00 UTC.
// "yesterday" therefore resolves to 2026-01-14.
func fixedNow() time.Time {
	return time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
}

// TestRollupDayDefaultsToYesterday locks the default bucket: RollupDay(ctx, "")
// computes yesterday (v11 resolves null → yesterday), never today's in-progress
// bucket.
func TestRollupDayDefaultsToYesterday(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	// A PV on 2026-01-14 (yesterday) and one on 2026-01-15 (today).
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")
	store.SeedPV("s1", "2026-01-14 10:00:00")
	store.SeedPV("s1", "2026-01-15 10:00:00")

	res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "")
	if err != nil {
		t.Fatalf("RollupDay(ctx, \"\") err = %v, want nil", err)
	}
	if res.BucketDate != "2026-01-14" {
		t.Fatalf("BucketDate = %q, want 2026-01-14", res.BucketDate)
	}
	// Only yesterday's PV counts.
	if res.PVCount != 1 {
		t.Fatalf("PVCount = %d, want 1 (only yesterday's PV)", res.PVCount)
	}
	if _, ok := store.Day("2026-01-14"); !ok {
		t.Fatalf("stat_day row for 2026-01-14 missing")
	}
	if store.DayCount() != 1 {
		t.Fatalf("DayCount = %d, want 1", store.DayCount())
	}
}

// TestRollupDayExplicitAt locks the explicit --at path: a well-formed "Y-m-d"
// wins over the default.
func TestRollupDayExplicitAt(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-10 08:00:00")
	store.SeedPV("s1", "2026-01-10 08:00:00")

	res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "2026-01-10")
	if err != nil {
		t.Fatalf("RollupDay(ctx, 2026-01-10) err = %v, want nil", err)
	}
	if res.BucketDate != "2026-01-10" {
		t.Fatalf("BucketDate = %q, want 2026-01-10", res.BucketDate)
	}
	if _, ok := store.Day("2026-01-10"); !ok {
		t.Fatalf("stat_day row for 2026-01-10 missing")
	}
}

// TestRollupDayComputesFiveMetrics locks the five base metrics against a
// hand-computable window:
//
//	stat_pv:    s1@09:30, s1@10:30, s2@10:30 (3 pvs)
//	stat_session: s1, s2, s3 (3 sessions; s4 started next day, excluded)
//	uv: s1=v1, s2=v1, s3=v2 → 2 (issue #1950: distinct non-empty visitor_id)
//	bounce: s1 has 2 pvs (not bounce), s2 has 1 pv (bounce), s3 has 0 pvs (bounce) → 2
//	events: ad_click x2, ad_impression x1
func TestRollupDayComputesFiveMetrics(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 09:00:00")
	store.SeedSession("s2", "v1", "2026-01-14 10:00:00")
	store.SeedSession("s3", "v2", "2026-01-14 11:00:00")
	store.SeedSession("s4", "v3", "2026-01-15 00:30:00") // next day, excluded
	store.SeedPV("s1", "2026-01-14 09:30:00")
	store.SeedPV("s1", "2026-01-14 10:30:00")
	store.SeedPV("s2", "2026-01-14 10:30:00")
	store.SeedEvent("ad_click", "2026-01-14 09:30:00")
	store.SeedEvent("ad_click", "2026-01-14 10:30:00")
	store.SeedEvent("ad_impression", "2026-01-14 11:30:00")

	res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "2026-01-14")
	if err != nil {
		t.Fatalf("RollupDay err = %v, want nil", err)
	}

	if res.PVCount != 3 {
		t.Fatalf("PVCount = %d, want 3", res.PVCount)
	}
	if res.SessionCount != 3 {
		t.Fatalf("SessionCount = %d, want 3", res.SessionCount)
	}
	if res.UVCount != 2 {
		t.Fatalf("UVCount = %d, want 2", res.UVCount)
	}
	if res.BounceSessionCount != 2 {
		t.Fatalf("BounceSessionCount = %d, want 2", res.BounceSessionCount)
	}
	if res.EventCount != 2 {
		t.Fatalf("EventCount = %d, want 2", res.EventCount)
	}

	got, ok := store.Day("2026-01-14")
	if !ok {
		t.Fatalf("stat_day row missing")
	}
	if got.EventCounts["ad_click"] != 2 || got.EventCounts["ad_impression"] != 1 {
		t.Fatalf("EventCounts = %v, want ad_click=2 ad_impression=1", got.EventCounts)
	}
}

// TestRollupDayBounceSemantics locks the bounce definition precisely: a session
// counts as bounced when its session_id appears in at most one stat_pv row
// across ALL time (v11's correlated subquery is not window-limited).
func TestRollupDayBounceSemantics(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	// s1's only PV is OUTSIDE the window but it still has exactly 1 → bounce.
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")
	store.SeedPV("s1", "2025-12-31 10:00:00") // outside the window, still counts
	// s2 has two PVs (one in, one out of window) → not bounce.
	store.SeedSession("s2", "v2", "2026-01-14 10:00:00")
	store.SeedPV("s2", "2026-01-14 10:30:00")
	store.SeedPV("s2", "2025-12-31 10:00:00")
	// s3 has zero PVs → bounce (≤1).
	store.SeedSession("s3", "v3", "2026-01-14 10:00:00")

	res, err := New(store, WithClock(fixedNow)).RollupDay(ctx, "2026-01-14")
	if err != nil {
		t.Fatalf("RollupDay err = %v, want nil", err)
	}
	if res.BounceSessionCount != 2 {
		t.Fatalf("BounceSessionCount = %d, want 2 (s1 and s3)", res.BounceSessionCount)
	}
}

// TestRollupDayUvIssue1950 locks the #1950 UV sensitivity anchors at the
// service level: two sessions with distinct non-empty visitor_id count as two
// visitors (the old (ip_truncated, device_category) key would merge two
// distinct visitors sharing one IP+device), and sessions with an empty
// visitor_id do not count as visitors at all.
func TestRollupDayUvIssue1950(t *testing.T) {
	t.Run("distinct_visitor_uv_2", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("a", "visitor-a", "2026-10-01 09:00:00")
		store.SeedSession("b", "visitor-b", "2026-10-01 09:05:00")

		res, err := New(store, WithClock(fixedNow)).RollupDay(context.Background(), "2026-10-01")
		if err != nil {
			t.Fatalf("RollupDay: %v", err)
		}
		if res.SessionCount != 2 {
			t.Fatalf("SessionCount = %d, want 2", res.SessionCount)
		}
		if res.UVCount != 2 {
			t.Fatalf("UVCount = %d, want 2 (distinct non-empty visitor_id)", res.UVCount)
		}
	})

	t.Run("all_empty_visitor_uv_0", func(t *testing.T) {
		store := NewMemoryStore()
		store.SeedSession("a", "", "2026-10-02 09:00:00")
		store.SeedSession("b", "", "2026-10-02 09:05:00")

		res, err := New(store, WithClock(fixedNow)).RollupDay(context.Background(), "2026-10-02")
		if err != nil {
			t.Fatalf("RollupDay: %v", err)
		}
		if res.SessionCount != 2 {
			t.Fatalf("SessionCount = %d, want 2", res.SessionCount)
		}
		if res.UVCount != 0 {
			t.Fatalf("UVCount = %d, want 0 (empty visitor_id is not a visitor)", res.UVCount)
		}
	})
}

// TestRollupDayRerunIsIdempotent locks the DELETE+INSERT idempotency: re-running
// the same bucket overwrites (never duplicates) and yields stable values.
func TestRollupDayRerunIsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")
	store.SeedPV("s1", "2026-01-14 10:30:00")

	svc := New(store, WithClock(fixedNow))

	first, err := svc.RollupDay(ctx, "2026-01-14")
	if err != nil {
		t.Fatalf("first RollupDay err = %v, want nil", err)
	}
	second, err := svc.RollupDay(ctx, "2026-01-14")
	if err != nil {
		t.Fatalf("second RollupDay err = %v, want nil", err)
	}
	if store.DayCount() != 1 {
		t.Fatalf("DayCount = %d, want 1 (re-run must overwrite, not duplicate)", store.DayCount())
	}
	if first.PVCount != second.PVCount || first.UVCount != second.UVCount || first.SessionCount != second.SessionCount {
		t.Fatalf("rerun drifted: first=%+v second=%+v", first, second)
	}
}

// TestRollupDayInvalidAtFailsClosed locks that a malformed --at fails closed
// (ErrInvalidAt) and writes nothing.
func TestRollupDayInvalidAtFailsClosed(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")

	for _, bad := range []string{"2026-9-20", "2026/09/20", "2026-09-20 13:00", "not-a-date", "2026-13-40", "20260920"} {
		if _, err := New(store, WithClock(fixedNow)).RollupDay(ctx, bad); !errors.Is(err, ErrInvalidAt) {
			t.Fatalf("RollupDay(%q) err = %v, want ErrInvalidAt", bad, err)
		}
	}
	if store.DayCount() != 0 {
		t.Fatalf("DayCount = %d, want 0 (invalid at must not write)", store.DayCount())
	}
}

// errorStore fails every operation, used to prove fail-closed behaviour on a
// store error.
type errorStore struct{ err error }

func (e errorStore) ComputeMetrics(context.Context, string, string) (Metrics, error) {
	return Metrics{}, e.err
}
func (e errorStore) UpsertDay(context.Context, string, Metrics) error { return e.err }

// TestRollupDayPropagatesStoreErrors pins that a store failure surfaces verbatim
// (a DB failure must be a visible failure, never a silent zero-count success).
func TestRollupDayPropagatesStoreErrors(t *testing.T) {
	ctx := context.Background()
	want := errors.New("store unavailable")
	svc := New(errorStore{err: want}, WithClock(fixedNow))

	if _, err := svc.RollupDay(ctx, "2026-01-14"); !errors.Is(err, want) {
		t.Fatalf("RollupDay store error = %v, want the raw error", err)
	}
}

// TestRollupDayStoreNotWiredFailsClosed pins that a Service built with New(nil)
// fails closed with ErrStoreNotWired rather than panicking or faking success.
func TestRollupDayStoreNotWiredFailsClosed(t *testing.T) {
	svc := New(nil, WithClock(fixedNow))
	if _, err := svc.RollupDay(context.Background(), "2026-01-14"); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("RollupDay(nil store) err = %v, want ErrStoreNotWired", err)
	}
}

// TestRollupDayBumpsCacheAfterWrite locks the v11 cache-invalidation step: a
// wired bump is called exactly once after the stat_day write succeeded.
func TestRollupDayBumpsCacheAfterWrite(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")

	bumps := 0
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		bumps++
		return nil
	}))

	if _, err := svc.RollupDay(ctx, "2026-01-14"); err != nil {
		t.Fatalf("RollupDay err = %v, want nil", err)
	}
	if bumps != 1 {
		t.Fatalf("bump calls = %d, want 1", bumps)
	}
}

// TestRollupDayBumpErrorFailsClosed locks that a bump failure is a visible
// failure (v11 CacheKey::bumpDomain throws on Valkey failure → StatRollupDay
// exits non-zero), while the already-committed stat_day write is not rolled back.
func TestRollupDayBumpErrorFailsClosed(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")

	want := errors.New("valkey unavailable")
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		return want
	}))

	if _, err := svc.RollupDay(ctx, "2026-01-14"); !errors.Is(err, want) {
		t.Fatalf("RollupDay err = %v, want the bump error", err)
	}
	// v11 writes the stat_day row before the bump; a bump failure does not
	// resurrect/undo the already-committed row.
	if store.DayCount() != 1 {
		t.Fatalf("DayCount = %d, want 1 (stat_day already committed)", store.DayCount())
	}
}

// TestRollupDayNoBumpIsNoop locks that a Service without a wired bump succeeds
// (the cache-domain bump is an integrator-wired hook; nil = skip).
func TestRollupDayNoBumpIsNoop(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")

	if _, err := New(store, WithClock(fixedNow)).RollupDay(context.Background(), "2026-01-14"); err != nil {
		t.Fatalf("RollupDay err = %v, want nil (nil bump is a no-op)", err)
	}
}

// TestRollupDayInvalidAtDoesNotBump locks that a malformed --at fails before any
// store call or bump (validation happens first).
func TestRollupDayInvalidAtDoesNotBump(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession("s1", "v1", "2026-01-14 10:00:00")

	bumps := 0
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		bumps++
		return nil
	}))

	if _, err := svc.RollupDay(context.Background(), "not-a-date"); !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("RollupDay err = %v, want ErrInvalidAt", err)
	}
	if bumps != 0 {
		t.Fatalf("bump calls = %d, want 0 (invalid at must not bump)", bumps)
	}
	if store.DayCount() != 0 {
		t.Fatalf("DayCount = %d, want 0 (invalid at must not write)", store.DayCount())
	}
}

// TestResolveDayBucket locks the bucket resolution rules.
func TestResolveDayBucket(t *testing.T) {
	now := fixedNow()
	if got, err := resolveDayBucket(now, ""); err != nil || got != "2026-01-14" {
		t.Fatalf("resolveDayBucket(now, \"\") = (%q, %v), want (2026-01-14, nil)", got, err)
	}
	if got, err := resolveDayBucket(now, "2026-09-20"); err != nil || got != "2026-09-20" {
		t.Fatalf("resolveDayBucket(now, 2026-09-20) = (%q, %v), want (2026-09-20, nil)", got, err)
	}
	for _, bad := range []string{"2026-9-20", "2026/09/20", "2026-09-20 13:00", "2026-13-40", "20260920"} {
		if _, err := resolveDayBucket(now, bad); !errors.Is(err, ErrInvalidAt) {
			t.Fatalf("resolveDayBucket(now, %q) err = %v, want ErrInvalidAt", bad, err)
		}
	}
}

// TestResultOutput locks the v11 summary line rendering.
func TestResultOutput(t *testing.T) {
	r := Result{BucketDate: "2026-09-20", PVCount: 12, UVCount: 5, SessionCount: 6, BounceSessionCount: 2, EventCount: 3}
	want := "已计算 day 聚合（bucket=2026-09-20）：pv=12 uv=5 session=6 bounce=2 events=3"
	if got := r.Output(); got != want {
		t.Fatalf("Output = %q, want %q", got, want)
	}
}

// TestCode locks the machine-code mapping for this package's known errors.
func TestCode(t *testing.T) {
	if got := Code(ErrInvalidAt); got != CodeInvalidAt {
		t.Fatalf("Code(ErrInvalidAt) = %q, want %q", got, CodeInvalidAt)
	}
	if got := Code(ErrStoreNotWired); got != CodeStoreNotWired {
		t.Fatalf("Code(ErrStoreNotWired) = %q, want %q", got, CodeStoreNotWired)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
}
