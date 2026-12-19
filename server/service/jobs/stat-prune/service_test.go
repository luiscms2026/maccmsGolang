package statprune

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the frozen clock used by the tests.
func fixedNow() time.Time {
	return time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
}

// TestPruneBoundaryRejectsInvalidDays locks the days validation bounds: 0,
// negative and over-large days must return ErrInvalidDays and must not delete
// anything (fail-closed). In particular --days=0 is NOT a "skip" sentinel here
// (unlike notify:prune): it is an invalid input, because 0 would move the
// cutoff to the present moment and DELETE the whole table.
func TestPruneBoundaryRejectsInvalidDays(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-1000 * 24 * time.Hour))
	store.SeedPV(fixedNow().Add(-1000 * 24 * time.Hour))
	store.SeedEvent(fixedNow().Add(-1000 * 24 * time.Hour))
	svc := New(store, WithClock(fixedNow))

	for _, days := range []int{0, -1, -3650, MaxDays + 1, 99999} {
		if _, err := svc.Prune(context.Background(), days); !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("Prune(%d) err = %v, want ErrInvalidDays", days, err)
		}
	}
	if store.SessionCount() != 1 || store.PVCount() != 1 || store.EventCount() != 1 {
		t.Fatalf("invalid days deleted rows: session=%d pv=%d event=%d, want all 1",
			store.SessionCount(), store.PVCount(), store.EventCount())
	}
}

// TestPruneDeletesOnlyRowsOlderThanThreshold locks the positive contract: each
// table is pruned by its own time column (stat_session by ended_at, stat_pv /
// stat_event by created_at), strictly older than now-days*86400s; rows at the
// cutoff boundary and inside the window survive. The cutoff is strict (<, not
// <=), matching v11 `where < threshold`.
func TestPruneDeletesOnlyRowsOlderThanThreshold(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	now := fixedNow()

	// stat_session by ended_at.
	store.SeedSession(now.Add(-2 * 24 * time.Hour)) // older than 1 day → deleted
	store.SeedSession(now.Add(-24 * time.Hour))     // exactly the 1-day cutoff → survives
	// stat_pv by created_at.
	store.SeedPV(now.Add(-2 * 24 * time.Hour)) // deleted
	store.SeedPV(now.Add(-time.Hour))          // inside window → survives
	// stat_event by created_at.
	store.SeedEvent(now.Add(-2 * 24 * time.Hour)) // deleted
	store.SeedEvent(now.Add(-24 * time.Hour))     // cutoff → survives

	res, err := New(store, WithClock(fixedNow)).Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune(1) err = %v, want nil", err)
	}
	if res.Days != 1 {
		t.Fatalf("Result.Days = %d, want 1", res.Days)
	}
	if res.Session != 1 || res.PV != 1 || res.Event != 1 {
		t.Fatalf("Result = %+v, want Session=1 PV=1 Event=1", res)
	}
	if store.SessionCount() != 1 || store.PVCount() != 1 || store.EventCount() != 1 {
		t.Fatalf("rows after Prune(1): session=%d pv=%d event=%d, want all 1 (cutoff/in-window survive)",
			store.SessionCount(), store.PVCount(), store.EventCount())
	}
}

// TestRunUsesDefaultDaysWhenNil locks the default: Run(nil) applies the v11
// hard-coded DefaultDays (90), not config.
func TestRunUsesDefaultDaysWhenNil(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	now := fixedNow()

	store.SeedSession(now.Add(-100 * 24 * time.Hour)) // older than 90d → deleted
	store.SeedSession(now.Add(-50 * 24 * time.Hour))  // inside 90d → survives
	store.SeedPV(now.Add(-100 * 24 * time.Hour))      // deleted
	store.SeedEvent(now.Add(-100 * 24 * time.Hour))   // deleted

	res, err := New(store, WithClock(fixedNow)).Run(ctx, nil)
	if err != nil {
		t.Fatalf("Run(nil) err = %v, want nil", err)
	}
	if res.Days != DefaultDays {
		t.Fatalf("Result.Days = %d, want DefaultDays=%d", res.Days, DefaultDays)
	}
	if res.Session != 1 || res.PV != 1 || res.Event != 1 {
		t.Fatalf("Result = %+v, want Session=1 PV=1 Event=1", res)
	}
	if store.SessionCount() != 1 {
		t.Fatalf("session rows = %d, want 1", store.SessionCount())
	}
}

// TestRunExplicitDaysOverrideDefault locks the explicit-days path: an explicit
// retention wins over the default (v11 显式参数优先于配置默认值的口径).
func TestRunExplicitDaysOverrideDefault(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	now := fixedNow()

	// 10 days old: newer than the default 90-day retention, older than an
	// explicit 5-day retention → deleted only when days=5 is explicit.
	store.SeedSession(now.Add(-10 * 24 * time.Hour))
	store.SeedPV(now.Add(-10 * 24 * time.Hour))
	store.SeedEvent(now.Add(-10 * 24 * time.Hour))

	days := 5
	res, err := New(store, WithClock(fixedNow)).Run(ctx, &days)
	if err != nil {
		t.Fatalf("Run(days=5) err = %v, want nil", err)
	}
	if res.Session != 1 || res.PV != 1 || res.Event != 1 {
		t.Fatalf("Result = %+v, want Session=1 PV=1 Event=1", res)
	}
}

// TestRunExplicitInvalidDaysFailsClosed locks that an invalid explicit days
// makes Run fail closed without deleting anything.
func TestRunExplicitInvalidDaysFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-1000 * 24 * time.Hour))
	store.SeedPV(fixedNow().Add(-1000 * 24 * time.Hour))
	store.SeedEvent(fixedNow().Add(-1000 * 24 * time.Hour))

	days := 0
	if _, err := New(store, WithClock(fixedNow)).Run(context.Background(), &days); !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Run(days=0) err = %v, want ErrInvalidDays", err)
	}
	if store.SessionCount() != 1 || store.PVCount() != 1 || store.EventCount() != 1 {
		t.Fatalf("invalid days wrote/deleted rows: session=%d pv=%d event=%d",
			store.SessionCount(), store.PVCount(), store.EventCount())
	}
}

// errorStore fails every prune, used to prove fail-closed behaviour on a store
// error.
type errorStore struct{ err error }

func (e errorStore) DeleteSessionsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}
func (e errorStore) DeletePvsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}
func (e errorStore) DeleteEventsOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// TestPrunePropagatesStoreErrors pins that a store failure surfaces verbatim
// (a DB failure must be a visible failure, never a silent 0-count success).
func TestPrunePropagatesStoreErrors(t *testing.T) {
	want := errors.New("store unavailable")
	svc := New(errorStore{err: want}, WithClock(fixedNow))

	if _, err := svc.Prune(context.Background(), 1); !errors.Is(err, want) {
		t.Fatalf("Prune store error = %v, want the raw error", err)
	}
}

// TestPruneStoreNotWiredFailsClosed pins that a Service built with New(nil)
// fails closed with ErrStoreNotWired rather than panicking or faking success.
func TestPruneStoreNotWiredFailsClosed(t *testing.T) {
	svc := New(nil, WithClock(fixedNow))
	if _, err := svc.Prune(context.Background(), 1); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("Prune(nil store) err = %v, want ErrStoreNotWired", err)
	}
	if _, err := svc.Run(context.Background(), nil); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("Run(nil store) err = %v, want ErrStoreNotWired", err)
	}
}

// TestPruneBumpsCacheAfterDeletes locks the v11 cache-invalidation step: a
// wired bump is called exactly once after the three deletes succeeded.
func TestPruneBumpsCacheAfterDeletes(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-2 * 24 * time.Hour))
	store.SeedPV(fixedNow().Add(-2 * 24 * time.Hour))
	store.SeedEvent(fixedNow().Add(-2 * 24 * time.Hour))

	bumps := 0
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		bumps++
		return nil
	}))

	res, err := svc.Prune(ctx, 1)
	if err != nil {
		t.Fatalf("Prune err = %v, want nil", err)
	}
	if res.Session != 1 || res.PV != 1 || res.Event != 1 {
		t.Fatalf("Result = %+v, want Session=1 PV=1 Event=1", res)
	}
	if bumps != 1 {
		t.Fatalf("bump calls = %d, want 1", bumps)
	}
}

// TestPruneBumpErrorFailsClosed locks that a bump failure is a visible failure
// (v11 CacheKey::bumpDomain throws on Valkey failure → StatPrune exits non-zero),
// while the already-committed deletes are not rolled back (v11 independent
// deletes).
func TestPruneBumpErrorFailsClosed(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-2 * 24 * time.Hour))

	want := errors.New("valkey unavailable")
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		return want
	}))

	if _, err := svc.Prune(ctx, 1); !errors.Is(err, want) {
		t.Fatalf("Prune err = %v, want the bump error", err)
	}
	// v11 deletes are committed before the bump; a bump failure does not
	// resurrect the already-deleted rows.
	if store.SessionCount() != 0 {
		t.Fatalf("session rows = %d, want 0 (deletes already committed)", store.SessionCount())
	}
}

// TestPruneNoBumpIsNoop locks that a Service without a wired bump prunes
// successfully (the cache-domain bump is an integrator-wired hook; nil = skip).
func TestPruneNoBumpIsNoop(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-2 * 24 * time.Hour))

	res, err := New(store, WithClock(fixedNow)).Prune(context.Background(), 1)
	if err != nil {
		t.Fatalf("Prune err = %v, want nil (nil bump is a no-op)", err)
	}
	if res.Session != 1 {
		t.Fatalf("Session = %d, want 1", res.Session)
	}
}

// TestPruneInvalidDaysDoesNotBump locks that invalid days fail before any
// delete or bump (validation happens first).
func TestPruneInvalidDaysDoesNotBump(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-1000 * 24 * time.Hour))

	bumps := 0
	svc := New(store, WithClock(fixedNow), WithBump(func(ctx context.Context) error {
		bumps++
		return nil
	}))

	if _, err := svc.Prune(context.Background(), 0); !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Prune(0) err = %v, want ErrInvalidDays", err)
	}
	if bumps != 0 {
		t.Fatalf("bump calls = %d, want 0 (invalid days must not bump)", bumps)
	}
	if store.SessionCount() != 1 {
		t.Fatalf("session rows = %d, want 1 (invalid days must not delete)", store.SessionCount())
	}
}

// TestPruneMaxDaysBoundary documents the upper bound is inclusive: the exact
// MaxDays value is accepted (not rejected), while MaxDays+1 is rejected
// (covered by TestPruneBoundaryRejectsInvalidDays).
func TestPruneMaxDaysBoundary(t *testing.T) {
	store := NewMemoryStore()
	store.SeedSession(fixedNow().Add(-2 * 24 * time.Hour))

	if _, err := New(store, WithClock(fixedNow)).Prune(context.Background(), MaxDays); err != nil {
		t.Fatalf("Prune(MaxDays=%d) err = %v, want nil (inclusive upper bound)", MaxDays, err)
	}
}

// TestResultOutput locks the v11 summary line rendering.
func TestResultOutput(t *testing.T) {
	r := Result{Days: 30, Session: 12, PV: 34, Event: 56}
	want := "已清理埋点明细（保留 30 天）：stat_session=12 stat_pv=34 stat_event=56"
	if got := r.Output(); got != want {
		t.Fatalf("Output = %q, want %q", got, want)
	}
}

// TestCode locks the machine-code mapping for this package's known errors.
func TestCode(t *testing.T) {
	if got := Code(ErrInvalidDays); got != CodeInvalidDays {
		t.Fatalf("Code(ErrInvalidDays) = %q, want %q", got, CodeInvalidDays)
	}
	if got := Code(ErrStoreNotWired); got != CodeStoreNotWire {
		t.Fatalf("Code(ErrStoreNotWired) = %q, want %q", got, CodeStoreNotWire)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
}
