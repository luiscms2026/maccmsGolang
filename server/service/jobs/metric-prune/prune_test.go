package metricprune

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedNow is the wall clock the tests pin the cutoff to.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func newTestPruner(store Store) *Pruner {
	p := New(store)
	p.now = func() time.Time { return fixedNow }
	return p
}

// errStore is a Store stub whose every method fails with the same error. It
// pins the failure-path contract: a persistence error is returned verbatim and
// never rewritten into ErrInvalidDays or a nil result.
type errStore struct{ err error }

func (e *errStore) DeleteHourOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}
func (e *errStore) DeleteMinuteOlderThan(context.Context, time.Time) (int64, error) {
	return 0, e.err
}

// TestPruneHourDeletesOnlyOverAgeRows locks the hour-table contract: rows
// strictly older than now-days*86400s are deleted, rows at the cutoff boundary
// and inside the window survive (strict `<`, matching v11
// `where bucket_start < threshold`).
func TestPruneHourDeletesOnlyOverAgeRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-2 * 24 * time.Hour))  // older than 1 day → deleted
	store.SeedHour(fixedNow.Add(-30 * 24 * time.Hour)) // over-age → deleted
	store.SeedHour(fixedNow.Add(-24 * time.Hour))      // exactly the 1-day cutoff → survives
	store.SeedHour(fixedNow.Add(-time.Hour))           // inside window → survives

	deleted, err := newTestPruner(store).PruneHour(ctx, 1)
	if err != nil {
		t.Fatalf("PruneHour(1) = %v, want nil", err)
	}
	if deleted != 2 {
		t.Fatalf("PruneHour(1) deleted = %d, want 2", deleted)
	}
	if store.HourCount() != 2 {
		t.Fatalf("metric_hour rows after PruneHour(1) = %d, want 2", store.HourCount())
	}
	buckets := store.HourBuckets()
	if len(buckets) != 2 || !buckets[0].Equal(fixedNow.Add(-24*time.Hour)) || !buckets[1].Equal(fixedNow.Add(-time.Hour)) {
		t.Fatalf("surviving buckets = %v, want [cutoff, inside-window]", buckets)
	}
}

// TestPruneHourDaysOutOfRangeErrors locks the validation bounds: 0 (the v11
// acceptance case), negative and over-large days must return ErrInvalidDays and
// must not mutate the store.
func TestPruneHourDaysOutOfRangeErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		days int
	}{
		{"zero", 0},
		{"negative", -1},
		{"above_max", MaxDays + 1},
		{"acceptance_3651", 3651},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewMemoryStore()
			store.SeedHour(fixedNow.Add(-1000 * 24 * time.Hour))

			deleted, err := newTestPruner(store).PruneHour(ctx, c.days)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("PruneHour(%d) err = %v, want ErrInvalidDays", c.days, err)
			}
			if deleted != 0 {
				t.Fatalf("PruneHour(%d) deleted = %d, want 0", c.days, deleted)
			}
			if store.HourCount() != 1 {
				t.Fatalf("PruneHour(%d) must not delete: rows=%d", c.days, store.HourCount())
			}
		})
	}
}

// TestPruneHourDaysZeroExitCodeContract documents the acceptance assertion
// "--days=0 是非法输入（取舍 3/8）": a non-nil error (→ non-zero exit) and no
// deletion.
func TestPruneHourDaysZeroExitCodeContract(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedHour(fixedNow.Add(-1000 * 24 * time.Hour))

	_, err := newTestPruner(store).PruneHour(ctx, 0)
	if err == nil {
		t.Fatal("PruneHour(0) err = nil, want a non-nil error (→ non-zero exit code)")
	}
	if store.HourCount() != 1 {
		t.Fatal("PruneHour(0) must not delete any row")
	}
}

// TestPruneMinutesBounds locks the minute-table bounds: 0/negative/above-14
// fail with ErrInvalidMinuteDays and delete nothing; the 1 and 14 bounds are
// accepted.
func TestPruneMinutesBounds(t *testing.T) {
	ctx := context.Background()

	for _, bad := range []int{0, -1, MinuteMaxDays + 1, 99} {
		store := NewMemoryStore()
		store.SeedMinute(fixedNow.Add(-1000 * 24 * time.Hour))
		deleted, err := newTestPruner(store).PruneMinutes(ctx, bad)
		if !errors.Is(err, ErrInvalidMinuteDays) {
			t.Fatalf("PruneMinutes(%d) err = %v, want ErrInvalidMinuteDays", bad, err)
		}
		if deleted != 0 || store.MinuteCount() != 1 {
			t.Fatalf("PruneMinutes(%d) must not delete: deleted=%d rows=%d", bad, deleted, store.MinuteCount())
		}
	}

	for _, ok := range []int{MinuteMinDays, MinuteMaxDays} {
		store := NewMemoryStore()
		store.SeedMinute(fixedNow.Add(-30 * 24 * time.Hour)) // older than 14 days
		deleted, err := newTestPruner(store).PruneMinutes(ctx, ok)
		if err != nil {
			t.Fatalf("PruneMinutes(%d) err = %v, want nil", ok, err)
		}
		if deleted != 1 || store.MinuteCount() != 0 {
			t.Fatalf("PruneMinutes(%d) = deleted %d rows %d, want deleted 1 rows 0", ok, deleted, store.MinuteCount())
		}
	}
}

// TestPruneMinutesDeletesOnlyOverAgeRows locks the minute cutoff semantics.
func TestPruneMinutesDeletesOnlyOverAgeRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedMinute(fixedNow.Add(-2 * 24 * time.Hour)) // older than 1 day → deleted
	store.SeedMinute(fixedNow.Add(-24 * time.Hour))     // exactly the cutoff → survives
	store.SeedMinute(fixedNow.Add(-time.Hour))          // inside window → survives

	deleted, err := newTestPruner(store).PruneMinutes(ctx, 1)
	if err != nil {
		t.Fatalf("PruneMinutes(1) = %v", err)
	}
	if deleted != 1 || store.MinuteCount() != 2 {
		t.Fatalf("PruneMinutes(1) = deleted %d rows %d, want deleted 1 rows 2", deleted, store.MinuteCount())
	}
}

// TestPrunePropagatesStoreErrors pins that store failures surface verbatim and
// are not rewritten into a validation error or a nil result.
func TestPrunePropagatesStoreErrors(t *testing.T) {
	boom := errors.New("store unavailable")

	_, err := newTestPruner(&errStore{err: boom}).PruneHour(context.Background(), 1)
	if !errors.Is(err, boom) {
		t.Fatalf("PruneHour store error = %v, want the raw error", err)
	}
	_, err = newTestPruner(&errStore{err: boom}).PruneMinutes(context.Background(), 1)
	if !errors.Is(err, boom) {
		t.Fatalf("PruneMinutes store error = %v, want the raw error", err)
	}
}

// TestPruneNilStoreFailsClosed pins that a nil store is a visible failure
// (ErrStoreNotWired), never a panic or a fake success.
func TestPruneNilStoreFailsClosed(t *testing.T) {
	p := New(nil)

	if _, err := p.PruneHour(context.Background(), 1); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("PruneHour(nil store) err = %v, want ErrStoreNotWired", err)
	}
	if _, err := p.PruneMinutes(context.Background(), 1); !errors.Is(err, ErrStoreNotWired) {
		t.Fatalf("PruneMinutes(nil store) err = %v, want ErrStoreNotWired", err)
	}
}
